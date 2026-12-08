package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConversa roda uma conversa curta em cada modelo de OL_MOTOR_DIR
// (arquivos .gguf). Sem a variavel, o teste e pulado.
func TestConversa(t *testing.T) {
	dir := os.Getenv("OL_MOTOR_DIR")
	if dir == "" {
		t.Skip("defina OL_MOTOR_DIR com modelos .gguf")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.gguf"))
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			s, err := Open(f, 1024, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.samp.Temp = 0 // guloso: resposta estavel
			ask := func(q string) string {
				var sb strings.Builder
				st, err := s.Send(context.Background(), q, func(p string) { sb.WriteString(p) })
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("> %s\n%s\n[%.1f tok/s, %d tokens]", q, sb.String(), st.GenTokS, st.Tokens)
				return sb.String()
			}
			ask("My name is Davi. Reply with just: OK.")
			if a := ask("What is my name? Answer with one word."); !strings.Contains(a, "Davi") {
				t.Errorf("nao lembrou o nome: %q", a)
			}
		})
	}
}
