// Package convert transforma um modelo do Hugging Face (config.json,
// *.safetensors e tokenizer.json) num arquivo GGUF que o Open-LLMs le,
// comprimido em Q8_0, Q4_0 ou F16. Nao usa nenhuma ferramenta de fora.
package convert

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// Options configura a conversao.
type Options struct {
	Dir  string // pasta com config.json, *.safetensors e tokenizer.json
	Out  string // arquivo .gguf de saida
	Type string // "q8_0" (padrao), "q4_k", "q4_0" ou "f16"
	Name string // nome do modelo (opcional)
	// Progress recebe (tensores prontos, total).
	Progress func(done, total int)
}

type hfConfig struct {
	Arch       string
	ModelType  string
	Hidden     int
	Layers     int
	Heads      int
	KVHeads    int
	HeadDim    int
	FF         int
	Ctx        int
	Eps        float64
	RopeTheta  float64
	VocabSize  int
	Tied       bool
	BOS, EOS   int
	Pad        int
	RopeScale  map[string]any
	ArchString string
	Raw        map[string]any // o config.json inteiro (campos proprios de cada arquitetura)
}

// archs diz, para cada classe do transformers, a arquitetura GGUF.
var archs = map[string]string{
	"Qwen3ForCausalLM": "qwen3",
	"Qwen2ForCausalLM": "qwen2",
	"LlamaForCausalLM": "llama",
	// Mistral usa a mesma arquitetura do Llama no GGUF
	"MistralForCausalLM": "llama",
	// Gemma 2 e Gemma 3 (so o texto; a parte de imagem do Gemma 3 4B+ fica de fora)
	"Gemma2ForCausalLM":              "gemma2",
	"Gemma3ForCausalLM":              "gemma3",
	"Gemma3ForConditionalGeneration": "gemma3",
	// Nemotron-H da NVIDIA (Nemotron 3 Nano e familia): camadas Mamba2 + atencao + MLP
	"NemotronHForCausalLM": "nemotron_h",
}

