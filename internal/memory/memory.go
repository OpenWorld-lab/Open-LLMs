// Package memory guarda o que a pessoa pediu para as IAs lembrarem entre
// conversas. Fica so no PC dela, em ~/.open-llms/memoria.txt (um fato por
// linha), e entra no comeco de toda conversa.
package memory

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Path e o arquivo da memoria.
func Path(home string) string { return filepath.Join(home, "memoria.txt") }

// Load devolve os fatos guardados (vazio se ainda nao tem nenhum).
func Load(home string) []string {
	b, err := os.ReadFile(Path(home))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Save grava os fatos (de forma atomica: nunca fica um arquivo pela metade).
func Save(home string, facts []string) error {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	var sb strings.Builder
	for _, f := range facts {
		if f = clean(f); f != "" {
			sb.WriteString(f + "\n")
		}
	}
	tmp := Path(home) + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, Path(home))
}

// Add guarda um fato novo. Devolve false se ele ja estava guardado.
func Add(home, fact string) (bool, error) {
	fact = clean(fact)
	if fact == "" {
		return false, nil
	}
	facts := Load(home)
	for _, f := range facts {
		if strings.EqualFold(f, fact) {
			return false, nil
		}
	}
	return true, Save(home, append(facts, fact))
}

// Delete apaga o fato de numero i.
func Delete(home string, i int) error {
	facts := Load(home)
	if i < 0 || i >= len(facts) {
		return nil
	}
	return Save(home, append(facts[:i], facts[i+1:]...))
}

// Prompt e o texto que vai no comeco da conversa ("" se nao tem memoria).
func Prompt(facts []string) string {
	if len(facts) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("[Memória: coisas que o usuário pediu para você lembrar de conversas anteriores. Use quando fizer sentido; não precisa repetir.]\n")
	for _, f := range facts {
		sb.WriteString("- " + f + "\n")
	}
	return sb.String()
}

// pedidos que viram memoria, no comeco da mensagem
var asks = []string{
	"lembre-se de que", "lembre-se que", "lembre-se:", "lembre-se",
	"lembra de que", "lembra que", "lembre que", "lembre de que",
	"lembra disso:", "lembre disso:", "lembra:", "lembre:",
	"guarda que", "guarde que", "memoriza que", "memorize que",
	"nao esquece que", "não esquece que", "nao esqueca que", "não esqueça que",
	"remember that", "remember:",
}

// Detect ve se a mensagem pede para lembrar de algo e devolve o fato.
// Ex.: "lembra que eu programo em Go" -> "Eu programo em Go".
func Detect(msg string) (string, bool) {
	s := strings.TrimSpace(msg)
	low := strings.ToLower(s)
	for _, p := range []string{"por favor, ", "por favor ", "ei, ", "ei "} {
		if strings.HasPrefix(low, p) {
			s, low = s[len(p):], low[len(p):]
		}
	}
	for _, a := range asks {
		if strings.HasPrefix(low, a) {
			f := clean(strings.TrimLeft(s[len(a):], " ,:"))
			if utf8.RuneCountInString(f) < 3 {
				return "", false
			}
			return f, true
		}
	}
	return "", false
}

// clean deixa o fato numa linha so, sem ponto final e com maiuscula.
func clean(f string) string {
	f = strings.Join(strings.Fields(f), " ")
	f = strings.TrimRight(f, " .!")
	if r, n := utf8.DecodeRuneInString(f); n > 0 {
		f = string(unicode.ToUpper(r)) + f[n:]
	}
	return f
}
