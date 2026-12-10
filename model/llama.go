package model

import (
	"fmt"
	"math"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// LM e o que o chat precisa de qualquer modelo.
type LM interface {
	Forward(tok int32, wantLogits bool) ([]float32, error)
	Pos() int
	Ctx() int
	Reset()
	Vocab() int
}

// Open escolhe a implementacao pela arquitetura do arquivo.
func Open(g *gguf.File, ctx, threads int) (LM, error) {
	switch a := g.String("general.architecture"); a {
	case "gemma4":
		return Load(g, ctx, threads)
	case "llama", "qwen2", "qwen3", "phi3":
		return LoadDecoder(g, ctx, threads)
	case "nemotron_h":
		return LoadNemotronH(g, ctx, threads)
	default:
		return nil, fmt.Errorf("arquitetura %q ainda nao suportada pelo motor", a)
	}
}

type dlayer struct {
	attnNorm, ffnNorm []float32
	qNorm, kNorm      []float32
	bq, bk, bv        []float32 // bias de Q, K e V (Qwen2)
	wq, wk, wv, wqkv  *gguf.Tensor
	wo                *gguf.Tensor
	wgate, wup, wdown *gguf.Tensor
	kc, vc            []byte // [ctx][kvDim] em F16
}

// Decoder e o transformer "classico" (Llama, Qwen3, Phi-3/4):
// RMSNorm -> atencao com GQA e RoPE -> RMSNorm -> SwiGLU.
type Decoder struct {
	arch                     string
	Pool                     *Pool
	nEmbd, nHead, nKV, hd    int
	nFF, nLayer, nVocab, ctx int
	ropeDim                  int
	ropeBase                 float64
	neox                     bool
	ropeFactors              []float32
	ropeScale                float32 // multiplica cos/sin (Phi longrope)
	eps                      float32
	tokEmbd, output          *gguf.Tensor
	outNorm                  []float32
	layers                   []dlayer
	pos                      int
	cosTab, sinTab           []float32 // [ctx][ropeDim/2]

	x, h, q, k, v, att, o []float32
	qkv, gate, up, logits []float32
	scores                []float32
	xq                    []q8
	probe                 Probe
	lora                  *Lora     // pecinhas treinadas (nil: nenhuma)
	lu                    []float32 // buffer do LoRA
	bb                    *decBatch // buffers da leitura em bloco
}

func (m *Decoder) Probe() *Probe { return &m.probe }

func LoadDecoder(g *gguf.File, ctx, threads int) (*Decoder, error) {
	a := g.String("general.architecture")
	key := func(k string) string { return a + "." + k }
	m := &Decoder{
		arch:     a,
		Pool:     NewPool(threads),
		nEmbd:    int(g.Int(key("embedding_length"), 0)),
		nHead:    int(g.Int(key("attention.head_count"), 0)),
		nFF:      int(g.Int(key("feed_forward_length"), 0)),
		nLayer:   int(g.Int(key("block_count"), 0)),
		eps:      float32(g.Float(key("attention.layer_norm_rms_epsilon"), 1e-5)),
		ropeBase: g.Float(key("rope.freq_base"), 10000),
		ctx:      ctx,
		neox:     a != "llama",
	}
	m.nKV = int(g.Int(key("attention.head_count_kv"), int64(m.nHead)))
	m.hd = int(g.Int(key("attention.key_length"), int64(m.nEmbd/m.nHead)))
	m.ropeDim = int(g.Int(key("rope.dimension_count"), int64(m.hd)))
	if trained := int(g.Int(key("context_length"), 0)); trained > 0 && m.ctx > trained {
		m.ctx = trained
	}
	m.tokEmbd = g.Tensors["token_embd.weight"]
	m.output = g.Tensors["output.weight"]
	if m.output == nil {
		m.output = m.tokEmbd
	}
	m.nVocab = m.output.Rows()
	m.outNorm = f32Tensor(g, "output_norm.weight")
	m.ropeFactors = f32Tensor(g, "rope_freqs.weight")
	m.ropeScale = 1
	if a == "phi3" {
		// longrope: fatores curtos ate o contexto original, longos depois
		orig := int(g.Int(key("rope.scaling.original_context_length"), 4096))
		if m.ctx > orig {
			m.ropeFactors = f32Tensor(g, "rope_factors_long.weight")
		} else {
			m.ropeFactors = f32Tensor(g, "rope_factors_short.weight")
		}
		m.ropeScale = float32(g.Float(key("rope.scaling.attn_factor"), 1))
	}

	m.layers = make([]dlayer, m.nLayer)
	for i := range m.layers {
		L := &m.layers[i]
		p := fmt.Sprintf("blk.%d.", i)
		L.attnNorm = f32Tensor(g, p+"attn_norm.weight")
		L.ffnNorm = f32Tensor(g, p+"ffn_norm.weight")
		L.qNorm = f32Tensor(g, p+"attn_q_norm.weight")
		L.kNorm = f32Tensor(g, p+"attn_k_norm.weight")
		L.wq = g.Tensors[p+"attn_q.weight"]
		L.wk = g.Tensors[p+"attn_k.weight"]
		L.wv = g.Tensors[p+"attn_v.weight"]
		L.wqkv = g.Tensors[p+"attn_qkv.weight"]
		L.wo = g.Tensors[p+"attn_output.weight"]
		L.wgate = g.Tensors[p+"ffn_gate.weight"]
		L.wup = g.Tensors[p+"ffn_up.weight"]
		L.wdown = g.Tensors[p+"ffn_down.weight"]
		if (L.wqkv == nil && (L.wq == nil || L.wk == nil || L.wv == nil)) || L.wo == nil || L.wup == nil || L.wdown == nil {
			return nil, fmt.Errorf("camada %d incompleta no arquivo", i)
		}
		if g.Tensors[p+"attn_qkv.bias"] != nil {
			return nil, fmt.Errorf("modelos com bias no QKV junto ainda nao suportados")
		}
		L.bq = f32Tensor(g, p+"attn_q.bias")
		L.bk = f32Tensor(g, p+"attn_k.bias")
		L.bv = f32Tensor(g, p+"attn_v.bias")
	}
	m.setup()
	return m, nil
}

// setup cria o cache da conversa, as tabelas do RoPE e os buffers.
func (m *Decoder) setup() {
	kvDim := m.nKV * m.hd
	for i := range m.layers {
		m.layers[i].kc = make([]byte, 2*m.ctx*kvDim)
		m.layers[i].vc = make([]byte, 2*m.ctx*kvDim)
	}
	// tabela de seno/cosseno do RoPE para todas as posicoes
	half := m.ropeDim / 2
	m.cosTab = make([]float32, m.ctx*half)
	m.sinTab = make([]float32, m.ctx*half)
	for i := 0; i < half; i++ {
		f := math.Pow(m.ropeBase, -2*float64(i)/float64(m.ropeDim))
		if m.ropeFactors != nil {
			f /= float64(m.ropeFactors[i])
		}
		for p := 0; p < m.ctx; p++ {
			th := float64(p) * f
			m.cosTab[p*half+i] = float32(math.Cos(th)) * m.ropeScale
			m.sinTab[p*half+i] = float32(math.Sin(th)) * m.ropeScale
		}
	}

	nq := m.nHead * m.hd
	m.x = make([]float32, m.nEmbd)
	m.h = make([]float32, m.nEmbd)
	m.q = make([]float32, nq)
	m.k = make([]float32, kvDim)
	m.v = make([]float32, kvDim)
	m.qkv = make([]float32, nq+2*kvDim)
	m.att = make([]float32, nq)
	m.o = make([]float32, m.nEmbd)
	m.gate = make([]float32, 2*m.nFF)
	m.up = make([]float32, m.nFF)
	m.logits = make([]float32, m.nVocab)
	m.scores = make([]float32, m.nHead*m.ctx)
	m.xq = make([]q8, max(m.nFF, nq, m.nEmbd)/32)
}

func (m *Decoder) Pos() int   { return m.pos }
func (m *Decoder) Ctx() int   { return m.ctx }
func (m *Decoder) Reset()     { m.pos = 0 }
func (m *Decoder) Vocab() int { return m.nVocab }

func (m *Decoder) rope(x []float32, pos int) {
	half := m.ropeDim / 2
	c := m.cosTab[pos*half : (pos+1)*half]
	s := m.sinTab[pos*half : (pos+1)*half]
	if m.neox {
		for i := 0; i < half; i++ {
			a, b := x[i], x[i+half]
			x[i] = a*c[i] - b*s[i]
			x[i+half] = a*s[i] + b*c[i]
		}
		return
	}
	for i := 0; i < half; i++ {
		a, b := x[2*i], x[2*i+1]
		x[2*i] = a*c[i] - b*s[i]
		x[2*i+1] = a*s[i] + b*c[i]
	}
}

func silu(x float32) float32 { return x / (1 + float32(math.Exp(float64(-x)))) }

func (m *Decoder) Forward(tok int32, wantLogits bool) ([]float32, error) {
	if m.pos >= m.ctx {
		return nil, fmt.Errorf("contexto cheio (%d tokens)", m.ctx)
	}
	pos := m.pos
	x := m.x
	dequantRow(m.tokEmbd.Type, m.tokEmbd.Row(int(tok)), x)
	hd := m.hd
	nq := m.nHead * hd
	kvDim := m.nKV * hd
	scale := float32(1 / math.Sqrt(float64(hd)))
	group := m.nHead / m.nKV
	m.probe.begin(pos)

	for li := range m.layers {
		L := &m.layers[li]
		rmsnorm(m.h, x, L.attnNorm, m.eps)
		q, k, v := m.q, m.k, m.v
		if L.wqkv != nil {
			m.Pool.Matvec(L.wqkv, m.h, m.xq, m.qkv)
			q, k, v = m.qkv[:nq], m.qkv[nq:nq+kvDim], m.qkv[nq+kvDim:]
		} else {
			m.Pool.Matvec(L.wq, m.h, m.xq, q)
			m.Pool.Matvec(L.wk, m.h, m.xq, k)
			m.Pool.Matvec(L.wv, m.h, m.xq, v)
			if m.lora != nil {
				m.addLora(li, tQ, m.h, q)
				m.addLora(li, tK, m.h, k)
				m.addLora(li, tV, m.h, v)
			}
		}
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
		putF16(L.kc[2*pos*kvDim:], k[:kvDim])
		putF16(L.vc[2*pos*kvDim:], v[:kvDim])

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
				for i := range out {
					out[i] = 0
				}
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
		if m.lora != nil {
			m.addLora(li, tO, att, m.o)
		}
		m.probe.block('a', m.o, x)
		for i := range x {
			x[i] += m.o[i]
		}

		rmsnorm(m.h, x, L.ffnNorm, m.eps)
		var gate, up []float32
		if L.wgate != nil {
			gate, up = m.gate[:m.nFF], m.up
			m.Pool.Matvec(L.wgate, m.h, m.xq, gate)
			m.Pool.Matvec(L.wup, m.h, m.xq, up)
			if m.lora != nil {
				m.addLora(li, tGate, m.h, gate)
				m.addLora(li, tUp, m.h, up)
			}
		} else { // gate e up juntos (Phi)
			m.Pool.Matvec(L.wup, m.h, m.xq, m.gate)
			gate, up = m.gate[:m.nFF], m.gate[m.nFF:]
		}
		for i := range gate {
			gate[i] = silu(gate[i]) * up[i]
		}
		m.Pool.Matvec(L.wdown, gate, m.xq, m.o)
		if m.lora != nil {
			m.addLora(li, tDown, gate, m.o)
		}
		m.probe.block('f', m.o, x)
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

func addBias(x, b []float32) {
	for i := range b {
		x[i] += b[i]
	}
}
