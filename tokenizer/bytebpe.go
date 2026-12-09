package tokenizer

import (
	"unicode"
	"unicode/utf8"
)

// BPE por bytes (o "gpt2" do GGUF), usado por Llama 3, Qwen3 e Phi-4.
// Cada byte vira um caractere visivel (tabela do GPT-2) e o texto e
// pre-cortado em pedacos (palavras, numeros, pontuacao, espacos) antes do BPE.

func bytesToUnicode() (enc [256]rune) {
	n := 0
	for b := 0; b < 256; b++ {
		if (b >= '!' && b <= '~') || (b >= 0xA1 && b <= 0xAC) || (b >= 0xAE && b <= 0xFF) {
			enc[b] = rune(b)
		} else {
			enc[b] = rune(256 + n)
			n++
		}
	}
	return
}

const (
	preLlama3 = iota // numeros de ate 3 digitos
	preQwen2         // um digito por vez
	preGPT4o
	preTekken // como o gpt-4o, mas sem 's 't... e um digito por vez (Mistral, Nemotron)
)

func isNL(r rune) bool { return r == '\r' || r == '\n' }
func isL(r rune) bool  { return unicode.IsLetter(r) }
func isN(r rune) bool  { return unicode.IsNumber(r) }
func isS(r rune) bool  { return unicode.IsSpace(r) }
func isP(r rune) bool  { return !isS(r) && !isL(r) && !isN(r) } // [^\s\p{L}\p{N}]
func isUp(r rune) bool {
	return unicode.In(r, unicode.Lu, unicode.Lt, unicode.Lm, unicode.Lo, unicode.M)
}
func isLow(r rune) bool {
	return unicode.In(r, unicode.Ll, unicode.Lm, unicode.Lo, unicode.M)
}

// contraction reconhece 's 't 're 've 'm 'll 'd (sem diferenciar maiusculas).
func contraction(r []rune, i int) int {
	if i >= len(r) || r[i] != '\'' || i+1 >= len(r) {
		return 0
	}
	a := unicode.ToLower(r[i+1])
	switch a {
	case 's', 't', 'm', 'd':
		return 2
	}
	if i+2 < len(r) {
		b := unicode.ToLower(r[i+2])
		if (a == 'r' && b == 'e') || (a == 'v' && b == 'e') || (a == 'l' && b == 'l') {
			return 3
		}
	}
	return 0
}

// pretokenize corta o texto como as expressoes regulares do llama.cpp.
func pretokenize(text string, mode int) []string {
	r := []rune(text)
	n := len(r)
	var out []string
	maxDigits := 3
	if mode == preQwen2 || mode == preTekken {
		maxDigits = 1
	}
	contr := contraction
	if mode == preTekken {
		contr = func([]rune, int) int { return 0 }
	}
	prefixOK := func(c rune) bool { return !isNL(c) && !isL(c) && !isN(c) }
	for i := 0; i < n; {
		end := func() int {
			c := r[i]
			if mode != preGPT4o && mode != preTekken {
				if k := contraction(r, i); k > 0 {
					return i + k
				}
				// [^\r\n\p{L}\p{N}]?\p{L}+
				j := i
				if prefixOK(c) && j+1 < n && isL(r[j+1]) {
					j++
				}
				if isL(r[j]) {
					for j < n && isL(r[j]) {
						j++
					}
					return j
				}
			} else {
				// [^\r\n\p{L}\p{N}]?[U]*[W]+('s..)?  e  [^\r\n\p{L}\p{N}]?[U]+[W]*('s..)?
				try := func(p int, second bool) int {
					if p > n {
						return -1
					}
					a := p
					for a < n && isUp(r[a]) {
						a++
					}
					var e int
					if !second {
						e = -1
						for q := a; q >= p; q-- {
							if q < n && isLow(r[q]) {
								e = q
								for e < n && isLow(r[e]) {
									e++
								}
								break
							}
						}
						if e < 0 {
							return -1
						}
					} else {
						if a == p {
							return -1
						}
						e = a
						for e < n && isLow(r[e]) {
							e++
						}
					}
					return e + contr(r, e)
				}
				for _, second := range []bool{false, true} {
					if prefixOK(c) {
						if e := try(i+1, second); e > 0 {
							return e
						}
					}
					if e := try(i, second); e > 0 {
						return e
					}
				}
			}
			// \p{N}{1,k}
			if isN(c) {
				j := i
				for j < n && j-i < maxDigits && isN(r[j]) {
					j++
				}
				return j
			}
			// ' ?[^\s\p{L}\p{N}]+[\r\n]*'  (gpt-4o tambem aceita '/')
			j := i
			if c == ' ' && j+1 < n && isP(r[j+1]) {
				j++
			}
			if isP(r[j]) {
				for j < n && isP(r[j]) {
					j++
				}
				for j < n && (isNL(r[j]) || (mode >= preGPT4o && r[j] == '/')) {
					j++
				}
				return j
			}
			// espacos
			e := i
			lastNL := -1
			for e < n && isS(r[e]) {
				if isNL(r[e]) {
					lastNL = e
				}
				e++
			}
			if lastNL >= 0 { // \s*[\r\n]+
				return lastNL + 1
			}
			if e == n || e-i == 1 { // \s+(?!\S) no fim, ou \s+
				return e
			}
			return e - 1
		}()
		out = append(out, string(r[i:end]))
		i = end
	}
	return out
}

func (t *Tokenizer) encodeByteLevel(text string, out []int32) []int32 {
	for _, w := range pretokenize(text, t.pre) {
		buf := make([]rune, 0, len(w))
		for i := 0; i < len(w); i++ {
			buf = append(buf, t.byteEnc[w[i]])
		}
		word := string(buf)
		if t.ignoreMerges {
			if id, ok := t.ids[word]; ok {
				out = append(out, id)
				continue
			}
		}
		out = t.bpe(word, out)
	}
	return out
}

// pieceByteLevel desfaz a tabela de bytes.
func (t *Tokenizer) pieceByteLevel(s string) string {
	b := make([]byte, 0, len(s))
	for len(s) > 0 {
		c, w := utf8.DecodeRuneInString(s)
		s = s[w:]
		if v, ok := t.byteDec[c]; ok {
			b = append(b, v)
		} else {
			b = utf8.AppendRune(b, c)
		}
	}
	return string(b)
}
