// Package tokenizer implementa o tokenizador do Gemma 4: BPE estilo
// SentencePiece (espacos viram "▁", merges sobre o texto todo, so separando
// quebras de linha) com fallback de bytes <0xXX>. Igual ao llama.cpp.
package tokenizer

import (
	"container/heap"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

const space = "▁" // ▁

const (
	typeNormal      = 1
	typeUnknown     = 2
	typeControl     = 3
	typeUserDefined = 4
	typeByte        = 6
)

type Tokenizer struct {
	Tokens   []string
	Types    []int64
	ids      map[string]int32
	ranks    map[[2]string]int
	special  []string // ordenados do maior para o menor
	BOS, EOS int32
	AddBOS   bool
	byteTok  [256]int32

	// BPE por bytes (Llama 3, Qwen3, Phi-4)
	byteLevel    bool
	pre          int
	ignoreMerges bool
	byteEnc      [256]rune
	byteDec      map[rune]byte
}

func New(g *gguf.File) (*Tokenizer, error) {
	model := g.String("tokenizer.ggml.model")
	if model != "gemma4" && model != "gpt2" {
		return nil, fmt.Errorf("tokenizador %q ainda nao suportado", model)
	}
	t := &Tokenizer{
		Tokens: g.Strings("tokenizer.ggml.tokens"),
		Types:  g.Ints("tokenizer.ggml.token_type"),
		ids:    map[string]int32{},
		ranks:  map[[2]string]int{},
		BOS:    int32(g.Int("tokenizer.ggml.bos_token_id", 2)),
		EOS:    int32(g.Int("tokenizer.ggml.eos_token_id", 1)),
		AddBOS: true, // o llama.cpp forca BOS no Gemma 4
	}
	for i, s := range t.Tokens {
		t.ids[s] = int32(i)
	}
	if model == "gpt2" {
		t.byteLevel = true
		t.byteEnc = bytesToUnicode()
		t.byteDec = map[rune]byte{}
		for b, r := range t.byteEnc {
			t.byteDec[r] = byte(b)
		}
		switch p := g.String("tokenizer.ggml.pre"); p {
		case "llama-bpe", "llama3":
			t.pre, t.ignoreMerges, t.AddBOS = preLlama3, true, true
		case "qwen2", "deepseek-r1-qwen":
			t.pre, t.AddBOS = preQwen2, false
		case "gpt-4o":
			t.pre, t.AddBOS = preGPT4o, false
		case "tekken", "pixtral":
			t.pre, t.AddBOS = preTekken, true
		default:
			return nil, fmt.Errorf("pre-tokenizador %q ainda nao suportado", p)
		}
		if v, ok := g.Meta["tokenizer.ggml.add_bos_token"].(bool); ok {
			t.AddBOS = v
		}
	}
	for i, m := range g.Strings("tokenizer.ggml.merges") {
		// o separador e o primeiro espaco ASCII (os tokens usam ▁, nao espaco)
		k := strings.IndexByte(m, ' ')
		if k <= 0 {
			continue
		}
		t.ranks[[2]string{m[:k], m[k+1:]}] = i
	}
	for i, ty := range t.Types {
		if ty == typeControl || ty == typeUserDefined || ty == typeUnknown {
			if t.Tokens[i] != "" {
				t.special = append(t.special, t.Tokens[i])
			}
		}
	}
	sort.Slice(t.special, func(a, b int) bool { return len(t.special[a]) > len(t.special[b]) })
	for b := 0; b < 256; b++ {
		t.byteTok[b] = -1
		if id, ok := t.ids[fmt.Sprintf("<0x%02X>", b)]; ok {
			t.byteTok[b] = id
		}
	}
	return t, nil
}

func (t *Tokenizer) ID(s string) (int32, bool) {
	id, ok := t.ids[s]
	return id, ok
}

// Encode tokeniza o texto. Com parseSpecial, tokens especiais escritos no
// texto (ex.: "<|turn>") viram o token correspondente.
func (t *Tokenizer) Encode(text string, addBOS, parseSpecial bool) []int32 {
	var out []int32
	if addBOS && t.AddBOS {
		out = append(out, t.BOS)
	}
	for len(text) > 0 {
		if parseSpecial {
			// procura o proximo token especial
			best, bestLen := -1, 0
			for _, s := range t.special {
				if i := strings.Index(text, s); i >= 0 && (best < 0 || i < best || (i == best && len(s) > bestLen)) {
					best, bestLen = i, len(s)
				}
			}
			if best >= 0 {
				out = t.encodePlain(text[:best], out)
				out = append(out, t.ids[text[best:best+bestLen]])
				text = text[best+bestLen:]
				continue
			}
		}
		out = t.encodePlain(text, out)
		break
	}
	return out
}

func (t *Tokenizer) encodePlain(text string, out []int32) []int32 {
	if text == "" {
		return out
	}
	if t.byteLevel {
		return t.encodeByteLevel(text, out)
	}
	text = strings.ReplaceAll(text, " ", space)
	// separa em blocos "[^\n]+|[\n]+"
	for len(text) > 0 {
		nl := text[0] == '\n'
		i := 0
		for i < len(text) && (text[i] == '\n') == nl {
			i++
		}
		word := text[:i]
		text = text[i:]
		if nl {
			if id, ok := t.ids[word]; ok {
				out = append(out, id)
				continue
			}
		}
		out = t.bpe(word, out)
	}
	return out
}

type sym struct {
	s          string
	prev, next int
	dead       bool
}

type bigram struct {
	left, right int
	rank        int
	text        string
}
type bq []bigram

func (q bq) Len() int { return len(q) }
func (q bq) Less(i, j int) bool {
	if q[i].rank != q[j].rank {
		return q[i].rank < q[j].rank
	}
	return q[i].left < q[j].left
}
func (q bq) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *bq) Push(x any)   { *q = append(*q, x.(bigram)) }
func (q *bq) Pop() any     { o := *q; x := o[len(o)-1]; *q = o[:len(o)-1]; return x }

