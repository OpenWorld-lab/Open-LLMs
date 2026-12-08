package tui

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/OpenWorld-lab/Open-LLMs/internal/backend"
	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

var esc = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

func plain(s string) string { return esc.ReplaceAllString(s, "") }

func newTest(home string) *Model {
	return newModel(runner.Runner{Home: home},
		sys.Info{CPU: "13th Gen Intel(R) Core(TM) i5-13420H", Threads: 12, RAMGB: 15.7}, "v0.3.0")
}

// fake e um backend de mentira para desenhar a tela da conversa.
type fake struct{}

func (fake) Send(context.Context, []backend.Msg, backend.Delta) (backend.Stats, error) {
	return backend.Stats{}, nil
}
func (fake) Reset()         {}
func (fake) Close()         {}
func (fake) Engine() string { return "llama.cpp b13081" }
func (fake) URL() string    { return "http://127.0.0.1:8080" }
func (fake) CtxMax() int    { return 8192 }

func checkFits(t *testing.T, name string, v string, w, h int) {
	t.Helper()
	lines := strings.Split(plain(v), "\n")
	if len(lines) > h {
		t.Fatalf("%s %dx%d: %d linhas", name, w, h, len(lines))
	}
	for _, l := range lines {
		if n := len([]rune(l)); n > w {
			t.Fatalf("%s %dx%d: linha com %d colunas: %q", name, w, h, n, l)
		}
	}
}

// Nenhuma tela pode passar do tamanho da janela.
func TestViewFits(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {100, 30}, {160, 45}, {60, 20}, {120, 40}} {
		w, h := sz[0], sz[1]
		m := newTest(t.TempDir())
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		checkFits(t, "inicio", m.View(), w, h)

		m.open(ovModels)
		for i := 0; i < len(catalog.Models)+2; i++ {
			checkFits(t, "seletor", m.View(), w, h)
			m.Update(tea.KeyMsg{Type: tea.KeyDown})
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("qwen")})
		checkFits(t, "seletor-busca", m.View(), w, h)
		m.closeOverlay()
		m.open(ovCommands)
		checkFits(t, "comandos", m.View(), w, h)
		m.closeOverlay()

		m.active, m.cur, m.be, m.ph, m.ctxUsed, m.lastTokS = 0, 0, fake{}, ready, 1234, 2.1
		m.msgs = []message{
			{user: true, text: "Explica o que é RAM em uma frase."},
			{model: "Gemma 4 12B", text: "A RAM é a memória de curto prazo do computador.", stats: "2,1 tok/s · 14 tokens · 7,2 s"},
		}
		m.msgs[1].rendered = m.markdown(m.msgs[1].text)
		m.layout()
		m.refresh()
		checkFits(t, "conversa", m.View(), w, h)
		if os.Getenv("OL_SHOW") != "" && w == 120 {
			m2 := newTest(t.TempDir())
			m2.Update(tea.WindowSizeMsg{Width: w, Height: h})
			t.Log("\n" + plain(m2.View()))
			t.Log("\n" + plain(m.View()))
			m.open(ovModels)
			t.Log("\n" + plain(m.View()))
		}
	}
}

// Enter sem IA carregada guarda a mensagem e comeca a carregar.
func TestSubmitLoadsFirst(t *testing.T) {
	old := loadFn
	loadFn = func(runner.Runner, catalog.Model, float64, bool) {}
	defer func() { loadFn = old }()
	m := newTest(t.TempDir())
	prog = tea.NewProgram(m, tea.WithInput(nil), tea.WithoutRenderer())
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.ta.SetValue("oi")
	m.submit()
	if m.pending != "oi" || m.ph != loading || m.active != m.cur {
		t.Fatalf("pending=%q ph=%v active=%d cur=%d", m.pending, m.ph, m.active, m.cur)
	}
}

// A ultima IA usada volta escolhida na proxima vez.
func TestRemembersLast(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "ultima-ia.txt"), []byte("llama3.2-1b"), 0o644)
	m := newTest(home)
	if catalog.Models[m.cur].ID != "llama3.2-1b" {
		t.Fatalf("escolheu %s", catalog.Models[m.cur].ID)
	}
}

