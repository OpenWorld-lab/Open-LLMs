package model

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// Treino de verdade: as pecinhas (LoRA) das ultimas camadas aprendem com
// exemplos. A IA roda a conversa inteira de uma vez, mede o erro em cada
// palavra da resposta e volta pelas camadas (gradiente) ate o LoRA.

// ---------- contas em lote (todas as posicoes de uma vez) ----------

func newAux(xq []q8) *aux {
	n := len(xq)
	a := &aux{d: make([]float32, n), dsum: make([]float32, n), d2: make([]float32, 2*n), dh: make([]float32, 2*n)}
	for b := range xq {
		d := xq[b].d
		s0, s1 := float32(xq[b].s[0]), float32(xq[b].s[1])
		a.d[b], a.dsum[b] = d, d*(s0+s1)
		a.d2[2*b], a.d2[2*b+1] = d, d
		a.dh[2*b], a.dh[2*b+1] = d*s0, d*s1
	}
	return a
}

// matmul: Y[t] = W X[t] para as T linhas de X (T x in); Y e T x out. Cada
// linha de W e lida uma vez para todas as posicoes.
func (p *Pool) matmul(w *gguf.Tensor, X []float32, T int, Y []float32) {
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
		xqs := make([][]q8, T)
		auxs := make([]*aux, T)
		for t := range xqs {
			xqs[t] = make([]q8, in/32)
			quantizeQ8(X[t*in:(t+1)*in], xqs[t])
			if row != nil {
				auxs[t] = newAux(xqs[t])
			}
		}
		p.For(out, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				rw := w.Row(r)
				for t := 0; t < T; t++ {
					if row != nil {
						Y[t*out+r] = row(rw, xqs[t], auxs[t])
					} else {
						Y[t*out+r] = dot(rw, xqs[t])
					}
				}
			}
		})
	case gguf.TypeF16:
		p.For(out, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				for t := 0; t < T; t++ {
					Y[t*out+r] = dotF16(w.Row(r), X[t*in:(t+1)*in])
				}
			}
		})
	default:
		p.For(out, func(lo, hi int) {
			buf := make([]float32, in)
			for r := lo; r < hi; r++ {
				dequantRow(w.Type, w.Row(r), buf)
				for t := 0; t < T; t++ {
					Y[t*out+r] = dot32(buf, X[t*in:(t+1)*in])
				}
			}
		})
	}
}

// matmulT: dX[t] += W^T G[t] (a volta do matmul). Cada nucleo cuida de um
// pedaco das linhas de W e soma no seu proprio rascunho.
func (p *Pool) matmulT(w *gguf.Tensor, G []float32, T int, dX []float32) {
	in, out := w.Cols(), w.Rows()
	nw := max(1, min(p.n, out))
	accs := make([][]float32, nw)
	f32 := w.Type == gguf.TypeF32
	var wg sync.WaitGroup
	for k := 0; k < nw; k++ {
		lo, hi := out*k/nw, out*(k+1)/nw
		wg.Add(1)
		go func(k, lo, hi int) {
			defer wg.Done()
			// em blocos de linhas: o pedaco de W fica no cache enquanto cada
			// posicao soma nele (em vez de varrer o rascunho inteiro por linha)
			const tile = 16
			acc := make([]float32, T*in)
			bufs := make([][]float32, tile)
			hs := make([][]byte, tile)
			for i := range bufs {
				bufs[i] = make([]float32, in)
				hs[i] = make([]byte, 2*in)
			}
			for r0 := lo; r0 < hi; r0 += tile {
				r1 := min(r0+tile, hi)
				for r := r0; r < r1; r++ {
					dequantRow(w.Type, w.Row(r), bufs[r-r0])
					if !f32 {
						putF16(hs[r-r0], bufs[r-r0])
					}
				}
				for t := 0; t < T; t++ {
					a := acc[t*in : (t+1)*in]
					gt := G[t*out : (t+1)*out]
					for r := r0; r < r1; r++ {
						g := gt[r]
						if g == 0 {
							continue
						}
						if f32 {
							axpy32(a, g, bufs[r-r0])
						} else {
							axpyF16(a, g, hs[r-r0])
						}
					}
				}
			}
			accs[k] = acc
		}(k, lo, hi)
	}
	wg.Wait()
	p.For(T, func(lo, hi int) {
		for t := lo; t < hi; t++ {
			for _, acc := range accs {
				axpy32(dX[t*in:(t+1)*in], 1, acc[t*in:(t+1)*in])
			}
		}
	})
}

