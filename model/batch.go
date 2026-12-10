package model

import (
	"fmt"
	"math"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// Leitura em bloco: o pedido inteiro passa pelas camadas de uma vez, em
// grupos de ate batchSize palavras. Cada linha dos pesos sai da memoria uma
// vez por grupo, e nao uma vez por palavra. Ler pesos da RAM e o que mais
// custa no processador, entao ler o pedido fica muitas vezes mais rapido.

const batchSize = 32

// Batcher e implementado pelas IAs que sabem ler varias palavras de uma vez.
// O resultado e o mesmo de chamar Forward palavra por palavra.
type Batcher interface {
	ForwardBatch(toks []int32, wantLogits bool) ([]float32, error)
}

// ForwardMany le toks no modelo, em bloco quando ele sabe, e devolve as
// probabilidades da ultima palavra se wantLogits.
func ForwardMany(m LM, toks []int32, wantLogits bool) ([]float32, error) {
	if b, ok := m.(Batcher); ok {
		return b.ForwardBatch(toks, wantLogits)
	}
	var l []float32
	var err error
	for i, t := range toks {
		if l, err = m.Forward(t, wantLogits && i == len(toks)-1); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// rowQ4K4 faz o rowQ4K de 4 entradas de uma vez (SIMD no init). xq tem as 4
// entradas uma depois da outra, de xs em xs blocos; a, o d e o dsum de cada
// grupo de 8 blocos (16 numeros por bloco Q4_K), de as em as numeros.
var rowQ4K4 func(row []byte, xq []q8, xs int, a []float32, as int, out *[4]float32)

// batchScratch guarda os rascunhos da conta em bloco, por tipo de entrada.
type batchScratch struct {
	all []q8 // as T entradas quantizadas, uma depois da outra
	xq  [][]q8
	aux []aux
	k4  []float32 // d e dsum de cada entrada no formato do rowQ4K4
}

// packK4 arruma d e dsum de cada entrada para o rowQ4K4.
func (b *batchScratch) packK4(auxs []*aux, nb32 int) []float32 {
	n := len(auxs) * 2 * nb32
	if cap(b.k4) < n {
		b.k4 = make([]float32, n)
	}
	k4 := b.k4[:n]
	for t, a := range auxs {
		dst := k4[t*2*nb32:]
		for g := 0; g < nb32/8; g++ {
			copy(dst[g*16:g*16+8], a.d[g*8:g*8+8])
			copy(dst[g*16+8:g*16+16], a.dsum[g*8:g*8+8])
		}
	}
	return k4
}

func (b *batchScratch) prep(X []float32, in, T int, wantAux bool) ([][]q8, []*aux) {
	nb := in / 32
	if cap(b.all) < T*nb {
		b.all = make([]q8, T*nb)
	}
	for len(b.xq) < T {
		b.xq = append(b.xq, nil)
		b.aux = append(b.aux, aux{})
	}
	xqs := b.xq[:T]
	var auxs []*aux
	if wantAux {
		auxs = make([]*aux, T)
	}
	for t := 0; t < T; t++ {
		xqs[t] = b.all[t*nb : (t+1)*nb]
		quantizeQ8(X[t*in:(t+1)*in], xqs[t])
		if wantAux {
			auxs[t] = fillAux(&b.aux[t], xqs[t])
		}
	}
	return xqs, auxs
}

func fillAux(a *aux, xq []q8) *aux {
	n := len(xq)
	if cap(a.d) < n {
		a.d, a.dsum = make([]float32, n), make([]float32, n)
		a.d2, a.dh = make([]float32, 2*n), make([]float32, 2*n)
	}
	a.d, a.dsum, a.d2, a.dh = a.d[:n], a.dsum[:n], a.d2[:2*n], a.dh[:2*n]
	for b := range xq {
		d := xq[b].d
		s0, s1 := float32(xq[b].s[0]), float32(xq[b].s[1])
		a.d[b], a.dsum[b] = d, d*(s0+s1)
		a.d2[2*b], a.d2[2*b+1] = d, d
		a.dh[2*b], a.dh[2*b+1] = d*s0, d*s1
	}
	return a
}

// Matmul: Y[t] = W X[t] para as T linhas de X (T x in). Y e T x out. Faz
// exatamente as mesmas contas do Matvec, linha por linha, so que cada linha
// de W e lida uma vez para todas as T posicoes.
func (p *Pool) Matmul(w *gguf.Tensor, X []float32, T int, Y []float32) {
	in, out := w.Cols(), w.Rows()
	switch w.Type {
	case gguf.TypeQ4_0, gguf.TypeQ5_0, gguf.TypeQ8_0, gguf.TypeQ6_K, gguf.TypeQ4_K, gguf.TypeQ5_K:
		dot := dotQ4_0
		var row func([]byte, []q8, *aux) float32
		switch w.Type {
		case gguf.TypeQ8_0:
			dot = dotQ8_0
		case gguf.TypeQ5_0:
			dot = dotQ5_0
		case gguf.TypeQ6_K:
			dot, row = dotQ6K, rowQ6K
		case gguf.TypeQ4_K:
			dot, row = dotQ4K, rowQ4K
		case gguf.TypeQ5_K:
			dot, row = dotQ5K, rowQ5K
		}
		xqs, auxs := p.batch.prep(X, in, T, row != nil)
		if w.Type == gguf.TypeQ4_K && rowQ4K4 != nil && T >= 4 {
			nb := in / 32
			all := p.batch.all[:T*nb]
			k4 := p.batch.packK4(auxs, nb)
			p.For(out, func(lo, hi int) {
				var o [4]float32
				for r := lo; r < hi; r++ {
					rw := w.Row(r)
					t := 0
					for ; t+4 <= T; t += 4 {
						rowQ4K4(rw, all[t*nb:], nb, k4[t*2*nb:], 2*nb, &o)
						Y[t*out+r], Y[(t+1)*out+r], Y[(t+2)*out+r], Y[(t+3)*out+r] = o[0], o[1], o[2], o[3]
					}
					for ; t < T; t++ {
						Y[t*out+r] = row(rw, xqs[t], auxs[t])
					}
				}
			})
			return
		}
		if row != nil {
			p.For(out, func(lo, hi int) {
				for r := lo; r < hi; r++ {
					rw := w.Row(r)
					for t := 0; t < T; t++ {
						Y[t*out+r] = row(rw, xqs[t], auxs[t])
					}
				}
			})
			return
		}
		p.For(out, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				rw := w.Row(r)
				for t := 0; t < T; t++ {
					Y[t*out+r] = dot(rw, xqs[t])
				}
			}
		})
	case gguf.TypeF16:
		p.For(out, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				rw := w.Row(r)
				for t := 0; t < T; t++ {
					Y[t*out+r] = dotF16(rw, X[t*in:(t+1)*in])
				}
			}
		})
	default:
		p.For(out, func(lo, hi int) {
			buf := make([]float32, in)
			for r := lo; r < hi; r++ {
				dequantRow(w.Type, w.Row(r), buf)
				for t := 0; t < T; t++ {
					var s float32
					for i, v := range buf {
						s += v * X[t*in+i]
					}
					Y[t*out+r] = s
				}
			}
		})
	}
}

