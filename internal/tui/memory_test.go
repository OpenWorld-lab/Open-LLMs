package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/OpenWorld-lab/Open-LLMs/internal/backend"
	"github.com/OpenWorld-lab/Open-LLMs/internal/memory"
)

// gravador e um backend que guarda o que recebeu.
type gravador struct {
	fake
	got chan []backend.Msg
}

func (g gravador) Send(_ context.Context, h []backend.Msg, _ backend.Delta) (backend.Stats, error) {
	g.got <- h
	return backend.Stats{}, nil
}

func TestMemoria(t *testing.T) {
	home := t.TempDir()
	m := newTest(home)
	prog = tea.NewProgram(m, tea.WithInput(nil), tea.WithoutRenderer())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	g := gravador{got: make(chan []backend.Msg, 4)}
	m.active, m.cur, m.be, m.ph = 0, 0, g, ready
	recebe := func() []backend.Msg {
		select {
		case h := <-g.got:
			return h
		case <-time.After(5 * time.Second):
			t.Fatal("a IA nao recebeu a mensagem")
		}
		return nil
	}

	// "lembra que" guarda na memoria
	m.send("lembra que meu nome é Davi e eu programo em Go")
	recebe()
	if got := memory.Load(home); len(got) != 1 || got[0] != "Meu nome é Davi e eu programo em Go" {
		t.Fatalf("memoria: %q", got)
	}
	if !strings.Contains(plain(m.notice), "Guardei na memória") {
		t.Errorf("aviso: %q", plain(m.notice))
	}

	// conversa nova: a primeira mensagem leva a memoria, a tela nao mostra
	m.ph = ready
	m.newChat()
	m.send("qual é o meu nome?")
	h := recebe()
	if len(h) != 1 || !strings.Contains(h[0].Content, "- Meu nome é Davi e eu programo em Go") || !strings.HasSuffix(h[0].Content, "qual é o meu nome?") {
		t.Fatalf("a memoria nao foi junto: %+v", h)
	}
	if m.msgs[0].text != "qual é o meu nome?" {
		t.Errorf("a memoria apareceu na tela: %q", m.msgs[0].text)
	}

	// Ctrl+L: ve, adiciona pela tela e apaga
	m.ph = ready
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	if m.ov != ovMemory {
		t.Fatal("ctrl+l nao abriu a memoria")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("prefiro respostas curtas")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	v := plain(m.View())
	for _, want := range []string{"Memória", "Meu nome é Davi", "Prefiro respostas curtas", "2 itens"} {
		if !strings.Contains(v, want) {
			t.Errorf("falta %q na tela:\n%s", want, v)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	if got := memory.Load(home); len(got) != 1 || got[0] != "Prefiro respostas curtas" {
		t.Fatalf("ctrl+d apagou errado: %q", got)
	}
	for _, w := range []int{60, 80, 160} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		for _, l := range strings.Split(plain(m.View()), "\n") {
			if n := len([]rune(l)); n > w {
				t.Fatalf("linha com %d colunas em tela de %d: %q", n, w, l)
			}
		}
	}
}