// rmsR faz a RMSNorm e devolve 1/rms (para a volta).
func rmsR(out, x, w []float32, eps float32) float32 {
	var ss float64
	for _, v := range x {
		ss += float64(v) * float64(v)
	}
	s := float32(1 / math.Sqrt(ss/float64(len(x))+float64(eps)))
	for i, v := range x {
		if w != nil {
			out[i] = v * s * w[i]
		} else {
			out[i] = v * s
		}
	}
	return s
}

// rmsBack soma em dx a volta da RMSNorm (x a entrada, s = 1/rms, dy a volta da saida).
func rmsBack(dx, x, w []float32, s float32, dy []float32) {
	var dot float64
	for i, g := range dy {
		if w != nil {
			g *= w[i]
		}
		dot += float64(g) * float64(x[i])
	}
	c := float32(float64(s) * float64(s) * float64(s) * dot / float64(len(x)))
	for i, g := range dy {
		if w != nil {
			g *= w[i]
		}
		dx[i] += s*g - x[i]*c
	}
}

// ropeT e a volta do RoPE (girar para o outro lado).
func (m *Decoder) ropeT(x []float32, pos int) {
	half := m.ropeDim / 2
	c := m.cosTab[pos*half : (pos+1)*half]
	s := m.sinTab[pos*half : (pos+1)*half]
	if m.neox {
		for i := 0; i < half; i++ {
			a, b := x[i], x[i+half]
			x[i] = a*c[i] + b*s[i]
			x[i+half] = -a*s[i] + b*c[i]
		}
		return
	}
	for i := 0; i < half; i++ {
		a, b := x[2*i], x[2*i+1]
		x[2*i] = a*c[i] + b*s[i]
		x[2*i+1] = -a*s[i] + b*c[i]
	}
}

// ---------- o treinador ----------

// Example e uma conversa ja em tokens. Mask[t]: a IA deve acertar IDs[t]
// (vendo so o que veio antes). Normalmente so a resposta conta.
type Example struct {
	IDs  []int32
	Mask []bool
	// o pensamento na entrada da primeira camada com LoRA (em F16): as
	// camadas de baixo nao mudam, entao isso e calculado uma vez so
	base []byte
}

// Prepare roda as camadas congeladas uma vez e guarda o resultado no exemplo.
func (tr *Trainer) Prepare(ex *Example) error {
	if _, err := tr.check(*ex); err != nil {
		return err
	}
	if ex.base == nil {
		x := tr.lower(*ex)
		ex.base = make([]byte, 2*len(x))
		putF16(ex.base, x)
	}
	return nil
}

// lower roda as camadas sem LoRA e devolve o pensamento na entrada da primeira com LoRA.
func (tr *Trainer) lower(ex Example) []float32 {
	m := tr.m
	d := m.nEmbd
	T := len(ex.IDs)
	x := make([]float32, T*d)
	if ex.base != nil {
		for i := range x {
			x[i] = f16(ex.base[2*i:])
		}
		return x
	}
	for t, id := range ex.IDs {
		dequantRow(m.tokEmbd.Type, m.tokEmbd.Row(int(id)), x[t*d:(t+1)*d])
	}
	for li := 0; li < tr.L.From; li++ {
		tr.fwdLayer(li, x, T, false)
	}
	return x
}

