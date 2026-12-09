package model

import (
	"fmt"
	"math"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// NemotronH e a arquitetura hibrida da NVIDIA (Nemotron 3 Nano e familia):
// a maioria das camadas e Mamba2 (memoria de estado, sem cache que cresce),
// algumas sao atencao comum (sem RoPE) e as outras sao MLP com ReLU ao quadrado.
// Cada camada tem uma RMSNorm antes e soma o resultado na entrada.
type NemotronH struct {
	Pool                     *Pool
	nEmbd, nHead, hd         int
	nLayer, nVocab, ctx, pos int
	eps                      float32

	// Mamba2
	dInner, dState, nGroup int
	nSHead, sHeadDim       int
	convK, convCh          int

	tokEmbd, output *gguf.Tensor
	outNorm         []float32
	layers          []hLayer

	x, h, o, zx, xbc, y []float32
	q, k, v, att, up    []float32
	logits, scores      []float32
	xq                  []q8
	probe               Probe
}

func (m *NemotronH) Probe() *Probe { return &m.probe }

type hLayer struct {
	norm []float32
	// Mamba2
	in, out                     *gguf.Tensor
	convW, convB, a, d, dtB, gn []float32
	conv, ssm                   []float32 // estado: ultimas entradas da convolucao e memoria
	// atencao
	wq, wk, wv, wo *gguf.Tensor
	nKV            int
	kc, vc         []byte
	// MLP
	wup, wdown *gguf.Tensor
}

func LoadNemotronH(g *gguf.File, ctx, threads int) (*NemotronH, error) {
	key := func(k string) string { return "nemotron_h." + k }
	m := &NemotronH{
		Pool:   NewPool(threads),
		nEmbd:  int(g.Int(key("embedding_length"), 0)),
		nHead:  int(g.Int(key("attention.head_count"), 0)),
		nLayer: int(g.Int(key("block_count"), 0)),
		eps:    float32(g.Float(key("attention.layer_norm_rms_epsilon"), 1e-5)),
		dInner: int(g.Int(key("ssm.inner_size"), 0)),
		dState: int(g.Int(key("ssm.state_size"), 0)),
		nGroup: int(g.Int(key("ssm.group_count"), 1)),
		nSHead: int(g.Int(key("ssm.time_step_rank"), 0)),
		convK:  int(g.Int(key("ssm.conv_kernel"), 4)),
		ctx:    ctx,
	}
	if m.nEmbd == 0 || m.nHead == 0 || m.nLayer == 0 || m.dInner == 0 || m.nSHead == 0 {
		return nil, fmt.Errorf("arquivo Nemotron-H incompleto")
	}
	m.hd = int(g.Int(key("attention.key_length"), int64(m.nEmbd/m.nHead)))
	m.sHeadDim = m.dInner / m.nSHead
	m.convCh = m.dInner + 2*m.nGroup*m.dState
	if trained := int(g.Int(key("context_length"), 0)); trained > 0 && m.ctx > trained {
		m.ctx = trained
	}
	kvs := g.Ints(key("attention.head_count_kv"))
	m.tokEmbd = g.Tensors["token_embd.weight"]
	m.output = g.Tensors["output.weight"]
	if m.output == nil {
		m.output = m.tokEmbd
	}
	m.nVocab = m.output.Rows()
	m.outNorm = f32Tensor(g, "output_norm.weight")

	nFF := 0
	m.layers = make([]hLayer, m.nLayer)
	for i := range m.layers {
		L := &m.layers[i]
		p := fmt.Sprintf("blk.%d.", i)
		L.norm = f32Tensor(g, p+"attn_norm.weight")
		switch {
		case g.Tensors[p+"ssm_in.weight"] != nil:
			L.in = fastQ8(g.Tensors[p+"ssm_in.weight"])
			L.out = g.Tensors[p+"ssm_out.weight"]
			L.convW = f32Tensor(g, p+"ssm_conv1d.weight")
			L.convB = f32Tensor(g, p+"ssm_conv1d.bias")
			L.a = f32Tensor(g, p+"ssm_a")
			L.d = f32Tensor(g, p+"ssm_d")
			L.dtB = f32Tensor(g, p+"ssm_dt.bias")
			L.gn = f32Tensor(g, p+"ssm_norm.weight")
			if L.out == nil || L.convW == nil || L.a == nil || L.d == nil || L.dtB == nil {
				return nil, fmt.Errorf("camada Mamba %d incompleta no arquivo", i)
			}
			L.conv = make([]float32, (m.convK-1)*m.convCh)
			L.ssm = make([]float32, m.nSHead*m.sHeadDim*m.dState)
		case g.Tensors[p+"attn_q.weight"] != nil:
			L.wq = fastQ8(g.Tensors[p+"attn_q.weight"])
			L.wk = fastQ8(g.Tensors[p+"attn_k.weight"])
			L.wv = fastQ8(g.Tensors[p+"attn_v.weight"])
			L.wo = g.Tensors[p+"attn_output.weight"]
			if L.wk == nil || L.wv == nil || L.wo == nil {
				return nil, fmt.Errorf("camada de atencao %d incompleta no arquivo", i)
			}
			L.nKV = L.wk.Rows() / m.hd
			if i < len(kvs) && kvs[i] > 0 {
				L.nKV = int(kvs[i])
			}
			L.kc = make([]byte, 2*m.ctx*L.nKV*m.hd)
			L.vc = make([]byte, 2*m.ctx*L.nKV*m.hd)
		case g.Tensors[p+"ffn_up.weight"] != nil:
			L.wup = fastQ8(g.Tensors[p+"ffn_up.weight"])
			L.wdown = g.Tensors[p+"ffn_down.weight"]
			if L.wdown == nil {
				return nil, fmt.Errorf("camada %d incompleta no arquivo", i)
			}
			nFF = max(nFF, L.wup.Rows())
		default:
			return nil, fmt.Errorf("camada %d de tipo desconhecido", i)
		}
	}
	nq := m.nHead * m.hd
	m.x = make([]float32, m.nEmbd)
	m.h = make([]float32, m.nEmbd)
	m.o = make([]float32, m.nEmbd)
	m.zx = make([]float32, 2*m.dInner+2*m.nGroup*m.dState+m.nSHead)
	m.xbc = make([]float32, m.convCh)
	m.y = make([]float32, m.dInner)
	m.q = make([]float32, nq)
	m.k = make([]float32, nq)
	m.v = make([]float32, nq)
	m.att = make([]float32, nq)
	m.up = make([]float32, nFF)
	m.logits = make([]float32, m.nVocab)
	m.scores = make([]float32, m.nHead*m.ctx)
	m.xq = make([]q8, max(nFF, m.dInner, nq, m.nEmbd)/32)
	return m, nil
}

func (m *NemotronH) Pos() int   { return m.pos }
func (m *NemotronH) Ctx() int   { return m.ctx }
func (m *NemotronH) Vocab() int { return m.nVocab }

// Reset apaga a conversa: a posicao e a memoria das camadas Mamba.
func (m *NemotronH) Reset() {
	m.pos = 0
	for i := range m.layers {
		clear(m.layers[i].conv)
		clear(m.layers[i].ssm)
	}
}
func (m *NemotronH) Forward(tok int32, wantLogits bool) ([]float32, error) {
	if m.pos >= m.ctx {
		return nil, fmt.Errorf("contexto cheio (%d tokens)", m.ctx)
	}
	x := m.x
	dequantRow(m.tokEmbd.Type, m.tokEmbd.Row(int(tok)), x)
	m.probe.begin(m.pos)
	for li := range m.layers {
		L := &m.layers[li]
		rmsnorm(m.h, x, L.norm, m.eps)
		kind := byte('f')
		switch {
		case L.in != nil:
			kind = 'm'
			m.mamba(L)
		case L.wq != nil:
			kind = 'a'
			m.attention(L)
		default:
			m.Pool.Matvec(L.wup, m.h, m.xq, m.up[:L.wup.Rows()])
			up := m.up[:L.wup.Rows()]
			for i, v := range up { // ReLU ao quadrado
				if v < 0 {
					v = 0
				}
				up[i] = v * v
			}
			m.Pool.Matvec(L.wdown, up, m.xq, m.o)
		}
		m.probe.block(kind, m.o, x)
		for i := range x {
			x[i] += m.o[i]
		}
		m.probe.layerDone(li, x)
	}
	m.probe.end()
	m.pos++
	if !wantLogits {
		return nil, nil
	}
	rmsnorm(m.h, x, m.outNorm, m.eps)
	m.Pool.Matvec(m.output, m.h, m.xq, m.logits)
	return m.logits, nil
}

// mamba roda um passo do Mamba2 para o token atual e deixa a saida em m.o.
func (m *NemotronH) mamba(L *hLayer) {
	di, ns, ng := m.dInner, m.dState, m.nGroup
	m.Pool.Matvec(L.in, m.h, m.xq, m.zx)
	z := m.zx[:di]
	in := m.zx[di : di+m.convCh]
	dt := m.zx[di+m.convCh:]

	// convolucao curta no tempo (janela de convK tokens), canal por canal
	k1 := m.convK - 1
	xbc := m.xbc
	for c := 0; c < m.convCh; c++ {
		st := L.conv[c*k1 : (c+1)*k1]
		w := L.convW[c*m.convK : (c+1)*m.convK]
		s := L.convB[c] + w[k1]*in[c]
		for j := 0; j < k1; j++ {
			s += w[j] * st[j]
		}
		copy(st, st[1:])
		st[k1-1] = in[c]
		xbc[c] = silu(s)
	}
	xs := xbc[:di]
	B := xbc[di : di+ng*ns]
	C := xbc[di+ng*ns:]

	// a memoria de cada cabeca: s = s*exp(dt*A) + dt*x*B ; y = s.C + D*x
	hp := m.sHeadDim
	perG := m.nSHead / ng
	y := m.y
	m.Pool.For(m.nSHead, func(lo, hi int) {
		for h := lo; h < hi; h++ {
			d := float64(dt[h] + L.dtB[h])
			if d <= 20 {
				d = math.Log1p(math.Exp(d))
			}
			dA := float32(math.Exp(d * float64(L.a[h])))
			dtf := float32(d)
			g := h / perG
			b := B[g*ns : (g+1)*ns]
			cc := C[g*ns : (g+1)*ns]
			for p := 0; p < hp; p++ {
				xv := xs[h*hp+p]
				xdt := xv * dtf
				st := L.ssm[(h*hp+p)*ns : (h*hp+p+1)*ns]
				var sum float32
				for n := range st {
					v := st[n]*dA + b[n]*xdt
					st[n] = v
					sum += v * cc[n]
				}
				y[h*hp+p] = sum + L.d[h]*xv
			}
		}
	})
	// porta com silu(z) e RMSNorm por grupo
	for i := range y {
		y[i] *= silu(z[i])
	}
	gs := di / ng
	for g := 0; g < ng; g++ {
		seg := y[g*gs : (g+1)*gs]
		var ss float64
		for _, v := range seg {
			ss += float64(v) * float64(v)
		}
		sc := float32(1 / math.Sqrt(ss/float64(gs)+float64(m.eps)))
		for i := range seg {
			seg[i] *= sc
			if L.gn != nil {
				seg[i] *= L.gn[g*gs+i]
			}
		}
	}
	m.Pool.Matvec(L.out, y, m.xq, m.o)
}

// attention e a atencao comum com GQA (o Nemotron-H nao usa RoPE).
func (m *NemotronH) attention(L *hLayer) {
	hd, pos := m.hd, m.pos
	nq := m.nHead * hd
	kvDim := L.nKV * hd
	q, k, v := m.q[:nq], m.k[:kvDim], m.v[:kvDim]
	m.Pool.Matvec(L.wq, m.h, m.xq, q)
	m.Pool.Matvec(L.wk, m.h, m.xq, k)
	m.Pool.Matvec(L.wv, m.h, m.xq, v)
	putF16(L.kc[2*pos*kvDim:], k)
	putF16(L.vc[2*pos*kvDim:], v)
	scale := float32(1 / math.Sqrt(float64(hd)))
	group := m.nHead / L.nKV
	nPos := pos + 1
	att := m.att
	m.Pool.For(m.nHead, func(lo, hi int) {
		for hh := lo; hh < hi; hh++ {
			qh := q[hh*hd : (hh+1)*hd]
			off := (hh / group) * hd
			sc := m.scores[hh*m.ctx : hh*m.ctx+nPos]
			maxv := float32(math.Inf(-1))
			for t := 0; t < nPos; t++ {
				s := dotF16(L.kc[2*(t*kvDim+off):2*(t*kvDim+off+hd)], qh) * scale
				sc[t] = s
				if s > maxv {
					maxv = s
				}
			}
			var sum float32
			for t := range sc {
				e := float32(math.Exp(float64(sc[t] - maxv)))
				sc[t] = e
				sum += e
			}
			out := att[hh*hd : (hh+1)*hd]
			clear(out)
			inv := 1 / sum
			for t := 0; t < nPos; t++ {
				w := sc[t] * inv
				sc[t] = w
				axpyF16(out, w, L.vc[2*(t*kvDim+off):2*(t*kvDim+off+hd)])
			}
		}
	})
	m.probe.attend(m.scores, m.ctx, m.nHead, nPos, 0)
	m.Pool.Matvec(L.wo, att, m.xq, m.o)
}
