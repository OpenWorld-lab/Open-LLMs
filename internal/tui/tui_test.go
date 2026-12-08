package tui

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

func plain(s string) string { return ansi.ReplaceAllString(s, "") }

func newTest(home string) *Model {
	m := &Model{r: runner.Runner{Home: home}, info: sys.Info{CPU: "13th Gen Intel(R) Core(TM) i5-13420H", Threads: 12, RAMGB: 15.7}, focusSide: true, active: -1}
	return m
}

// O desenho nao pode passar do tamanho da janela, em nenhum tamanho comum.
func TestViewFits(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {100, 30}, {160, 45}, {60, 20}} {
		m := newTest(t.TempDir())
		mm, _ := Run0(m)
		mm.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		for i := 0; i < len(catalog.Models); i++ {
			v := plain(mm.View())
			lines := strings.Split(v, "\n")
			if len(lines) > sz[1] {
				t.Fatalf("%dx%d: %d linhas", sz[0], sz[1], len(lines))
			}
			for _, l := range lines {
				if w := len([]rune(l)); w > sz[0] {
					t.Fatalf("%dx%d: linha com %d colunas: %q", sz[0], sz[1], w, l)
				}
			}
			mm.Update(tea.KeyMsg{Type: tea.KeyDown})
		}
		if os.Getenv("OL_SHOW") != "" && sz[0] == 160 {
			t.Log("\n" + plain(mm.View()))
		}
	}
}

// Run0 monta o modelo como Run faz, sem abrir o terminal.
func Run0(m *Model) (*Model, error) {
	full := *m
	r := full
	r.ta, r.sp, r.vp, r.bar = mkWidgets()
	return &r, nil
}

// Teste de ponta a ponta com um modelo de verdade (OL_E2E=pasta).
func TestE2E(t *testing.T) {
	home := os.Getenv("OL_E2E")
	if home == "" {
		t.Skip("defina OL_E2E para rodar")
	}
	m, _ := Run0(newTest(home))
	var out bytes.Buffer
	prog = tea.NewProgram(m, tea.WithInput(nil), tea.WithOutput(&out), tea.WithoutSignalHandler())
	go func() {
		prog.Send(tea.WindowSizeMsg{Width: 140, Height: 40})
		for i, mo := range catalog.Models {
			if mo.ID == "qwen3-0.6b" {
				m.cursor = i
			}
		}
		prog.Send(tea.KeyMsg{Type: tea.KeyEnter})
		for m.ph != ready {
			time.Sleep(200 * time.Millisecond)
		}
		t.Log("carregado: " + m.be.Engine() + " " + m.be.URL())
		prog.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Qual é a capital do Brasil? Responda em uma frase. /no_think")})
		time.Sleep(300 * time.Millisecond)
		prog.Send(tea.KeyMsg{Type: tea.KeyEnter})
		time.Sleep(time.Second)
		for m.ph == generating {
			time.Sleep(200 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		t.Log("\n" + plain(m.View()))
		prog.Quit()
	}()
	if _, err := prog.Run(); err != nil {
		t.Fatal(err)
	}
	if m.be != nil {
		m.be.Close()
	}
	last := m.msgs[len(m.msgs)-1]
	if !strings.Contains(last.text, "Bras") {
		t.Fatalf("resposta inesperada: %q (erro %q)", last.text, last.err)
	}
}

// A linha selecionada de um modelo ja baixado e carregado cabe numa linha so.
func TestSelectedRowOneLine(t *testing.T) {
	home := t.TempDir()
	mo := catalog.Models[len(catalog.Models)-1]
	os.MkdirAll(home+"/models", 0o755)
	os.WriteFile(home+"/models/"+mo.File, []byte("x"), 0o644)
	m, _ := Run0(newTest(home))
	m.cursor, m.active = len(catalog.Models)-1, len(catalog.Models)-1
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	side := plain(m.sidebar(38))
	for _, l := range strings.Split(side, "\n") {
		if strings.TrimSpace(l) == "✓" {
			t.Fatalf("o ✓ caiu para a linha de baixo:\n%s", side)
		}
	}
}