func (t *Tokenizer) bpe(word string, out []int32) []int32 {
	var syms []sym
	for i, w := 0, 0; i < len(word); i += w {
		_, w = utf8.DecodeRuneInString(word[i:])
		syms = append(syms, sym{s: word[i : i+w], prev: len(syms) - 1, next: len(syms) + 1})
	}
	syms[len(syms)-1].next = -1
	q := &bq{}
	add := func(l, r int) {
		if l < 0 || r < 0 {
			return
		}
		if rk, ok := t.ranks[[2]string{syms[l].s, syms[r].s}]; ok {
			heap.Push(q, bigram{left: l, right: r, rank: rk, text: syms[l].s + syms[r].s})
		}
	}
	for i := 1; i < len(syms); i++ {
		add(i-1, i)
	}
	for q.Len() > 0 {
		b := heap.Pop(q).(bigram)
		l, r := &syms[b.left], &syms[b.right]
		if l.dead || r.dead || l.next != b.right || l.s+r.s != b.text {
			continue
		}
		l.s += r.s
		r.dead = true
		l.next = r.next
		if r.next >= 0 {
			syms[r.next].prev = b.left
		}
		add(l.prev, b.left)
		add(b.left, l.next)
	}
	for i := 0; i >= 0 && i < len(syms); i = syms[i].next {
		s := syms[i]
		if id, ok := t.ids[s.s]; ok {
			out = append(out, id)
			continue
		}
		if t.byteLevel { // cada caractere e um byte da tabela
			for _, c := range s.s {
				if id, ok := t.ids[string(c)]; ok {
					out = append(out, id)
				}
			}
			continue
		}
		for j := 0; j < len(s.s); j++ {
			if bt := t.byteTok[s.s[j]]; bt >= 0 {
				out = append(out, bt)
			}
		}
	}
	return out
}

// Piece devolve o texto de um token, ja convertido para texto normal.
// Bytes soltos (<0xXX>) voltam como o byte cru: junte varios antes de exibir.
func (t *Tokenizer) Piece(id int32) string {
	if id < 0 || int(id) >= len(t.Tokens) {
		return ""
	}
	s := t.Tokens[id]
	if t.byteLevel {
		if t.Types[id] == typeNormal {
			return t.pieceByteLevel(s)
		}
		return s
	}
	if t.Types[id] == typeByte && len(s) == 6 {
		var b byte
		fmt.Sscanf(s, "<0x%02X>", &b)
		return string([]byte{b})
	}
	return strings.ReplaceAll(s, space, " ")
}

func (t *Tokenizer) IsControl(id int32) bool {
	return id >= 0 && int(id) < len(t.Types) && t.Types[id] == typeControl
}

func (t *Tokenizer) Decode(ids []int32) string {
	var sb strings.Builder
	for _, id := range ids {
		sb.WriteString(t.Piece(id))
	}
	return sb.String()
}