type layerAct struct {
	xin, h1, r1  []float32
	qPre, kPre   []float32 // antes da norma de Q/K (Qwen3)
	rq, rk       []float32
	q, k, v      []float32 // q e k ja com RoPE
	P            []float32 // pesos da atencao: nHead x T x T
	att          []float32
	xmid, h2, r2 []float32
	g, u, act    []float32
	U            [nTargets][]float32 // A x de cada alvo do LoRA
}

// Trainer treina um LoRA numa IA (Adam, com corte do gradiente).
type Trainer struct {
	m      *Decoder
	L      *Lora
	grad   [][nTargets]*loraMat
	m1, m2 [][nTargets]*loraMat
	steps  int
	LR     float32
	Clip   float32
}

func zeroLike(l *Lora) [][nTargets]*loraMat {
	z := make([][nTargets]*loraMat, len(l.Layers))
	for i, ly := range l.Layers {
		for t, lm := range ly {
			z[i][t] = &loraMat{In: lm.In, Out: lm.Out, A: make([]float32, len(lm.A)), B: make([]float32, len(lm.B))}
		}
	}
	return z
}

// NewTrainer liga o LoRA na IA (as respostas ja usam o que for aprendido).
func NewTrainer(m *Decoder, l *Lora, lr float32) (*Trainer, error) {
	if err := m.SetLora(l); err != nil {
		return nil, err
	}
	return &Trainer{m: m, L: l, grad: zeroLike(l), m1: zeroLike(l), m2: zeroLike(l), LR: lr, Clip: 1}, nil
}

func (tr *Trainer) check(ex Example) (int, error) {
	if len(ex.IDs) != len(ex.Mask) || len(ex.IDs) < 2 {
		return 0, errors.New("exemplo invalido")
	}
	if len(ex.IDs) > tr.m.ctx {
		return 0, fmt.Errorf("exemplo com %d tokens; o maximo e %d", len(ex.IDs), tr.m.ctx)
	}
	n := 0
	for _, b := range ex.Mask[1:] {
		if b {
			n++
		}
	}
	return n, nil
}

// Step aprende com um lote: devolve o erro medio (perda) antes do passo.
func (tr *Trainer) Step(batch []Example) (float32, error) {
	N := 0
	for _, ex := range batch {
		n, err := tr.check(ex)
		if err != nil {
			return 0, err
		}
		N += n
	}
	if N == 0 {
		return 0, errors.New("nada para aprender no lote")
	}
	for _, ly := range tr.grad {
		for _, g := range ly {
			clear(g.A)
			clear(g.B)
		}
	}
	var loss float64
	w := 1 / float32(N)
	for _, ex := range batch {
		l, _ := tr.run(ex, w, true)
		loss += l
	}
	tr.adam()
	return float32(loss / float64(N)), nil
}

// Loss mede o erro medio num exemplo, sem aprender.
func (tr *Trainer) Loss(ex Example) (float32, error) {
	if _, err := tr.check(ex); err != nil {
		return 0, err
	}
	l, n := tr.run(ex, 0, false)
	if n == 0 {
		return 0, nil
	}
	return float32(l / float64(n)), nil
}