// buffers da leitura em bloco do Decoder (criados na primeira vez)
type decBatch struct {
	x, h, q, k, v, qkv, att, o, gate, up []float32
}

func (m *Decoder) batchBufs() *decBatch {
	if m.bb != nil {
		return m.bb
	}
	B := batchSize
	nq := m.nHead * m.hd
	kvDim := m.nKV * m.hd
	m.bb = &decBatch{
		x: make([]float32, B*m.nEmbd), h: make([]float32, B*m.nEmbd),
		q: make([]float32, B*nq), k: make([]float32, B*kvDim), v: make([]float32, B*kvDim),
		qkv: make([]float32, B*(nq+2*kvDim)), att: make([]float32, B*nq),
		o: make([]float32, B*m.nEmbd), gate: make([]float32, B*2*m.nFF), up: make([]float32, B*m.nFF),
	}
	return m.bb
}

// ForwardBatch le as palavras toks em bloco. Quando o Cerebro ao vivo esta
// olhando (Probe ligada ou capturando), le uma por uma, para ele ver cada
// palavra como sempre.
func (m *Decoder) ForwardBatch(toks []int32, wantLogits bool) ([]float32, error) {
	if m.pos+len(toks) > m.ctx {
		return nil, fmt.Errorf("contexto cheio (%d tokens)", m.ctx)
	}
	if m.probe.On || m.probe.Capture != nil || len(toks) < 2 {
		var l []float32
		var err error
		for i, t := range toks {
			if l, err = m.Forward(t, wantLogits && i == len(toks)-1); err != nil {
				return nil, err
			}
		}
		return l, nil
	}
	for len(toks) > 0 {
		n := min(len(toks), batchSize)
		m.forwardChunk(toks[:n])
		toks = toks[n:]
	}
	if !wantLogits {
		return nil, nil
	}
	// a ultima linha do bloco ficou em m.x
	rmsnorm(m.h, m.x, m.outNorm, m.eps)
	m.Pool.Matvec(m.output, m.h, m.xq, m.logits)
	return m.logits, nil
}

