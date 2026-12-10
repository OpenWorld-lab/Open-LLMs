package convert

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// tipos de token do GGUF
const (
	tokNormal      = 1
	tokControl     = 3
	tokUserDefined = 4
	tokUnused      = 5
)

var looksSpecial = regexp.MustCompile(`^(<\|.*\|>|<｜.*｜>|<\[.*\]>|\[[A-Z_]+\])$`)

// tokenizerKVs le tokenizer.json e tokenizer_config.json e devolve os
// metadados tokenizer.ggml.* de um tokenizador BPE por bytes.
func tokenizerKVs(dir string, cfg *hfConfig) ([]gguf.KV, error) {
	raw, jerr := os.ReadFile(filepath.Join(dir, "tokenizer.json"))
	var tj tokJSON
	if jerr == nil {
		if err := json.Unmarshal(raw, &tj); err != nil {
			return nil, fmt.Errorf("tokenizer.json: %w", err)
		}
	}
	byteLevel := jerr == nil && tj.Model.Type == "BPE" && strings.Contains(string(tj.PreTokenizer), "ByteLevel")
	if !byteLevel {
		// Mistral (ate a v0.3), Gemma e Llama 2: SentencePiece, no tokenizer.model
		spm := filepath.Join(dir, "tokenizer.model")
		if _, err := os.Stat(spm); err == nil {
			pieces, err := readSPM(spm)
			if err != nil {
				return nil, err
			}
			return spmKVs(dir, pieces, spmAddPrefix(spm), cfg, tj)
		}
		if jerr != nil {
			return nil, fmt.Errorf("falta o tokenizer.json: %w", jerr)
		}
		if _, ok := tj.Model.Vocab["<0x00>"]; tj.Model.Type == "BPE" && ok {
			// SentencePiece guardado so no tokenizer.json (sem o tokenizer.model)
			pieces, prefix := spmFromJSON(tj)
			return spmKVs(dir, pieces, prefix, cfg, tj)
		}
		return nil, fmt.Errorf("tokenizador %q ainda nao suportado (so BPE por bytes e SentencePiece com tokenizer.model)", tj.Model.Type)
	}
	pre, err := preType(cfg)
	if err != nil {
		return nil, err
	}
	if _, ok := tj.Model.Vocab["<｜begin▁of▁sentence｜>"]; pre == "qwen2" && ok {
		pre = "deepseek-r1-qwen" // DeepSeek-R1 Distill feito sobre o Qwen2
	}
	for _, a := range tj.AddedTokens {
		if pre == "qwen2" && a.Content == "<｜begin▁of▁sentence｜>" {
			pre = "deepseek-r1-qwen"
		}
	}
	return gpt2KVs(dir, cfg, tj, pre)
}

// tokJSON e o que interessa do tokenizer.json.
type tokJSON struct {
	Model struct {
		Type   string            `json:"type"`
		Vocab  map[string]int    `json:"vocab"`
		Merges []json.RawMessage `json:"merges"`
	} `json:"model"`
	AddedTokens []struct {
		ID      int    `json:"id"`
		Content string `json:"content"`
		Special bool   `json:"special"`
	} `json:"added_tokens"`
	Normalizer    json.RawMessage `json:"normalizer"`
	PreTokenizer  json.RawMessage `json:"pre_tokenizer"`
	PostProcessor json.RawMessage `json:"post_processor"`
}

// gpt2KVs monta o tokenizador BPE por bytes (Qwen, Llama 3, Mistral novo).
func gpt2KVs(dir string, cfg *hfConfig, tj tokJSON, pre string) ([]gguf.KV, error) {
	n := cfg.VocabSize
	for _, id := range tj.Model.Vocab {
		n = max(n, id+1)
	}
	for _, a := range tj.AddedTokens {
		n = max(n, a.ID+1)
	}
	tokens := make([]string, n)
	types := make([]int32, n)
	for t, id := range tj.Model.Vocab {
		tokens[id], types[id] = t, tokNormal
	}
	for _, a := range tj.AddedTokens {
		tokens[a.ID] = a.Content
		if a.Special || looksSpecial.MatchString(a.Content) {
			types[a.ID] = tokControl
		} else {
			types[a.ID] = tokUserDefined
		}
	}
	for i := range tokens {
		if types[i] == 0 {
			tokens[i], types[i] = fmt.Sprintf("[PAD%d]", i), tokUnused
		}
	}

	merges := make([]string, 0, len(tj.Model.Merges))
	for _, m := range tj.Model.Merges {
		var s string
		if json.Unmarshal(m, &s) == nil {
			merges = append(merges, s)
			continue
		}
		var pair []string
		if json.Unmarshal(m, &pair) != nil || len(pair) != 2 {
			return nil, fmt.Errorf("tokenizer.json: merge invalido")
		}
		merges = append(merges, pair[0]+" "+pair[1])
	}

	kv := []gguf.KV{
		{Key: "tokenizer.ggml.model", Val: "gpt2"},
		{Key: "tokenizer.ggml.pre", Val: pre},
		{Key: "tokenizer.ggml.tokens", Val: tokens},
		{Key: "tokenizer.ggml.token_type", Val: types},
		{Key: "tokenizer.ggml.merges", Val: merges},
	}
	return finishKVs(dir, cfg, tokens, kv, tj.PostProcessor, false)
}