// Supported lista as classes do transformers que o conversor aceita.
func Supported() []string {
	var s []string
	for k := range archs {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}

func readConfig(dir string) (*hfConfig, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, fmt.Errorf("falta o config.json: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	// modelos com imagem (Gemma 3 4B+) guardam o texto em text_config
	if tc, ok := m["text_config"].(map[string]any); ok {
		for k, v := range tc {
			m[k] = v
		}
	}
	num := func(k string, def float64) float64 {
		if v, ok := m[k].(float64); ok {
			return v
		}
		return def
	}
	id := func(k string) int {
		switch v := m[k].(type) {
		case float64:
			return int(v)
		case []any: // lista: o primeiro e o principal
			if len(v) > 0 {
				if f, ok := v[0].(float64); ok {
					return int(f)
				}
			}
		}
		return -1
	}
	c := &hfConfig{
		Hidden: int(num("hidden_size", 0)), Layers: int(num("num_hidden_layers", 0)),
		Heads: int(num("num_attention_heads", 0)), FF: int(num("intermediate_size", 0)),
		Ctx: int(num("max_position_embeddings", 4096)), Eps: num("rms_norm_eps", 1e-6),
		RopeTheta: num("rope_theta", 10000), VocabSize: int(num("vocab_size", 0)),
		BOS: id("bos_token_id"), EOS: id("eos_token_id"), Pad: id("pad_token_id"),
	}
	c.Raw = m
	c.ModelType, _ = m["model_type"].(string)
	c.Tied, _ = m["tie_word_embeddings"].(bool)
	c.KVHeads = int(num("num_key_value_heads", float64(c.Heads)))
	if strings.HasPrefix(c.ModelType, "gemma") {
		c.Tied = true // o Gemma sempre usa a tabela de palavras na saida
		if _, ok := m["rope_theta"]; !ok && strings.HasPrefix(c.ModelType, "gemma3") {
			c.RopeTheta = 1e6
		}
	}
	if a, ok := m["architectures"].([]any); ok && len(a) > 0 {
		c.ArchString, _ = a[0].(string)
	}
	c.Arch = archs[c.ArchString]
	if c.Arch == "" {
		return nil, fmt.Errorf("arquitetura %q ainda nao suportada pelo conversor (aceitas: %s)", c.ArchString, strings.Join(Supported(), ", "))
	}
	if c.Hidden == 0 || c.Layers == 0 || c.Heads == 0 || c.FF == 0 || c.VocabSize == 0 {
		return nil, fmt.Errorf("config.json incompleto")
	}
	c.HeadDim = int(num("head_dim", float64(c.Hidden/c.Heads)))
	c.RopeScale, _ = m["rope_scaling"].(map[string]any)
	// eos/pad que faltam vem do generation_config.json
	if b, err := os.ReadFile(filepath.Join(dir, "generation_config.json")); err == nil {
		var g map[string]any
		if json.Unmarshal(b, &g) == nil {
			gm := m
			m = g
			if c.EOS < 0 {
				c.EOS = id("eos_token_id")
			}
			if c.Pad < 0 {
				c.Pad = id("pad_token_id")
			}
			if c.BOS < 0 {
				c.BOS = id("bos_token_id")
			}
			m = gm
		}
	}
	return c, nil
}

var layerRe = regexp.MustCompile(`^(?:model|backbone)\.layers\.(\d+)\.(.+)$`)

// gemmaNames: no Gemma 2 e 3 cada camada tem normas antes e depois da
// atencao e da rede (a post_attention_layernorm nao e a do Llama).
var gemmaNames = map[string]string{
	"post_attention_layernorm.weight":   "post_attention_norm.weight",
	"pre_feedforward_layernorm.weight":  "ffn_norm.weight",
	"post_feedforward_layernorm.weight": "post_ffw_norm.weight",
}

// textName tira o prefixo dos modelos com imagem e diz se o tensor e de
// imagem (fica de fora).
func textName(n string) (string, bool) {
	for _, p := range []string{"vision_tower.", "multi_modal_projector.", "model.vision_tower.", "model.multi_modal_projector."} {
		if strings.HasPrefix(n, p) {
			return "", false
		}
	}
	switch {
	case strings.HasPrefix(n, "language_model.model."):
		return "model." + strings.TrimPrefix(n, "language_model.model."), true
	case strings.HasPrefix(n, "model.language_model."):
		return "model." + strings.TrimPrefix(n, "model.language_model."), true
	case strings.HasPrefix(n, "language_model."):
		return strings.TrimPrefix(n, "language_model."), true
	}
	return n, true
}

var layerNames = map[string]string{
	"input_layernorm.weight":          "attn_norm.weight",
	"post_attention_layernorm.weight": "ffn_norm.weight",
	"self_attn.q_proj.weight":         "attn_q.weight",
	"self_attn.k_proj.weight":         "attn_k.weight",
	"self_attn.v_proj.weight":         "attn_v.weight",
	"self_attn.q_proj.bias":           "attn_q.bias",
	"self_attn.k_proj.bias":           "attn_k.bias",
	"self_attn.v_proj.bias":           "attn_v.bias",
	"self_attn.o_proj.weight":         "attn_output.weight",
	"self_attn.q_norm.weight":         "attn_q_norm.weight",
	"self_attn.k_norm.weight":         "attn_k_norm.weight",
	"mlp.gate_proj.weight":            "ffn_gate.weight",
	"mlp.up_proj.weight":              "ffn_up.weight",
	"mlp.down_proj.weight":            "ffn_down.weight",
	// Nemotron-H: cada camada tem uma norma e um "mixer" (Mamba2, atencao ou MLP)
	"norm.weight":            "attn_norm.weight",
	"mixer.in_proj.weight":   "ssm_in.weight",
	"mixer.conv1d.weight":    "ssm_conv1d.weight",
	"mixer.conv1d.bias":      "ssm_conv1d.bias",
	"mixer.A_log":            "ssm_a",
	"mixer.D":                "ssm_d",
	"mixer.dt_bias":          "ssm_dt.bias",
	"mixer.norm.weight":      "ssm_norm.weight",
	"mixer.out_proj.weight":  "ssm_out.weight",
	"mixer.q_proj.weight":    "attn_q.weight",
	"mixer.k_proj.weight":    "attn_k.weight",
	"mixer.v_proj.weight":    "attn_v.weight",
	"mixer.o_proj.weight":    "attn_output.weight",
	"mixer.up_proj.weight":   "ffn_up.weight",
	"mixer.down_proj.weight": "ffn_down.weight",
}

// ggufName traduz o nome do tensor; "" = ignorar.
func ggufName(name string, tied bool, arch string) (string, error) {
	name, ok := textName(name)
	if !ok {
		return "", nil
	}
	switch name {
	case "model.embed_tokens.weight", "backbone.embeddings.weight":
		return "token_embd.weight", nil
	case "model.norm.weight", "backbone.norm_f.weight":
		return "output_norm.weight", nil
	case "lm_head.weight":
		if tied {
			return "", nil
		}
		return "output.weight", nil
	}
	if strings.HasSuffix(name, "rotary_emb.inv_freq") {
		return "", nil
	}
	if m := layerRe.FindStringSubmatch(name); m != nil {
		if n, ok := gemmaNames[m[2]]; ok && (arch == "gemma2" || arch == "gemma3") {
			return "blk." + m[1] + "." + n, nil
		}
		if n, ok := layerNames[m[2]]; ok {
			return "blk." + m[1] + "." + n, nil
		}
	}
	return "", fmt.Errorf("tensor %s nao reconhecido", name)
}

// permuteRope reordena as linhas de Q/K do formato do transformers
// (metades) para o do GGUF da arquitetura llama (pares intercalados).
func permuteRope(x []float32, heads, cols int) []float32 {
	rows := len(x) / cols
	hd := rows / heads
	out := make([]float32, len(x))
	for h := 0; h < heads; h++ {
		for i := 0; i < hd/2; i++ {
			for j := 0; j < 2; j++ {
				src := h*hd + j*hd/2 + i
				dst := h*hd + 2*i + j
				copy(out[dst*cols:(dst+1)*cols], x[src*cols:(src+1)*cols])
			}
		}
	}
	return out
}

// llama3RopeFactors calcula rope_freqs.weight do Llama 3.1/3.2.
func llama3RopeFactors(c *hfConfig) []float32 {
	f := func(k string, def float64) float64 {
		if v, ok := c.RopeScale[k].(float64); ok {
			return v
		}
		return def
	}
	// mesmas contas em float32 da referencia, para sair igual bit a bit
	factor, low, high := float32(f("factor", 8)), float32(f("low_freq_factor", 1)), float32(f("high_freq_factor", 4))
	old := float32(f("original_max_position_embeddings", 8192))
	lowWave, highWave := old/low, old/high
	out := make([]float32, c.HeadDim/2)
	for i := range out {
		e := float32(2*i) / float32(c.HeadDim)
		freq := 1 / float32(math.Pow(c.RopeTheta, float64(e)))
		wave := float32(2*math.Pi) / freq
		switch {
		case wave < highWave:
			out[i] = 1
		case wave > lowWave:
			out[i] = factor
		default:
			sm := (old/wave - low) / (high - low)
			out[i] = 1 / ((1-sm)/factor + sm)
		}
	}
	return out
}

// Convert faz a conversao inteira.
func Convert(o Options) error {
	if o.Type == "" {
		o.Type = "q8_0"
	}
	var qt gguf.GGMLType
	var fileType uint32
	switch strings.ToLower(o.Type) {
	case "q8_0":
		qt, fileType = gguf.TypeQ8_0, 7
	case "q4_0":
		qt, fileType = gguf.TypeQ4_0, 2
	case "q4_k", "q4_k_m":
		qt, fileType = gguf.TypeQ4_K, 15
	case "f16":
		qt, fileType = gguf.TypeF16, 1
	case "f32":
		qt, fileType = gguf.TypeF32, 0
	default:
		return fmt.Errorf("compressao %q desconhecida (use q8_0, q4_k, q4_0, f16 ou f32)", o.Type)
	}
	cfg, err := readConfig(o.Dir)
	if err != nil {
		return err
	}
	tok, err := tokenizerKVs(o.Dir, cfg)
	if err != nil {
		return err
	}
	st, err := openSafetensors(o.Dir)
	if err != nil {
		return err
	}
	defer st.Close()
	if o.Name == "" {
		o.Name = filepath.Base(filepath.Clean(o.Dir))
	}

	a := cfg.Arch
	kv := []gguf.KV{
		{Key: "general.architecture", Val: a},
		{Key: "general.type", Val: "model"},
		{Key: "general.name", Val: o.Name},
		{Key: "general.file_type", Val: fileType},
		{Key: "general.quantization_version", Val: uint32(2)},
		{Key: a + ".block_count", Val: uint32(cfg.Layers)},
		{Key: a + ".context_length", Val: uint32(cfg.Ctx)},
		{Key: a + ".embedding_length", Val: uint32(cfg.Hidden)},
		{Key: a + ".feed_forward_length", Val: uint32(cfg.FF)},
		{Key: a + ".attention.head_count", Val: uint32(cfg.Heads)},
		{Key: a + ".attention.head_count_kv", Val: uint32(cfg.KVHeads)},
		{Key: a + ".attention.layer_norm_rms_epsilon", Val: float32(cfg.Eps)},
		{Key: a + ".rope.freq_base", Val: float32(cfg.RopeTheta)},
	}
	kv = append(kv, gguf.KV{Key: a + ".attention.key_length", Val: uint32(cfg.HeadDim)},
		gguf.KV{Key: a + ".attention.value_length", Val: uint32(cfg.HeadDim)})
	if a == "llama" {
		kv = append(kv, gguf.KV{Key: a + ".rope.dimension_count", Val: uint32(cfg.HeadDim)},
			gguf.KV{Key: a + ".vocab_size", Val: uint32(cfg.VocabSize)})
	}
	if a == "gemma2" || a == "gemma3" {
		kv = append(kv, gemmaKVs(cfg)...)
	}
	if a == "nemotron_h" {
		hk, err := nemotronKVs(cfg)
		if err != nil {
			return err
		}
		kv = append(kv[:5:5], hk...)
	}
	kv = append(kv, tok...)

	var ts []gguf.WTensor
	if rt, _ := cfg.RopeScale["rope_type"].(string); rt == "llama3" {
		f := llama3RopeFactors(cfg)
		ts = append(ts, gguf.WTensor{Name: "rope_freqs.weight", Dims: []uint64{uint64(len(f))}, Type: gguf.TypeF32,
			Fill: func(w io.Writer) error { return writeF32(w, f) }})
	} else if rt == "linear" || cfg.RopeScale["type"] == "linear" {
		f, _ := cfg.RopeScale["factor"].(float64)
		kv = append(kv, gguf.KV{Key: a + ".rope.scaling.type", Val: "linear"},
			gguf.KV{Key: a + ".rope.scaling.factor", Val: float32(f)})
	} else if len(cfg.RopeScale) > 0 && rt != "default" {
		return fmt.Errorf("rope_scaling %v ainda nao suportado", cfg.RopeScale)
	}

	names := make([]string, 0, len(st.tensors))
	for n := range st.tensors {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return tensorOrder(names[i]) < tensorOrder(names[j]) })
	for _, n := range names {
		t := st.tensors[n]
		gn, err := ggufName(n, cfg.Tied, a)
		if err != nil {
			return err
		}
		if gn == "" {
			continue
		}
		dims := make([]uint64, len(t.Shape))
		for i, d := range t.Shape {
			dims[len(dims)-1-i] = uint64(d) // o GGUF guarda a dimensao contigua primeiro
		}
		// Nemotron-H: as pecas pequenas do Mamba2 mudam de forma e ficam em F32
		var tf func([]float32) []float32
		keepF32 := false
		if a == "nemotron_h" {
			n := uint64(t.elems())
			switch {
			case strings.HasSuffix(gn, ".ssm_a"):
				dims, keepF32 = []uint64{1, n}, true
				tf = func(x []float32) []float32 { // o arquivo guarda log(-A)
					for i, v := range x {
						x[i] = -float32(math.Exp(float64(v)))
					}
					return x
				}
			case strings.HasSuffix(gn, ".ssm_d"):
				dims, keepF32 = []uint64{1, n}, true
			case strings.HasSuffix(gn, ".ssm_conv1d.weight"):
				dims, keepF32 = []uint64{dims[0], dims[len(dims)-1]}, true
			case strings.HasSuffix(gn, ".ssm_norm.weight"):
				g := uint64(cfgInt(cfg, "n_groups", 1))
				dims, keepF32 = []uint64{n / g, g}, true
			}
		}
		typ := gguf.TypeF32
		if len(dims) == 2 && !keepF32 {
			typ = qt
			if gn == "token_embd.weight" || gn == "output.weight" {
				if qt == gguf.TypeQ4_0 || qt == gguf.TypeQ4_K {
					typ = gguf.TypeQ8_0 // a tabela de palavras perde muito em 4 bits
				}
			}
			if be, _, _ := typ.BlockInfo(); dims[0]%uint64(be) != 0 && typ == gguf.TypeQ4_K {
				typ = gguf.TypeQ8_0 // linha que nao fecha 256: fica em Q8_0
			}
			if be, _, _ := typ.BlockInfo(); dims[0]%uint64(be) != 0 {
				typ = gguf.TypeF16
			}
		}
		// Gemma: o arquivo guarda as normas como (peso - 1); o GGUF guarda o peso
		if (a == "gemma2" || a == "gemma3") && strings.HasSuffix(gn, "norm.weight") {
			tf = func(x []float32) []float32 {
				for i := range x {
					x[i]++
				}
				return x
			}
		}
		permute := 0
		if a == "llama" && strings.HasSuffix(gn, "attn_q.weight") {
			permute = cfg.Heads
		} else if a == "llama" && strings.HasSuffix(gn, "attn_k.weight") {
			permute = cfg.KVHeads
		}
		t, typ, cols := t, typ, int(dims[0])
		ts = append(ts, gguf.WTensor{Name: gn, Dims: dims, Type: typ, Fill: func(w io.Writer) error {
			x, err := t.float32s()
			if err != nil {
				return err
			}
			if permute > 0 {
				x = permuteRope(x, permute, cols)
			}
			if tf != nil {
				x = tf(x)
			}
			return writeTensor(w, x, typ)
		}})
	}
	total := len(ts)
	if o.Progress != nil {
		for i := range ts {
			fill, i := ts[i].Fill, i
			ts[i].Fill = func(w io.Writer) error {
				err := fill(w)
				o.Progress(i+1, total)
				return err
			}
		}
	}
	tmp := o.Out + ".part"
	if err := gguf.Write(tmp, kv, ts); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, o.Out)
}