func (tr *Trainer) adam() {
	tr.steps++
	var norm float64
	for _, ly := range tr.grad {
		for _, g := range ly {
			for _, v := range g.A {
				norm += float64(v) * float64(v)
			}
			for _, v := range g.B {
				norm += float64(v) * float64(v)
			}
		}
	}
	norm = math.Sqrt(norm)
	sc := float32(1)
	if tr.Clip > 0 && norm > float64(tr.Clip) {
		sc = float32(float64(tr.Clip) / norm)
	}
	const b1, b2 = 0.9, 0.999
	bc1 := float32(1 - math.Pow(b1, float64(tr.steps)))
	bc2 := float32(1 - math.Pow(b2, float64(tr.steps)))
	upd := func(p, g, m1, m2 []float32) {
		for i := range p {
			gi := g[i] * sc
			m1[i] = b1*m1[i] + (1-b1)*gi
			m2[i] = b2*m2[i] + (1-b2)*gi*gi
			p[i] -= tr.LR * (m1[i] / bc1) / (float32(math.Sqrt(float64(m2[i]/bc2))) + 1e-8)
		}
	}
	for i, ly := range tr.L.Layers {
		for t, lm := range ly {
			upd(lm.A, tr.grad[i][t].A, tr.m1[i][t].A, tr.m2[i][t].A)
			upd(lm.B, tr.grad[i][t].B, tr.m1[i][t].B, tr.m2[i][t].B)
		}
	}
}
func clone(x []float32) []float32 { return append([]float32(nil), x...) }

// run passa um exemplo pela IA inteira; com back, soma os gradientes
// (multiplicados por w) no LoRA. Devolve a soma das perdas e quantas palavras.
func (tr *Trainer) run(ex Example, w float32, back bool) (float64, int) {
	m := tr.m
	T := len(ex.IDs)
	d := m.nEmbd
	x := tr.lower(ex)
	acts := make([]*layerAct, m.nLayer)
	for li := tr.L.From; li < m.nLayer; li++ {
		acts[li] = tr.fwdLayer(li, x, T, back)
	}
	var pos []int
	for t := 0; t+1 < T; t++ {
		if ex.Mask[t+1] {
			pos = append(pos, t)
		}
	}
	var dx []float32
	if back {
		dx = make([]float32, T*d)
	}
	var loss float64
	V := m.nVocab
	const chunk = 32
	H := make([]float32, chunk*d)
	R := make([]float32, chunk)
	logits := make([]float32, chunk*V)
	for c0 := 0; c0 < len(pos); c0 += chunk {
		ps := pos[c0:min(c0+chunk, len(pos))]
		n := len(ps)
		for i, t := range ps {
			R[i] = rmsR(H[i*d:(i+1)*d], x[t*d:(t+1)*d], m.outNorm, m.eps)
		}
		G := logits[:n*V]
		m.Pool.matmul(m.output, H[:n*d], n, G)
		for i, t := range ps {
			l := G[i*V : (i+1)*V]
			tgt := ex.IDs[t+1]
			mx := l[0]
			for _, v := range l {
				mx = max(mx, v)
			}
			var sum float64
			for _, v := range l {
				sum += math.Exp(float64(v - mx))
			}
			loss += math.Log(sum) - float64(l[tgt]-mx)
			if back {
				inv := 1 / sum
				for j, v := range l {
					l[j] = float32(math.Exp(float64(v-mx))*inv) * w
				}
				l[tgt] -= w
			}
		}
		if back {
			dH := make([]float32, n*d)
			m.Pool.matmulT(m.output, G, n, dH)
			for i, t := range ps {
				rmsBack(dx[t*d:(t+1)*d], x[t*d:(t+1)*d], m.outNorm, R[i], dH[i*d:(i+1)*d])
			}
		}
	}
	if back {
		for li := m.nLayer - 1; li >= tr.L.From; li-- {
			tr.backLayer(li, acts[li], dx, T)
			acts[li] = nil
		}
	}
	return loss, len(pos)
}

// lin: Y = W X (+ LoRA). Guarda A X em a, se a nao for nil.
func (tr *Trainer) lin(W *gguf.Tensor, li, tg int, X []float32, T int, Y []float32, a *layerAct) {
	m := tr.m
	m.Pool.matmul(W, X, T, Y)
	lm := tr.L.mat(li, tg)
	if lm == nil {
		return
	}
	r, s, in, out := tr.L.Rank, tr.L.Scale(), lm.In, lm.Out
	U := make([]float32, T*r)
	m.Pool.For(T, func(lo, hi int) {
		for t := lo; t < hi; t++ {
			x, u, y := X[t*in:(t+1)*in], U[t*r:(t+1)*r], Y[t*out:(t+1)*out]
			for j := range u {
				u[j] = dot32(lm.A[j*in:(j+1)*in], x)
			}
			for o := range y {
				y[o] += s * dot32(lm.B[o*r:(o+1)*r], u)
			}
		}
	})
	if a != nil {
		a.U[tg] = U
	}
}

