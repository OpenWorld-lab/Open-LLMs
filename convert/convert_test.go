package convert

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

func TestF16IdaEVolta(t *testing.T) {
	for h := 0; h < 1<<16; h++ {
		if (h>>10)&0x1f == 0x1f && h&0x3ff != 0 {
			continue // NaN
		}
		if got := f32to16(f16to32(uint16(h))); got != uint16(h) {
			t.Fatalf("%04x virou %04x", h, got)
		}
	}
	// no meio do caminho entre 1 e 1+2^-10, arredonda para o par (1)
	if got := f32to16(1 + 1.0/2048); got != 0x3c00 {
		t.Errorf("empate arredondou para %04x", got)
	}
	if got := f32to16(1 + 3.0/2048); got != 0x3c02 {
		t.Errorf("empate impar arredondou para %04x", got)
	}
}

func TestQuantQ8eQ4(t *testing.T) {
	x := make([]float32, 64)
	for i := range x {
		x[i] = float32(math.Sin(float64(i))) * 3
	}
	q8 := make([]byte, 2*34)
	quantQ8_0(x, q8)
	q4 := make([]byte, 2*18)
	quantQ4_0(x, q4)
	for b := 0; b < 2; b++ {
		d8 := f16to32(binary.LittleEndian.Uint16(q8[b*34:]))
		d4 := f16to32(binary.LittleEndian.Uint16(q4[b*18:]))
		for j := 0; j < 32; j++ {
			v := x[b*32+j]
			if e := math.Abs(float64(d8*float32(int8(q8[b*34+2+j])) - v)); e > float64(d8) {
				t.Fatalf("q8 erro %v", e)
			}
			nib := q4[b*18+2+j%16]
			if j >= 16 {
				nib >>= 4
			}
			if e := math.Abs(float64(d4*float32(int(nib&15)-8) - v)); e > math.Abs(float64(d4)) {
				t.Fatalf("q4 erro %v", e)
			}
		}
	}
}

func TestPermuteRope(t *testing.T) {
	// 1 cabeca, 4 linhas de 1 coluna: [a0 a1 b0 b1] -> [a0 b0 a1 b1]
	got := permuteRope([]float32{0, 1, 2, 3}, 1, 1)
	want := []float32{0, 2, 1, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("permute = %v", got)
		}
	}
}

// escreve um safetensors minusculo em F32
func writeST(t *testing.T, path string, ts map[string][]int) {
	hdr := map[string]any{}
	var off int64
	order := []string{}
	for n, shape := range ts {
		size := int64(4)
		for _, d := range shape {
			size *= int64(d)
		}
		hdr[n] = map[string]any{"dtype": "F32", "shape": shape, "data_offsets": []int64{off, off + size}}
		off += size
		order = append(order, n)
	}
	h, _ := json.Marshal(hdr)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	binary.Write(f, binary.LittleEndian, uint64(len(h)))
	f.Write(h)
	f.Write(make([]byte, off))
}

func TestConvertModeloPequeno(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"architectures":["Qwen3ForCausalLM"],"model_type":"qwen3","hidden_size":64,"num_hidden_layers":1,
	"num_attention_heads":2,"num_key_value_heads":1,"head_dim":32,"intermediate_size":96,"vocab_size":8,
	"max_position_embeddings":512,"rms_norm_eps":1e-6,"rope_theta":1000000,"tie_word_embeddings":true,
	"bos_token_id":5,"eos_token_id":6}`
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o644)
	tok := `{"model":{"type":"BPE","vocab":{"a":0,"b":1,"c":2,"ab":3,"Ġ":4},"merges":["a b"]},
	"added_tokens":[{"id":5,"content":"<|endoftext|>","special":true},{"id":6,"content":"<|im_end|>","special":true}],
	"pre_tokenizer":{"type":"ByteLevel"}}`
	os.WriteFile(filepath.Join(dir, "tokenizer.json"), []byte(tok), 0o644)
	os.WriteFile(filepath.Join(dir, "tokenizer_config.json"), []byte(`{"eos_token":"<|im_end|>","chat_template":"x"}`), 0o644)
	writeST(t, filepath.Join(dir, "model.safetensors"), map[string][]int{
		"model.embed_tokens.weight":                      {8, 64},
		"model.norm.weight":                              {64},
		"model.layers.0.input_layernorm.weight":          {64},
		"model.layers.0.post_attention_layernorm.weight": {64},
		"model.layers.0.self_attn.q_proj.weight":         {64, 64},
		"model.layers.0.self_attn.k_proj.weight":         {32, 64},
		"model.layers.0.self_attn.v_proj.weight":         {32, 64},
		"model.layers.0.self_attn.o_proj.weight":         {64, 64},
		"model.layers.0.self_attn.q_norm.weight":         {32},
		"model.layers.0.self_attn.k_norm.weight":         {32},
		"model.layers.0.mlp.gate_proj.weight":            {96, 64},
		"model.layers.0.mlp.up_proj.weight":              {96, 64},
		"model.layers.0.mlp.down_proj.weight":            {64, 96},
	})
	out := filepath.Join(dir, "out.gguf")
	if err := Convert(Options{Dir: dir, Out: out, Type: "q4_0"}); err != nil {
		t.Fatal(err)
	}
	g, err := gguf.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if g.String("general.architecture") != "qwen3" || g.Int("qwen3.attention.key_length", 0) != 32 {
		t.Errorf("metadados: %v", g.Meta)
	}
	if g.Int("tokenizer.ggml.eos_token_id", 0) != 6 || len(g.Strings("tokenizer.ggml.tokens")) != 8 {
		t.Errorf("tokenizador errado")
	}
	if tt := g.Ints("tokenizer.ggml.token_type"); tt[5] != tokControl || tt[7] != tokUnused {
		t.Errorf("tipos de token %v", tt)
	}
	for name, want := range map[string]gguf.GGMLType{
		"token_embd.weight": gguf.TypeQ8_0, "blk.0.attn_q.weight": gguf.TypeQ4_0,
		"blk.0.ffn_down.weight":    gguf.TypeQ4_0,
		"blk.0.attn_q_norm.weight": gguf.TypeF32,
	} {
		tn := g.Tensors[name]
		if tn == nil {
			t.Errorf("falta %s", name)
			continue
		}
		if tn.Type != want {
			t.Errorf("%s: %s, queria %s", name, tn.Type, want)
		}
	}
	if d := g.Tensors["blk.0.ffn_gate.weight"].Dims; d[0] != 64 || d[1] != 96 {
		t.Errorf("dims invertidas: %v", d)
	}
}