// spmKVs monta o tokenizador SentencePiece ("llama" no GGUF) a partir do
// tokenizer.model, com as palavras extras do tokenizer.json.
func spmKVs(dir string, pieces []spmPiece, addPrefix bool, cfg *hfConfig, tj tokJSON) ([]gguf.KV, error) {
	n := max(cfg.VocabSize, len(pieces))
	// palavras extras alem do vocab_size (como a de imagem do Gemma 3) ficam de fora,
	// como no conversor do llama.cpp: a tabela de palavras do modelo nao tem elas
	tokens := make([]string, n)
	scores := make([]float32, n)
	types := make([]int32, n)
	for i, p := range pieces {
		tokens[i], scores[i], types[i] = p.Text, p.Score, p.Type
	}
	for _, a := range tj.AddedTokens {
		if a.ID >= n {
			continue
		}
		if a.ID < len(pieces) && tokens[a.ID] != a.Content {
			continue // o tokenizer.model manda
		}
		tokens[a.ID] = a.Content
		if a.Special {
			types[a.ID] = tokControl
		} else {
			types[a.ID] = tokUserDefined
		}
	}
	for i := range tokens {
		if types[i] == 0 {
			tokens[i], scores[i], types[i] = fmt.Sprintf("[PAD%d]", i), -1000, tokUnused
		}
	}
	kv := []gguf.KV{
		{Key: "tokenizer.ggml.model", Val: "llama"},
		{Key: "tokenizer.ggml.pre", Val: "default"},
		{Key: "tokenizer.ggml.tokens", Val: tokens},
		{Key: "tokenizer.ggml.scores", Val: scores},
		{Key: "tokenizer.ggml.token_type", Val: types},
		{Key: "tokenizer.ggml.add_space_prefix", Val: addPrefix},
	}
	for i, t := range types {
		if t == 2 {
			kv = append(kv, gguf.KV{Key: "tokenizer.ggml.unknown_token_id", Val: uint32(i)})
			break
		}
	}
	return finishKVs(dir, cfg, tokens, kv, tj.PostProcessor, true)
}

// spmFromJSON monta as palavras do SentencePiece a partir do tokenizer.json.
// A pontuacao sai da ordem das junções (merges): quem junta primeiro vale
// mais, que e como o tokenizador do SentencePiece escolhe. Palavra que
// nenhuma junção forma fica com pontuação bem baixa.
func spmFromJSON(tj tokJSON) ([]spmPiece, bool) {
	n := 0
	for _, id := range tj.Model.Vocab {
		n = max(n, id+1)
	}
	rank := map[string]int{}
	for i, m := range tj.Model.Merges {
		var a, b string
		var s string
		if json.Unmarshal(m, &s) == nil {
			a, b, _ = strings.Cut(s, " ")
		} else {
			var pair []string
			if json.Unmarshal(m, &pair) != nil || len(pair) != 2 {
				continue
			}
			a, b = pair[0], pair[1]
		}
		if _, ok := rank[a+b]; !ok {
			rank[a+b] = i
		}
	}
	pieces := make([]spmPiece, n)
	for t, id := range tj.Model.Vocab {
		typ := int32(tokNormal)
		switch {
		case t == "<unk>":
			typ = 2
		case t == "<s>" || t == "</s>":
			typ = tokControl
		case len(t) == 6 && strings.HasPrefix(t, "<0x") && strings.HasSuffix(t, ">"):
			typ = 6 // byte
		}
		score := float32(-1e9)
		if r, ok := rank[t]; ok {
			score = -float32(r)
		} else if len([]rune(t)) == 1 || typ != tokNormal {
			score = 0 // letras soltas e especiais: nunca saem de uma junção
		}
		pieces[id] = spmPiece{Text: t, Score: score, Type: typ}
	}
	for i := range pieces {
		if pieces[i].Type == 0 {
			pieces[i] = spmPiece{Text: fmt.Sprintf("[PAD%d]", i), Score: -1000, Type: tokUnused}
		}
	}
	// o espaco no comeco: Prepend no normalizer ou Metaspace que poe o espaco
	s := strings.Join(strings.Fields(string(tj.Normalizer)+string(tj.PreTokenizer)), "")
	prefix := strings.Contains(s, `"Prepend"`) || strings.Contains(s, `"prepend_scheme":"first"`) ||
		strings.Contains(s, `"prepend_scheme":"always"`) || strings.Contains(s, `"add_prefix_space":true`)
	return pieces, prefix
}

