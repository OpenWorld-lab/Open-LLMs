// Package model implementa o forward do Gemma 4 (texto) na CPU.
package model

import (
	"fmt"
	"math"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

type layer struct {
	swa                     bool
	nKV, headDim            int
	ropeBase                float64
	attnNorm, qNorm, kNorm  []float32
	postAttnNorm, ffnNorm   []float32
	postFFNNorm             []float32
	outScale                float32
	wq, wk, wv, wo          *gguf.Tensor
	wgate, wup, wdown       *gguf.Tensor
	// cache de K e V: [slots][nKV*headDim]
	kc, vc [][]float32
	slots  int
}

type Gemma4 struct {
	G                         *gguf.File
	Pool                      *Pool
	nEmbd, nHead, nFF, nVocab int
	nLayer, window, ctx       int
	eps                       float32
	softcap                   float32
	ropeFactors               []float32
	tokEmbd, output           *gguf.Tensor
	outNorm                   []float32
	layers                    []layer
	pos                       int

	// buffers de trabalho
	x, h, q, k, v, att, o      []float32
	gate, up, logits, scores   []float32
	xq                         []q8
}

func f32Tensor(g *gguf.File, name string) []float32 {
	t := g.Tensors[name]
	if t == nil {
		return nil
	}
	if t.Type != gguf.TypeF32 {
		out := make([]float32, t.NumElements())
		dequantRow(t.Type, t.Data, out)
		return out
	}
	return floats32(t.Data)
}

func Load(g *gguf.File, ctx, threads int) (*Gemma4, error) {
	if a := g.String("general.architecture"); a != "gemma4" {
		return nil, fmt.Errorf("arquitetura %q ainda nao suportada (so gemma4)", a)
	}
	if g.Int("gemma4.embedding_length_per_layer_input", 0) != 0 || g.Int("gemma4.attention.shared_kv_layers", 0) != 0 {
		return nil, fmt.Errorf("variantes E2B/E4B do Gemma 4 ainda nao suportadas")
	}
	m := &Gemma4{
		G:       g,
		Pool:    NewPool(threads),
		nEmbd:   int(g.Int("gemma4.embedding_length", 0)),
		nHead:   int(g.Int("gemma4.attention.head_count", 0)),
		nFF:     int(g.Int("gemma4.feed_forward_length", 0)),
		nLayer:  int(g.Int("gemma4.block_count", 0)),
		window:  int(g.Int("gemma4.attention.sliding_window", 1024)),
		eps:     float32(g.Float("gemma4.attention.layer_norm_rms_epsilon", 1e-6)),
		softcap: float32(g.Float("gemma4.final_logit_softcapping", 0)),
		ctx:     ctx,
	}
	m.tokEmbd = g.Tensors["token_embd.weight"]
	m.output = g.Tensors["output.weight"]
	if m.output == nil {
		m.output = m.tokEmbd
	}
	m.nVocab = m.output.Rows()
	m.outNorm = f32Tensor(g, "output_norm.weight")
	m.ropeFactors = f32Tensor(g, "rope_freqs.weight")

	swaPat := g.Ints("gemma4.attention.sliding_window_pattern")
	kvHeads := g.Ints("gemma4.attention.head_count_kv")
	hdFull := int(g.Int("gemma4.attention.key_length", 0))
	hdSWA := int(g.Int("gemma4.attention.key_length_swa", 0))
	baseFull := g.Float("gemma4.rope.freq_base", 1e6)
	baseSWA := g.Float("gemma4.rope.freq_base_swa", 1e4)

	maxQ, maxKV := 0, 0
	m.layers = make([]layer, m.nLayer)
	for i := range m.layers {
		L := &m.layers[i]
		p := fmt.Sprintf("blk.%d.", i)
		L.swa = swaPat[i] != 0
		L.nKV = int(kvHeads[i])
		if L.swa {
			L.headDim, L.ropeBase = hdSWA, baseSWA
		} else {
			L.headDim, L.ropeBase = hdFull, baseFull
		}
		L.attnNorm = f32Tensor(g, p+"attn_norm.weight")
		L.qNorm = f32Tensor(g, p+"attn_q_norm.weight")
		L.kNorm = f32Tensor(g, p+"attn_k_norm.weight")
		L.postAttnNorm = f32Tensor(g, p+"post_attention_norm.weight")
		L.ffnNorm = f32Tensor(g, p+"ffn_norm.weight")
		L.postFFNNorm = f32Tensor(g, p+"post_ffw_norm.weight")
		L.outScale = 1
		if s := f32Tensor(g, p+"layer_output_scale.weight"); s != nil {
			L.outScale = s[0]
		}
		L.wq = g.Tensors[p+"attn_q.weight"]
		L.wk = g.Tensors[p+"attn_k.weight"]
		L.wv = g.Tensors[p+"attn_v.weight"] // ausente nas camadas globais: V = K
		L.wo = g.Tensors[p+"attn_output.weight"]
		L.wgate = g.Tensors[p+"ffn_gate.weight"]
		L.wup = g.Tensors[p+"ffn_up.weight"]
		L.wdown = g.Tensors[p+"ffn_down.weight"]
		if L.wq == nil || L.wk == nil || L.wo == nil || L.wgate == nil {
			return nil, fmt.Errorf("camada %d incompleta no arquivo", i)
		}
		L.slots = ctx
		if L.swa && m.window < ctx {
			L.slots = m.window
		}
		kvDim := L.nKV * L.headDim
		L.kc = make([][]float32, L.slots)
		L.vc = make([][]float32, L.slots)
		backK := make([]float32, L.slots*kvDim)
		backV := make([]float32, L.slots*kvDim)
		for s := 0; s < L.slots; s++ {
			L.kc[s] = backK[s*kvDim : (s+1)*kvDim]
			L.vc[s] = backV[s*kvDim : (s+1)*kvDim]
		}
		maxQ = max(maxQ, m.nHead*L.headDim)
		maxKV = max(maxKV, kvDim)
	}
	m.x = make([]float32, m.nEmbd)
	m.h = make([]float32, m.nEmbd)
	m.q = make([]float32, maxQ)
	m.k = make([]float32, maxKV)
	m.v = make([]float32, maxKV)
	m.att = make([]float32, maxQ)
	m.o = make([]float32, m.nEmbd)
	m.gate = make([]float32, m.nFF)
	m.up = make([]float32, m.nFF)
	m.logits = make([]float32, m.nVocab)
	m.scores = make([]float32, m.nHead*ctx)
	m.xq = make([]q8, max(m.nFF, maxQ, m.nEmbd)/32)
	return m, nil
}

func (m *Gemma4) Pos() int    { return m.pos }
func (m *Gemma4) Ctx() int    { return m.ctx }
func (m *Gemma4) Reset()      { m.pos = 0 }
func (m *Gemma4) Vocab() int  { return m.nVocab }

func rmsnorm(out, x, w []float32, eps float32) {
	var ss float64
	for _, v := range x {
		ss += float64(v) * float64(v)
	}
	s := float32(1 / math.Sqrt(ss/float64(len(x))+float64(eps)))
	if w == nil {
		for i, v := range x {
			out[i] = v * s
		}
		return
	}
	for i, v := range x {
		out[i] = v * s * w[i]
	}
}

// rope estilo NEOX: gira os pares (i, i+n/2).
func rope(x []float32, pos int, base float64, factors []float32) {
	n := len(x)
	half := n / 2
	for i := 0; i < half; i++ {
		theta := float64(pos) * math.Pow(base, -2*float64(i)/float64(n))
		if factors != nil {
			theta /= float64(factors[i])
		}
		c, s := math.Cos(theta), math.Sin(theta)
		a, b := float64(x[i]), float64(x[i+half])
		x[i] = float32(a*c - b*s)
		x[i+half] = float32(a*s + b*c)
	}
}

func geluTanh(x float32) float32 {
	const k = 0.7978845608028654 // sqrt(2/pi)
	f := float64(x)
	return float32(0.5 * f * (1 + math.Tanh(k*(f+0.044715*f*f*f))))
}

// Forward processa um token na posicao atual e devolve os logits do proximo.
// Com wantLogits=false (prefill) pula a camada de saida.
func (m *Gemma4) Forward(tok int32, wantLogits bool) ([]float32, error) {
	if m.pos >= m.ctx {
		return nil, fmt.Errorf("contexto cheio (%d tokens)", m.ctx)
	}
	pos := m.pos
	x := m.x
	dequantRow(m.tokEmbd.Type, m.tokEmbd.Row(int(tok)), x)
	sc := float32(math.Sqrt(float64(m.nEmbd)))
	for i := range x {
		x[i] *= sc
	}

	for li := range m.layers {
		L := &m.layers[li]
		hd := L.headDim
		nq := m.nHead * hd
		kvDim := L.nKV * hd

		rmsnorm(m.h, x, L.attnNorm, m.eps)
		q := m.q[:nq]
		k := m.k[:kvDim]
		v := m.v[:kvDim]
		m.Pool.Matvec(L.wq, m.h, m.xq, q)
		m.Pool.Matvec(L.wk, m.h, m.xq, k)
		if L.wv != nil {
			m.Pool.Matvec(L.wv, m.h, m.xq, v)
		} else {
			copy(v, k)
		}
		var factors []float32
		if !L.swa {
			factors = m.ropeFactors
		}
		for hh := 0; hh < m.nHead; hh++ {
			qh := q[hh*hd : (hh+1)*hd]
			rmsnorm(qh, qh, L.qNorm, m.eps)
			rope(qh, pos, L.ropeBase, factors)
		}
		for hh := 0; hh < L.nKV; hh++ {
			kh := k[hh*hd : (hh+1)*hd]
			vh := v[hh*hd : (hh+1)*hd]
			rmsnorm(kh, kh, L.kNorm, m.eps)
			rope(kh, pos, L.ropeBase, factors)
			rmsnorm(vh, vh, nil, m.eps)
		}
		slot := pos % L.slots
		copy(L.kc[slot], k)
		copy(L.vc[slot], v)

		// atencao (escala 1.0: q e k ja normalizados)
		first := 0
		if L.swa && pos-m.window+1 > 0 {
			first = pos - m.window + 1
		}
		nPos := pos - first + 1
		group := m.nHead / L.nKV
		att := m.att[:nq]
		m.Pool.For(m.nHead, func(lo, hi int) {
			for hh := lo; hh < hi; hh++ {
				qh := q[hh*hd : (hh+1)*hd]
				kvh := hh / group
				sc := m.scores[hh*m.ctx : hh*m.ctx+nPos]
				maxv := float32(math.Inf(-1))
				for t := 0; t < nPos; t++ {
					kr := L.kc[(first+t)%L.slots][kvh*hd : (kvh+1)*hd]
					var s float32
					for i, qv := range qh {
						s += qv * kr[i]
					}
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
				for i := range out {
					out[i] = 0
				}
				for t := 0; t < nPos; t++ {
					w := sc[t] / sum
					vr := L.vc[(first+t)%L.slots][kvh*hd : (kvh+1)*hd]
					for i := range out {
						out[i] += w * vr[i]
					}
				}
			}
		})
		m.Pool.Matvec(L.wo, att, m.xq, m.o)
		rmsnorm(m.o, m.o, L.postAttnNorm, m.eps)
		for i := range x {
			x[i] += m.o[i]
		}

		// FFN: down(gelu(gate) * up)
		rmsnorm(m.h, x, L.ffnNorm, m.eps)
		m.Pool.Matvec(L.wgate, m.h, m.xq, m.gate)
		m.Pool.Matvec(L.wup, m.h, m.xq, m.up)
		for i := range m.gate {
			m.gate[i] = geluTanh(m.gate[i]) * m.up[i]
		}
		m.Pool.Matvec(L.wdown, m.gate, m.xq, m.o)
		rmsnorm(m.o, m.o, L.postFFNNorm, m.eps)
		for i := range x {
			x[i] = (x[i] + m.o[i]) * L.outScale
		}
	}
	m.pos++
	if !wantLogits {
		return nil, nil
	}
	rmsnorm(m.h, x, m.outNorm, m.eps)
	m.Pool.Matvec(m.output, m.h, m.xq, m.logits)
	if m.softcap > 0 {
		for i, l := range m.logits {
			m.logits[i] = float32(math.Tanh(float64(l/m.softcap))) * m.softcap
		}
	}
	return m.logits, nil
}