// Teste de ponta a ponta com um modelo de verdade (OL_E2E=pasta).
func TestE2E(t *testing.T) {
	home := os.Getenv("OL_E2E")
	if home == "" {
		t.Skip("defina OL_E2E para rodar")
	}
	os.MkdirAll(home, 0o755)
	os.WriteFile(filepath.Join(home, "ultima-ia.txt"), []byte("qwen3-0.6b"), 0o644)
	m := newTest(home)
	prog = tea.NewProgram(m, tea.WithInput(nil), tea.WithoutRenderer())
	done := make(chan struct{})
	go func() {
		defer close(done)
		prog.Send(tea.WindowSizeMsg{Width: 130, Height: 36})
		prog.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Quanto é 2+2? Responda só o número. /no_think")})
		time.Sleep(300 * time.Millisecond)
		prog.Send(tea.KeyMsg{Type: tea.KeyEnter})
		deadline := time.Now().Add(15 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(300 * time.Millisecond)
			if len(m.msgs) == 2 && m.ph == ready {
				break
			}
		}
		time.Sleep(300 * time.Millisecond)
		t.Log("\n" + plain(m.View()))
		prog.Quit()
	}()
	if _, err := prog.Run(); err != nil {
		t.Fatal(err)
	}
	<-done
	if m.be != nil {
		m.be.Close()
	}
	if len(m.msgs) != 2 || strings.TrimSpace(m.msgs[1].text) == "" || m.msgs[1].err != "" {
		t.Fatalf("resposta inesperada: %+v (aviso: %q)", m.msgs, plain(m.notice))
	}
	if m.ctxUsed == 0 {
		t.Fatalf("contexto nao foi medido")
	}
}

// TestDump grava as telas com cores (OL_DUMP=pasta) para virar imagem.
func TestDump(t *testing.T) {
	dir := os.Getenv("OL_DUMP")
	if dir == "" {
		t.Skip("defina OL_DUMP")
	}
	lipgloss.SetColorProfile(termenv.TrueColor)
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "models"), 0o755)
	for _, id := range []string{"gemma4-12b", "qwen3-4b", "llama3.2-3b"} {
		mo, _ := catalog.ByID(id)
		os.WriteFile(filepath.Join(home, "models", mo.File), []byte("x"), 0o644)
	}
	os.WriteFile(filepath.Join(home, "ultima-ia.txt"), []byte("gemma4-12b"), 0o644)
	w, h := 120, 34
	save := func(name string, m *Model) { os.WriteFile(filepath.Join(dir, name+".ans"), []byte(m.View()), 0o644) }

	m := newTest(home)
	m.version = "v0.6.0"
	m.homeShown = "~/.open-llms"
	m.tip = tips[0]
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	save("1-inicio", m)

	m.active, m.be, m.ph, m.ctxUsed, m.lastTokS = m.cur, fake{}, ready, 1234, 2.1
	m.msgs = []message{
		{user: true, text: "Me explica o que é RAM e por que ela importa pra rodar IA no PC."},
		{model: "Gemma 4 12B", text: `A **RAM** é a memória de curto prazo do computador: guarda o que está em uso agora.

Para rodar IA no PC ela importa porque:

- o modelo inteiro precisa caber nela;
- a cada palavra gerada, o processador lê o modelo todo da RAM;
- RAM mais rápida = mais **tokens por segundo**.`, stats: "2,1 tok/s · 92 tokens · 44 s"},
		{user: true, text: "E quanto de RAM eu preciso pro Gemma 4 12B?"},
		{model: "Gemma 4 12B", text: "Uns **14 GB** para rodar com folga. Com 8 GB, use o **Gemma 4 E2B**.", stats: "2,0 tok/s · 24 tokens · 12 s"},
	}
	m.layout()
	for i := range m.msgs {
		if !m.msgs[i].user {
			m.msgs[i].rendered = m.markdown(m.msgs[i].text)
		}
	}
	m.refresh()
	save("2-conversa", m)
	m.open(ovModels)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	save("3-seletor", m)
	m.closeOverlay()
	m.open(ovCommands)
	save("4-comandos", m)
}