// gemmaKVs: janela da atencao deslizante e os limites suaves do Gemma 2.
func gemmaKVs(c *hfConfig) []gguf.KV {
	a := c.Arch
	var kv []gguf.KV
	if w := cfgInt(c, "sliding_window", 0); w > 0 {
		kv = append(kv, gguf.KV{Key: a + ".attention.sliding_window", Val: uint32(w)})
	}
	if a == "gemma2" {
		for _, k := range [][2]string{{"attn_logit_softcapping", ".attn_logit_softcapping"}, {"final_logit_softcapping", ".final_logit_softcapping"}} {
			if v, ok := c.Raw[k[0]].(float64); ok {
				kv = append(kv, gguf.KV{Key: a + k[1], Val: float32(v)})
			}
		}
	}
	return kv
}

func cfgInt(c *hfConfig, k string, def int) int {
	if v, ok := c.Raw[k].(float64); ok {
		return int(v)
	}
	return def
}

// nemotronKVs monta os metadados do Nemotron-H. O hybrid_override_pattern diz
// o tipo de cada camada: M = Mamba2, * = atencao, - = MLP.
func nemotronKVs(c *hfConfig) ([]gguf.KV, error) {
	pat, _ := c.Raw["hybrid_override_pattern"].(string)
	if len(pat) != c.Layers {
		return nil, fmt.Errorf("hybrid_override_pattern tem %d camadas, o modelo tem %d", len(pat), c.Layers)
	}
	ff := make([]uint32, c.Layers)
	kvh := make([]uint32, c.Layers)
	for i, ch := range pat {
		switch ch {
		case 'M':
		case '*':
			kvh[i] = uint32(c.KVHeads)
		case '-':
			ff[i] = uint32(c.FF)
		default:
			return nil, fmt.Errorf("camada %d do tipo %q ainda nao suportada (Nemotron-H com especialistas)", i, ch)
		}
	}
	nh, hd := cfgInt(c, "mamba_num_heads", 0), cfgInt(c, "mamba_head_dim", 0)
	if nh == 0 || hd == 0 {
		return nil, fmt.Errorf("config.json sem mamba_num_heads/mamba_head_dim")
	}
	a := "nemotron_h"
	return []gguf.KV{
		{Key: a + ".block_count", Val: uint32(c.Layers)},
		{Key: a + ".context_length", Val: uint32(c.Ctx)},
		{Key: a + ".embedding_length", Val: uint32(c.Hidden)},
		{Key: a + ".feed_forward_length", Val: ff},
		{Key: a + ".attention.head_count", Val: uint32(c.Heads)},
		{Key: a + ".attention.head_count_kv", Val: kvh},
		{Key: a + ".attention.key_length", Val: uint32(c.HeadDim)},
		{Key: a + ".attention.value_length", Val: uint32(c.HeadDim)},
		{Key: a + ".attention.layer_norm_epsilon", Val: float32(c.Eps)},
		{Key: a + ".attention.layer_norm_rms_epsilon", Val: float32(c.Eps)},
		{Key: a + ".ssm.conv_kernel", Val: uint32(cfgInt(c, "conv_kernel", 4))},
		{Key: a + ".ssm.inner_size", Val: uint32(nh * hd)},
		{Key: a + ".ssm.state_size", Val: uint32(cfgInt(c, "ssm_state_size", 128))},
		{Key: a + ".ssm.time_step_rank", Val: uint32(nh)},
		{Key: a + ".ssm.group_count", Val: uint32(cfgInt(c, "n_groups", 1))},
		{Key: a + ".vocab_size", Val: uint32(c.VocabSize)},
	}, nil
}

// tensorOrder deixa os tensores na ordem das camadas.
func tensorOrder(n string) string {
	if m := layerRe.FindStringSubmatch(n); m != nil {
		i, _ := strconv.Atoi(m[1])
		return fmt.Sprintf("1%05d%s", i, m[2])
	}
	return "0" + n
}

func writeF32(w io.Writer, x []float32) error {
	b := make([]byte, 4*len(x))
	for i, f := range x {
		u := math.Float32bits(f)
		b[4*i], b[4*i+1], b[4*i+2], b[4*i+3] = byte(u), byte(u>>8), byte(u>>16), byte(u>>24)
	}
	_, err := w.Write(b)
	return err
}

func writeTensor(w io.Writer, x []float32, typ gguf.GGMLType) error {
	be, bb, _ := typ.BlockInfo()
	out := make([]byte, len(x)/be*bb)
	switch typ {
	case gguf.TypeF32:
		return writeF32(w, x)
	case gguf.TypeF16:
		toF16(x, out)
	case gguf.TypeQ8_0:
		quantQ8_0(x, out)
	case gguf.TypeQ4_0:
		quantQ4_0(x, out)
	case gguf.TypeQ4_K:
		quantQ4_K(x, out)
	}
	_, err := w.Write(out)
	return err
}