// linBack: a volta de lin. Soma em dX e nos gradientes do LoRA.
func (tr *Trainer) linBack(W *gguf.Tensor, li, tg int, X, U, GY []float32, T int, dX []float32) {
	m := tr.m
	m.Pool.matmulT(W, GY, T, dX)
	lm := tr.L.mat(li, tg)
	if lm == nil {
		return
	}
	gm := tr.grad[li-tr.L.From][tg]
	r, s, in, out := tr.L.Rank, tr.L.Scale(), lm.In, lm.Out
	GU := make([]float32, T*r)
	m.Pool.For(T, func(lo, hi int) {
		for t := lo; t < hi; t++ {
			gu := GU[t*r : (t+1)*r]
			for o, g := range GY[t*out : (t+1)*out] {
				if g != 0 {
					axpy32(gu, g*s, lm.B[o*r:(o+1)*r])
				}
			}
		}
	})
	m.Pool.For(out, func(lo, hi int) {
		for o := lo; o < hi; o++ {
			for t := 0; t < T; t++ {
				if g := GY[t*out+o]; g != 0 {
					axpy32(gm.B[o*r:(o+1)*r], g*s, U[t*r:(t+1)*r])
				}
			}
		}
	})
	m.Pool.For(in, func(lo, hi int) {
		for j := 0; j < r; j++ {
			for t := 0; t < T; t++ {
				if g := GU[t*r+j]; g != 0 {
					axpy32(gm.A[j*in+lo:j*in+hi], g, X[t*in+lo:t*in+hi])
				}
			}
		}
	})
	m.Pool.For(T, func(lo, hi int) {
		for t := lo; t < hi; t++ {
			for j := 0; j < r; j++ {
				if g := GU[t*r+j]; g != 0 {
					axpy32(dX[t*in:(t+1)*in], g, lm.A[j*in:(j+1)*in])
				}
			}
		}
	})
}

