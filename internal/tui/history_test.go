package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/OpenWorld-lab/Open-LLMs/internal/backend"
	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/history"
)

// conversa termina uma troca como se a IA tivesse respondido.
func conversa(m *Model, pergunta, resposta string) {
	name := catalog.Models[m.active].Label
	m.msgs = append(m.msgs, message{user: true, text: pergunta}, message{model: name})
	m.ph = generating
	m.Update(deltaMsg{text: resposta})
	m.Update(doneMsg{st: backend.Stats{TokS: 10, Tokens: 5}, dur: time.Second})
}

func TestHistorico(t *testing.T) {
	home := t.TempDir()
	m := newTest(home)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.active, m.cur, m.be, m.ph = 0, 0, fake{}, ready
	conversa(m, "Qual a capital da França?", "Paris.")
	conversa(m, "E da Itália?", "Roma.")
	first := m.conv.ID

	m.newChat()
	time.Sleep(5 * time.Millisecond)
	conversa(m, "Me dá uma receita de bolo", "Farinha, ovos e açúcar.")

	l := history.List(home)
	if len(l) != 2 || l[0].Title != "Me dá uma receita de bolo" || len(l[1].Msgs) != 4 {
		t.Fatalf("historico: %+v", l)
	}

	// abre pelo Ctrl+R, busca e reabre a primeira
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if m.ov != ovHistory {
		t.Fatal("ctrl+r nao abriu o historico")
	}
	v := plain(m.View())
	for _, want := range []string{"Histórico", "Qual a capital da França?", "Me dá uma receita de bolo", "hoje", "2 conversas"} {
		if !strings.Contains(v, want) {
			t.Errorf("falta %q na tela:\n%s", want, v)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("capital")})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.ov != ovNone || m.conv == nil || m.conv.ID != first || len(m.msgs) != 4 || m.msgs[3].text != "Roma." {
		t.Fatalf("nao reabriu a conversa certa: %+v", m.msgs)
	}
	if m.msgs[3].rendered == "" {
		t.Error("resposta reaberta sem markdown")
	}
	// continua a conversa reaberta: grava no mesmo arquivo
	conversa(m, "E da Alemanha?", "Berlim.")
	if c, _ := history.Load(home, first); len(c.Msgs) != 6 {
		t.Fatalf("nao continuou no mesmo arquivo: %d mensagens", len(c.Msgs))
	}
	if len(history.List(home)) != 2 {
		t.Fatal("criou arquivo novo ao continuar")
	}

	// apaga pelo Ctrl+D
	m.openHistory()
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	if len(history.List(home)) != 1 {
		t.Fatal("ctrl+d nao apagou")
	}
	if m.conv != nil {
		t.Error("apagou a conversa aberta mas ela continuou ligada ao arquivo")
	}

	// cabe na tela em varios tamanhos, com muitas conversas
	for i := 0; i < 40; i++ {
		history.Save(home, &history.Conv{ID: fmt.Sprintf("x%02d", i), ModelID: catalog.Models[0].ID,
			Msgs: []history.Msg{{User: true, Text: strings.Repeat("pergunta longa ", 10)}}})
	}
	for _, sz := range [][2]int{{80, 24}, {60, 20}, {160, 45}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.openHistory()
		for i := 0; i < 45; i++ {
			checkFits(t, "historico", m.View(), sz[0], sz[1])
			m.Update(tea.KeyMsg{Type: tea.KeyDown})
		}
		m.closeOverlay()
	}
}

func TestTrim(t *testing.T) {
	var hist []backend.Msg
	for i := 0; i < 50; i++ {
		hist = append(hist, backend.Msg{Role: "user", Content: strings.Repeat("a", 300)},
			backend.Msg{Role: "assistant", Content: strings.Repeat("b", 300)})
	}
	hist = append(hist, backend.Msg{Role: "user", Content: "ultima"})
	out := backend.Trim(hist, 4096)
	total := 0
	for _, h := range out {
		total += len(h.Content)
	}
	if out[len(out)-1].Content != "ultima" || out[0].Role != "user" || total > 4096*3/4*3 || len(out) < 10 {
		t.Fatalf("trim: %d mensagens, %d caracteres, primeira %s", len(out), total, out[0].Role)
	}
	if got := backend.Trim(hist[:3], 4096); len(got) != 3 {
		t.Fatal("cortou conversa que cabia")
	}
}
