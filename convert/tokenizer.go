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
	raw, err := os.ReadFile(filepath.Join(dir, "tokenizer.json"))
	if err != nil {
		return nil, fmt.Errorf("falta o tokenizer.json: %w", err)
	}
	var tj struct {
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
		PreTokenizer  json.RawMessage `json:"pre_tokenizer"`
		PostProcessor json.RawMessage `json:"post_processor"`
	}
	if err := json.Unmarshal(raw, &tj); err != nil {
		return nil, fmt.Errorf("tokenizer.json: %w", err)
	}
	if tj.Model.Type != "BPE" || !strings.Contains(string(tj.PreTokenizer), "ByteLevel") {
		return nil, fmt.Errorf("tokenizador %q ainda nao suportado (so BPE por bytes, como Qwen e Llama 3)", tj.Model.Type)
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
	addBOS := false
	if tc.AddBOS != nil {
		addBOS = *tc.AddBOS
	} else if cfg.BOS >= 0 && cfg.BOS < len(tokens) && strings.Contains(string(tj.PostProcessor), `"`+tokens[cfg.BOS]+`"`) {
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
	}
	return "", fmt.Errorf("pre-tokenizador do modelo %q ainda nao suportado", cfg.ModelType)
}