// fwdLayer roda uma camada em todas as posicoes (x muda no lugar).
func (tr *Trainer) fwdLayer(li int, x []float32, T int, keep bool) *layerAct {
	m := tr.m
	L := &m.layers[li]
	d, hd := m.nEmbd, m.hd
	nq, kvd, ff := m.nHead*hd, m.nKV*hd, m.nFF
	var a *layerAct
	if keep {
		a = &layerAct{xin: clone(x)}
	}
	h1, r1 := make([]float32, T*d), make([]float32, T)
	for t := 0; t < T; t++ {
		r1[t] = rmsR(h1[t*d:(t+1)*d], x[t*d:(t+1)*d], L.attnNorm, m.eps)
	}
	q, k, v := make([]float32, T*nq), make([]float32, T*kvd), make([]float32, T*kvd)
	tr.lin(L.wq, li, tQ, h1, T, q, a)
	tr.lin(L.wk, li, tK, h1, T, k, a)
	tr.lin(L.wv, li, tV, h1, T, v, a)
	for t := 0; t < T; t++ {
		addBias(q[t*nq:(t+1)*nq], L.bq)
		addBias(k[t*kvd:(t+1)*kvd], L.bk)
		addBias(v[t*kvd:(t+1)*kvd], L.bv)
	}
	var rq, rk []float32
	if L.qNorm != nil {
		if keep {
			a.qPre = clone(q)
		}
		rq = make([]float32, T*m.nHead)
		for i := range rq {
			qh := q[i*hd : (i+1)*hd]
			rq[i] = rmsR(qh, qh, L.qNorm, m.eps)
		}
	}
	if L.kNorm != nil {
		if keep {
			a.kPre = clone(k)
		}
		rk = make([]float32, T*m.nKV)
		for i := range rk {
			kh := k[i*hd : (i+1)*hd]
			rk[i] = rmsR(kh, kh, L.kNorm, m.eps)
		}
	}
	for t := 0; t < T; t++ {
		for h := 0; h < m.nHead; h++ {
			m.rope(q[t*nq+h*hd:t*nq+(h+1)*hd], t)
		}
		for h := 0; h < m.nKV; h++ {
			m.rope(k[t*kvd+h*hd:t*kvd+(h+1)*hd], t)
		}
	}
	P := make([]float32, m.nHead*T*T)
	att := make([]float32, T*nq)
	scale := float32(1 / math.Sqrt(float64(hd)))
	group := m.nHead / m.nKV
	m.Pool.For(m.nHead, func(lo, hi int) {
		for h := lo; h < hi; h++ {
			off := (h / group) * hd
			for t := 0; t < T; t++ {
				qh := q[t*nq+h*hd : t*nq+(h+1)*hd]
				row := P[(h*T+t)*T : (h*T+t)*T+t+1]
				mx := float32(math.Inf(-1))
				for u := range row {
					s := dot32(qh, k[u*kvd+off:u*kvd+off+hd]) * scale
					row[u] = s
					mx = max(mx, s)
				}
				var sum float32
				for u := range row {
					e := float32(math.Exp(float64(row[u] - mx)))
					row[u] = e
					sum += e
				}
				out := att[t*nq+h*hd : t*nq+(h+1)*hd]
				for u := range row {
					row[u] /= sum
					axpy32(out, row[u], v[u*kvd+off:u*kvd+off+hd])
				}
			}
		}
	})
	o := make([]float32, T*d)
	tr.lin(L.wo, li, tO, att, T, o, a)
	for i := range x {
		x[i] += o[i]
	}
	var xmid []float32
	if keep {
		xmid = clone(x)
	}
	h2, r2 := make([]float32, T*d), make([]float32, T)
	for t := 0; t < T; t++ {
		r2[t] = rmsR(h2[t*d:(t+1)*d], x[t*d:(t+1)*d], L.ffnNorm, m.eps)
	}
	g, u := make([]float32, T*ff), make([]float32, T*ff)
	tr.lin(L.wgate, li, tGate, h2, T, g, a)
	tr.lin(L.wup, li, tUp, h2, T, u, a)
	act := make([]float32, T*ff)
	for i := range act {
		act[i] = silu(g[i]) * u[i]
	}
	dn := o
	clear(dn)
	tr.lin(L.wdown, li, tDown, act, T, dn, a)
	for i := range x {
		x[i] += dn[i]
	}
	if keep {
		a.h1, a.r1, a.rq, a.rk = h1, r1, rq, rk
		a.q, a.k, a.v, a.P, a.att = q, k, v, P, att
		a.xmid, a.h2, a.r2 = xmid, h2, r2
		a.g, a.u, a.act = g, u, act
	}
	return a
}

