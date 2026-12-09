package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestIAsDeVerdade roda as IAs da pasta OL_MOTOR_DIR no motor proprio:
// conversa reaberta do historico e conversa longa (passando de 4 mil tokens).
// Sem a variavel, o teste e pulado.
func TestIAsDeVerdade(t *testing.T) {
	dir := os.Getenv("OL_MOTOR_DIR")
	if dir == "" {
		t.Skip("defina OL_MOTOR_DIR com uma pasta de arquivos .gguf")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.gguf"))
	var filler strings.Builder
	topics := []string{"the river", "the old mill", "a market town", "the harvest", "the winter roads", "a small school", "the lighthouse", "the bakery"}
	for i := 0; filler.Len() < 19000; i++ {
		fmt.Fprintf(&filler, "Paragraph %d. In the story, %s changes slowly over the years; people talk about %s and remember details like the number %d of steps and the color of the doors. ",
			i+1, topics[i%len(topics)], topics[(i*3+1)%len(topics)], 100+i*7)
	}
	for _, p := range paths {
		t.Run(filepath.Base(p), func(t *testing.T) {
			m, err := OpenMotor(p, 15.7)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			ask := func(hist []Msg) (string, Stats) {
				var sb strings.Builder
				st, err := m.Send(context.Background(), hist, func(s string, think bool) {
					if !think {
						sb.WriteString(s)
					}
				})
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(sb.String()), st
			}
			// conversa reaberta: o motor nunca viu as duas primeiras mensagens
			got, _ := ask([]Msg{{"user", "My name is Davi and I live in Recife. Reply with just: OK."}, {"assistant", "OK"},
				{"user", "What is my name and my city? Answer in a few words."}})
			t.Logf("reaberta: %q", got)
			if !strings.Contains(got, "Davi") || !strings.Contains(got, "Recife") {
				t.Errorf("nao lembrou da conversa reaberta: %q", got)
			}
			// conversa longa
			m.Reset()
			t0 := time.Now()
			got, st := ask([]Msg{
				{"user", "Remember this: the secret code is 4817. Reply with just: OK."}, {"assistant", "OK"},
				{"user", "Read this text and reply with just: OK.\n\n" + filler.String()}, {"assistant", "OK"},
				{"user", "What is the secret code I told you at the start? Answer with just the number."}})
			t.Logf("longa: %q (contexto %d de %d tokens, %.0fs)", got, st.Ctx, m.CtxMax(), time.Since(t0).Seconds())
			if !strings.Contains(got, "4817") {
				t.Errorf("perdeu o codigo na conversa longa: %q", got)
			}
			if st.Ctx < 4200 {
				t.Errorf("a conversa longa so ocupou %d tokens; o teste devia passar de 4 mil", st.Ctx)
			}
		})
	}
}
