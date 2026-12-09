// Package model implementa o forward do Gemma 4 (texto) na CPU.
package model

import (
	"fmt"
	"math"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

type layer struct {
	swa                    bool
	nKV, headDim           int
	ropeBase               float64
	attnNorm, qNorm, kNorm []float32
	postAttnNorm, ffnNorm  []float32
	postFFNNorm            []float32
	outScale               float32
	wq, wk, wv, wo         *gguf.Tensor
	wgate, wup, wdown      *gguf.Tensor
	nFF                    int
	hasKV                  bool // false: reaproveita o cache de uma camada anterior (E2B/E4B)
	// entrada por camada (E2B/E4B)
	inpGate, proj *gguf.Tensor
	postNorm      []float32
	// cache de K e V: [slots][nKV*headDim]
	kc, vc [][]byte // por posicao, F16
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

	// entradas por camada (E2B/E4B): um vetor pequeno por camada vindo do token
	nPL                  int
	plTok, plProj        *gguf.Tensor
	plNorm               []float32
	ple, plRaw, plg, plp []float32

	// buffers de trabalho
	x, h, q, k, v, att, o    []float32
	gate, up, logits, scores []float32
	xq                       []q8
	probe                    Probe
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
	m := &Gemma4{
		G:       g,
		Pool:    NewPool(threads),
		nEmbd:   int(g.Int("gemma4.embedding_length", 0)),
		nHead:   int(g.Int("gemma4.attention.head_count", 0)),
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
	if len(kvHeads) == 0 { // um valor so para todas as camadas
		n := g.Int("gemma4.attention.head_count_kv", int64(m.nHead))
		kvHeads = make([]int64, m.nLayer)
		for i := range kvHeads {
			kvHeads[i] = n
		}
	}
	kvFrom := m.nLayer - int(g.Int("gemma4.attention.shared_kv_layers", 0))
	m.nPL = int(g.Int("gemma4.embedding_length_per_layer_input", 0))
	if m.nPL > 0 {
		m.plTok = g.Tensors["per_layer_token_embd.weight"]
		m.plProj = g.Tensors["per_layer_model_proj.weight"]
		m.plNorm = f32Tensor(g, "per_layer_proj_norm.weight")
		if m.plTok == nil || m.plProj == nil || m.plNorm == nil {
			return nil, fmt.Errorf("entradas por camada incompletas no arquivo")
		}
		m.ple = make([]float32, m.nPL*m.nLayer)
		m.plRaw = make([]float32, m.nPL*m.nLayer)
		m.plg = make([]float32, m.nPL)
		m.plp = make([]float32, m.nEmbd)
	}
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
		L.hasKV = i < kvFrom
		if L.wq == nil || (L.hasKV && L.wk == nil) || L.wo == nil || L.wgate == nil {
			return nil, fmt.Errorf("camada %d incompleta no arquivo", i)
		}
		L.nFF = L.wgate.Rows()
		m.nFF = max(m.nFF, L.nFF)
		if m.nPL > 0 {
			L.inpGate = g.Tensors[p+"inp_gate.weight"]
			L.proj = g.Tensors[p+"proj.weight"]
			L.postNorm = f32Tensor(g, p+"post_norm.weight")
			if L.inpGate == nil || L.proj == nil {
				return nil, fmt.Errorf("camada %d sem entrada propria", i)
			}
		}
		L.slots = ctx
		if L.swa && m.window < ctx {
			L.slots = m.window
		}
		kvDim := L.nKV * L.headDim
		if !L.hasKV {
			// le o cache da ultima camada com cache proprio do mesmo tipo
			src := kvFrom - 1
			if L.swa {
				src = kvFrom - 2
			}
			S := &m.layers[src]
			if S.swa != L.swa || S.headDim != L.headDim || S.nKV != L.nKV {
				return nil, fmt.Errorf("camada %d: cache compartilhado incompativel", i)
			}
			L.kc, L.vc, L.slots = S.kc, S.vc, S.slots
			maxQ = max(maxQ, m.nHead*L.headDim)
			continue
		}
		L.kc = make([][]byte, L.slots)
		L.vc = make([][]byte, L.slots)
		backK := make([]byte, 2*L.slots*kvDim)
		backV := make([]byte, 2*L.slots*kvDim)
		for s := 0; s < L.slots; s++ {
			L.kc[s] = backK[2*s*kvDim : 2*(s+1)*kvDim]
			L.vc[s] = backV[2*s*kvDim : 2*(s+1)*kvDim]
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

func (m *Gemma4) Pos() int   { return m.pos }
func (m *Gemma4) Ctx() int   { return m.ctx }
func (m *Gemma4) Reset()     { m.pos = 0 }
func (m *Gemma4) Vocab() int { return m.nVocab }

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

func (m *Gemma4) Probe() *Probe { return &m.probe }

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
	m.probe.begin(pos)
	if m.nPL > 0 {
		// entrada de cada camada = proj(x) normalizado + tabela do token, tudo / raiz(2)
		dequantRow(m.plTok.Type, m.plTok.Row(int(tok)), m.plRaw)
		m.Pool.Matvec(m.plProj, x, m.xq, m.ple)
		inv2 := float32(1 / math.Sqrt2)
		rawSc := float32(math.Sqrt(float64(m.nPL))) * inv2
		for l := 0; l < m.nLayer; l++ {
			seg := m.ple[l*m.nPL : (l+1)*m.nPL]
			rmsnorm(seg, seg, m.plNorm, m.eps*float32(m.nEmbd))
			raw := m.plRaw[l*m.nPL : (l+1)*m.nPL]
			for i := range seg {
				seg[i] = seg[i]*inv2 + raw[i]*rawSc
			}
		}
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
		if L.hasKV {
			m.Pool.Matvec(L.wk, m.h, m.xq, k)
			if L.wv != nil {
				m.Pool.Matvec(L.wv, m.h, m.xq, v)
			} else {
				copy(v, k)
			}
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
		for hh := 0; hh < L.nKV && L.hasKV; hh++ {
			kh := k[hh*hd : (hh+1)*hd]
			vh := v[hh*hd : (hh+1)*hd]
			rmsnorm(kh, kh, L.kNorm, m.eps)
			rope(kh, pos, L.ropeBase, factors)
			rmsnorm(vh, vh, nil, m.eps)
		}
		if L.hasKV {
			slot := pos % L.slots
			putF16(L.kc[slot], k[:kvDim])
			putF16(L.vc[slot], v[:kvDim])
		}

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
					s := dotF16(L.kc[(first+t)%L.slots][2*kvh*hd:2*(kvh+1)*hd], qh)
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
					sc[t] = w
					axpyF16(out, w, L.vc[(first+t)%L.slots][2*kvh*hd:2*(kvh+1)*hd])
				}
			}
		})
		m.probe.attend(m.scores, m.ctx, m.nHead, nPos, first)
		m.Pool.Matvec(L.wo, att, m.xq, m.o)
		rmsnorm(m.o, m.o, L.postAttnNorm, m.eps)
		m.probe.block('a', m.o, x)
		for i := range x {
			x[i] += m.o[i]
		}

		// FFN: down(gelu(gate) * up)
		rmsnorm(m.h, x, L.ffnNorm, m.eps)
		gate, up := m.gate[:L.nFF], m.up[:L.nFF]
		m.Pool.Matvec(L.wgate, m.h, m.xq, gate)
		m.Pool.Matvec(L.wup, m.h, m.xq, up)
		for i := range gate {
			gate[i] = geluTanh(gate[i]) * up[i]
		}
		m.Pool.Matvec(L.wdown, gate, m.xq, m.o)
		rmsnorm(m.o, m.o, L.postFFNNorm, m.eps)
		m.probe.block('f', m.o, x)
		for i := range x {
			x[i] += m.o[i]
		}
		if m.nPL > 0 {
			// x += norm(proj(gelu(gate(x)) * entrada_da_camada))
			m.Pool.Matvec(L.inpGate, x, m.xq, m.plg)
			pl := m.ple[li*m.nPL : (li+1)*m.nPL]
			for i := range m.plg {
				m.plg[i] = geluTanh(m.plg[i]) * pl[i]
			}
			m.Pool.Matvec(L.proj, m.plg, m.xq, m.plp)
			rmsnorm(m.plp, m.plp, L.postNorm, m.eps)
			for i := range x {
				x[i] += m.plp[i]
			}
		}
		if L.outScale != 1 {
			for i := range x {
				x[i] *= L.outScale
			}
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
	if m.softcap > 0 {
		for i, l := range m.logits {
			m.logits[i] = float32(math.Tanh(float64(l/m.softcap))) * m.softcap
		}
	}
	return m.logits, nil
}