// backLayer: dx chega com a volta da saida da camada e sai com a da entrada.
func (tr *Trainer) backLayer(li int, a *layerAct, dx []float32, T int) {
	m := tr.m
	L := &m.layers[li]
	d, hd := m.nEmbd, m.hd
	nq, kvd, ff := m.nHead*hd, m.nKV*hd, m.nFF

	// rede de neuronios (SwiGLU)
	dact := make([]float32, T*ff)
	tr.linBack(L.wdown, li, tDown, a.act, a.U[tDown], dx, T, dact)
	dg, du := make([]float32, T*ff), make([]float32, T*ff)
	for i, gd := range dact {
		g := a.g[i]
		sg := float32(1 / (1 + math.Exp(float64(-g))))
		du[i] = gd * g * sg
		dg[i] = gd * a.u[i] * sg * (1 + g*(1-sg))
	}
	dh2 := make([]float32, T*d)
	tr.linBack(L.wgate, li, tGate, a.h2, a.U[tGate], dg, T, dh2)
	tr.linBack(L.wup, li, tUp, a.h2, a.U[tUp], du, T, dh2)
	for t := 0; t < T; t++ {
		rmsBack(dx[t*d:(t+1)*d], a.xmid[t*d:(t+1)*d], L.ffnNorm, a.r2[t], dh2[t*d:(t+1)*d])
	}

	// atencao
	datt := make([]float32, T*nq)
	tr.linBack(L.wo, li, tO, a.att, a.U[tO], dx, T, datt)
	dq, dk, dv := make([]float32, T*nq), make([]float32, T*kvd), make([]float32, T*kvd)
	scale := float32(1 / math.Sqrt(float64(hd)))
	group := m.nHead / m.nKV
	m.Pool.For(m.nKV, func(lo, hi int) {
		dP := make([]float32, T)
		for g := lo; g < hi; g++ {
			off := g * hd
			for h := g * group; h < (g+1)*group; h++ {
				for t := 0; t < T; t++ {
					do := datt[t*nq+h*hd : t*nq+(h+1)*hd]
					row := a.P[(h*T+t)*T : (h*T+t)*T+t+1]
					var sum float32
					for u, p := range row {
						dp := dot32(do, a.v[u*kvd+off:u*kvd+off+hd])
						dP[u] = dp
						sum += p * dp
						axpy32(dv[u*kvd+off:u*kvd+off+hd], p, do)
					}
					qh := a.q[t*nq+h*hd : t*nq+(h+1)*hd]
					dqh := dq[t*nq+h*hd : t*nq+(h+1)*hd]
					for u, p := range row {
						ds := p * (dP[u] - sum) * scale
						if ds == 0 {
							continue
						}
						axpy32(dqh, ds, a.k[u*kvd+off:u*kvd+off+hd])
						axpy32(dk[u*kvd+off:u*kvd+off+hd], ds, qh)
					}
				}
			}
		}
	})
	for t := 0; t < T; t++ {
		for h := 0; h < m.nHead; h++ {
			m.ropeT(dq[t*nq+h*hd:t*nq+(h+1)*hd], t)
		}
		for h := 0; h < m.nKV; h++ {
			m.ropeT(dk[t*kvd+h*hd:t*kvd+(h+1)*hd], t)
		}
	}
	tmp := make([]float32, hd)
	if L.qNorm != nil {
		for i := range a.rq {
			clear(tmp)
			rmsBack(tmp, a.qPre[i*hd:(i+1)*hd], L.qNorm, a.rq[i], dq[i*hd:(i+1)*hd])
			copy(dq[i*hd:(i+1)*hd], tmp)
		}
	}
	if L.kNorm != nil {
		for i := range a.rk {
			clear(tmp)
			rmsBack(tmp, a.kPre[i*hd:(i+1)*hd], L.kNorm, a.rk[i], dk[i*hd:(i+1)*hd])
			copy(dk[i*hd:(i+1)*hd], tmp)
		}
	}
	dh1 := dh2
	clear(dh1)
	tr.linBack(L.wq, li, tQ, a.h1, a.U[tQ], dq, T, dh1)
	tr.linBack(L.wk, li, tK, a.h1, a.U[tK], dk, T, dh1)
	tr.linBack(L.wv, li, tV, a.h1, a.U[tV], dv, T, dh1)
	for t := 0; t < T; t++ {
		rmsBack(dx[t*d:(t+1)*d], a.xin[t*d:(t+1)*d], L.attnNorm, a.r1[t], dh1[t*d:(t+1)*d])
	}
}
