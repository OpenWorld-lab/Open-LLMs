package tui

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/OpenWorld-lab/Open-LLMs/internal/update"
)

// O app aberto ha horas tem que perceber a versao que saiu depois.
func TestConfereDeNovo(t *testing.T) {
	var tag atomic.Value
	tag.Store("v0.3.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/"+update.Repo+"/releases/tag/"+tag.Load().(string), http.StatusFound)
	}))
	defer srv.Close()
	oldBase, oldEvery := update.Base, updEvery
	update.Base, updEvery = srv.URL, 10*time.Millisecond
	defer func() { update.Base, updEvery = oldBase, oldEvery }()

	m := newTest(t.TempDir())
	msg := checkUpdate(m.version)()
	if u := msg.(updMsg); u.state != updOK {
		t.Fatalf("ao abrir: %+v", u)
	}
	_, cmd := m.Update(msg)
	tag.Store("v0.3.1") // saiu versao nova com o app aberto
	if got := runUntilUpd(cmd); got.state != updDownload || got.v != "v0.3.1" {
		t.Fatalf("nao percebeu a versao nova: %+v", got)
	}
}

// runUntilUpd roda os comandos (e lotes) ate sair um updMsg.
func runUntilUpd(cmd tea.Cmd) updMsg {
	for i := 0; cmd != nil && i < 10; i++ {
		switch msg := cmd().(type) {
		case updMsg:
			return msg
		case tea.BatchMsg:
			var next tea.Cmd
			for _, c := range msg {
				if c == nil {
					continue
				}
				if r := c(); r != nil {
					if u, ok := r.(updMsg); ok {
						return u
					}
					if _, ok := r.(updTickMsg); ok {
						next = checkUpdate("v0.3.0")
					}
				}
			}
			cmd = next
		case updTickMsg:
			cmd = checkUpdate("v0.3.0")
		default:
			return updMsg{}
		}
	}
	return updMsg{}
}