func (m *Decoder) forwardChunk(toks []int32) {
	T := len(toks)
	b := m.batchBufs()
	E := m.nEmbd
	hd := m.hd
	nq := m.nHead * hd
	kvDim := m.nKV * hd
	scale := float32(1 / math.Sqrt(float64(hd)))
	group := m.nHead / m.nKV
	pos0 := m.pos
	X := b.x[:T*E]
	H := b.h[:T*E]
	O := b.o[:T*E]
	for t, tok := range toks {
		dequantRow(m.tokEmbd.Type, m.tokEmbd.Row(int(tok)), X[t*E:(t+1)*E])
	}

	for li := range m.layers {
		L := &m.layers[li]
		for t := 0; t < T; t++ {
			rmsnorm(H[t*E:(t+1)*E], X[t*E:(t+1)*E], L.attnNorm, m.eps)
		}
		// Q, K e V de todas as posicoes, uma linha por posicao
		var Q, K, V []float32
		var qs, ks, vs, qo, ko, vo int // passo de uma linha e onde cada parte comeca
		if L.wqkv != nil {
			w := nq + 2*kvDim
			m.Pool.Matmul(L.wqkv, H, T, b.qkv[:T*w])
			Q, K, V = b.qkv, b.qkv, b.qkv
			qs, ks, vs = w, w, w
			qo, ko, vo = 0, nq, nq+kvDim
		} else {
			Q, K, V = b.q[:T*nq], b.k[:T*kvDim], b.v[:T*kvDim]
			m.Pool.Matmul(L.wq, H, T, Q)
			m.Pool.Matmul(L.wk, H, T, K)
			m.Pool.Matmul(L.wv, H, T, V)
			qs, ks, vs = nq, kvDim, kvDim
			if m.lora != nil {
				for t := 0; t < T; t++ {
					h := H[t*E : (t+1)*E]
					m.addLora(li, tQ, h, Q[t*nq:(t+1)*nq])
					m.addLora(li, tK, h, K[t*kvDim:(t+1)*kvDim])
					m.addLora(li, tV, h, V[t*kvDim:(t+1)*kvDim])
				}
			}
		}
		for t := 0; t < T; t++ {
			pos := pos0 + t
			q := Q[t*qs+qo : t*qs+qo+nq]
			k := K[t*ks+ko : t*ks+ko+kvDim]
			v := V[t*vs+vo : t*vs+vo+kvDim]
			addBias(q, L.bq)
			addBias(k, L.bk)
			addBias(v, L.bv)
			for hh := 0; hh < m.nHead; hh++ {
				qh := q[hh*hd : (hh+1)*hd]
				if L.qNorm != nil {
					rmsnorm(qh, qh, L.qNorm, m.eps)
				}
				m.rope(qh, pos)
			}
			for hh := 0; hh < m.nKV; hh++ {
				kh := k[hh*hd : (hh+1)*hd]
				if L.kNorm != nil {
					rmsnorm(kh, kh, L.kNorm, m.eps)
				}
				m.rope(kh, pos)
			}
			putF16(L.kc[2*pos*kvDim:], k)
			putF16(L.vc[2*pos*kvDim:], v)
		}

		// atencao: cada posicao olha para tudo antes dela (e ela mesma)
		att := b.att[:T*nq]
		m.Pool.For(T*m.nHead, func(lo, hi int) {
			sc := make([]float32, pos0+T)
			for j := lo; j < hi; j++ {
				t, hh := j/m.nHead, j%m.nHead
				nPos := pos0 + t + 1
				qh := Q[t*qs+qo+hh*hd : t*qs+qo+(hh+1)*hd]
				off := (hh / group) * hd
				maxv := float32(math.Inf(-1))
				for p := 0; p < nPos; p++ {
					s := dotF16(L.kc[2*(p*kvDim+off):2*(p*kvDim+off+hd)], qh) * scale
					sc[p] = s
					if s > maxv {
						maxv = s
					}
				}
				var sum float32
				for p := 0; p < nPos; p++ {
					e := float32(math.Exp(float64(sc[p] - maxv)))
					sc[p] = e
					sum += e
				}
				out := att[t*nq+hh*hd : t*nq+(hh+1)*hd]
				for i := range out {
					out[i] = 0
				}
				inv := 1 / sum
				for p := 0; p < nPos; p++ {
					axpyF16(out, sc[p]*inv, L.vc[2*(p*kvDim+off):2*(p*kvDim+off+hd)])
				}
			}
		})
		m.Pool.Matmul(L.wo, att, T, O)
		if m.lora != nil {
			for t := 0; t < T; t++ {
				m.addLora(li, tO, att[t*nq:(t+1)*nq], O[t*E:(t+1)*E])
			}
		}
		for i := range X {
			X[i] += O[i]
		}

		for t := 0; t < T; t++ {
			rmsnorm(H[t*E:(t+1)*E], X[t*E:(t+1)*E], L.ffnNorm, m.eps)
		}
		F := m.nFF
		var G, U []float32
		var gs, us, uo int
		if L.wgate != nil {
			G, U = b.gate[:T*F], b.up[:T*F]
			m.Pool.Matmul(L.wgate, H, T, G)
			m.Pool.Matmul(L.wup, H, T, U)
			gs, us = F, F
			if m.lora != nil {
				for t := 0; t < T; t++ {
					h := H[t*E : (t+1)*E]
					m.addLora(li, tGate, h, G[t*F:(t+1)*F])
					m.addLora(li, tUp, h, U[t*F:(t+1)*F])
				}
			}
		} else { // gate e up juntos (Phi)
			G = b.gate[:T*2*F]
			m.Pool.Matmul(L.wup, H, T, G)
			U = G
			gs, us, uo = 2*F, 2*F, F
		}
		A := b.up[:T*F] // sem gate separado (Phi), U fica em b.gate e A em b.up
		for t := 0; t < T; t++ {
			g := G[t*gs : t*gs+F]
			u := U[t*us+uo : t*us+uo+F]
			a := A[t*F : (t+1)*F]
			for i := range a {
				a[i] = silu(g[i]) * u[i]
			}
		}
		m.Pool.Matmul(L.wdown, A, T, O)
		if m.lora != nil {
			for t := 0; t < T; t++ {
				m.addLora(li, tDown, A[t*F:(t+1)*F], O[t*E:(t+1)*E])
			}
		}
		for i := range X {
			X[i] += O[i]
		}
		for t := 0; t < T; t++ {
			m.probe.layerDone(li, X[t*E:(t+1)*E])
		}
	}
	m.pos += T
	copy(m.x, X[(T-1)*E:T*E])
}