// spmAddPrefix le o add_dummy_prefix do tokenizer.model (o Gemma nao poe o
// espaco no comeco; Mistral e Llama 2 poem).
func spmAddPrefix(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	add := true
	pbFields(b, func(field, wire int, v uint64, data []byte) error {
		if field == 3 && wire == 2 { // normalizer_spec
			pbFields(data, func(f, w int, v uint64, d []byte) error {
				if f == 3 && w == 0 {
					add = v != 0
				}
				return nil
			})
		}
		return nil
	})
	return add
}

// finishKVs poe os tokens especiais e o modelo de conversa.
func finishKVs(dir string, cfg *hfConfig, tokens []string, kv []gguf.KV, post json.RawMessage, bosDefault bool) ([]gguf.KV, error) {
	var tc struct {
		AddBOS       *bool           `json:"add_bos_token"`
		AddEOS       *bool           `json:"add_eos_token"`
		ChatTemplate json.RawMessage `json:"chat_template"`
		BOS          json.RawMessage `json:"bos_token"`
		EOS          json.RawMessage `json:"eos_token"`
		Pad          json.RawMessage `json:"pad_token"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "tokenizer_config.json")); err == nil {
		json.Unmarshal(b, &tc)
	}
	// os tokens especiais do tokenizer_config.json valem mais que os do config.json
	// (no DeepSeek-R1 Distill o config.json aponta o BOS errado)
	ids := map[string]int{}
	for i, t := range tokens {
		ids[t] = i
	}
	special := func(raw json.RawMessage, cur int) int {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			var o struct {
				Content string `json:"content"`
			}
			if json.Unmarshal(raw, &o) != nil {
				return cur
			}
			s = o.Content
		}
		if id, ok := ids[s]; ok && s != "" {
			return id
		}
		return cur
	}
	cfg.BOS = special(tc.BOS, cfg.BOS)
	cfg.EOS = special(tc.EOS, cfg.EOS)
	cfg.Pad = special(tc.Pad, cfg.Pad)
	if cfg.BOS >= 0 {
		kv = append(kv, gguf.KV{Key: "tokenizer.ggml.bos_token_id", Val: uint32(cfg.BOS)})
	}
	if cfg.EOS >= 0 {
		kv = append(kv, gguf.KV{Key: "tokenizer.ggml.eos_token_id", Val: uint32(cfg.EOS)})
	}
	if cfg.Pad >= 0 {
		kv = append(kv, gguf.KV{Key: "tokenizer.ggml.padding_token_id", Val: uint32(cfg.Pad)})
	}
	addBOS := bosDefault
	if tc.AddBOS != nil {
		addBOS = *tc.AddBOS
	} else if cfg.BOS >= 0 && cfg.BOS < len(tokens) && strings.Contains(string(post), `"`+tokens[cfg.BOS]+`"`) {
		addBOS = true // o post_processor do Llama 3 poe o BOS
	}
	kv = append(kv, gguf.KV{Key: "tokenizer.ggml.add_bos_token", Val: addBOS})
	if tc.AddEOS != nil {
		kv = append(kv, gguf.KV{Key: "tokenizer.ggml.add_eos_token", Val: *tc.AddEOS})
	}
	tmpl := ""
	if json.Unmarshal(tc.ChatTemplate, &tmpl) != nil || tmpl == "" {
		if b, err := os.ReadFile(filepath.Join(dir, "chat_template.jinja")); err == nil {
			tmpl = string(b)
		}
	}
	if tmpl != "" {
		kv = append(kv, gguf.KV{Key: "tokenizer.chat_template", Val: tmpl})
	}
	return kv, nil
}

// preType escolhe o pre-tokenizador pelo tipo do modelo.
func preType(cfg *hfConfig) (string, error) {
	switch cfg.ModelType {
	case "qwen2", "qwen3", "qwen2_moe", "qwen3_moe":
		return "qwen2", nil
	case "nemotron_h":
		return "pixtral", nil // o mesmo corte de texto dos modelos da Mistral
	case "llama":
		if cfg.VocabSize == 128256 {
			return "llama-bpe", nil // Llama 3.x
		}
		if cfg.VocabSize == 49152 {
			return "smollm", nil // SmolLM e SmolLM2
		}
	case "mistral", "ministral":
		return "tekken", nil // Mistral novo (Nemo, Small 3, Ministral): tokenizador tekken
	}
	return "", fmt.Errorf("pre-tokenizador do modelo %q ainda nao suportado", cfg.ModelType)
}
