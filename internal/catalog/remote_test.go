package catalog

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAddEntryELista(t *testing.T) {
	b, err := addEntry(nil, Entry{ID: "x-q4_0", Label: "X", Repo: "OpenWorld-lab/X-GGUF", File: "x-q4_0.gguf"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = addEntry(b, Entry{ID: "y-q4_0", Label: "Y", Repo: "OpenWorld-lab/Y-GGUF", File: "y-q4_0.gguf"})
	b, _ = addEntry(b, Entry{ID: "x-q4_0", Label: "X novo", Repo: "OpenWorld-lab/X-GGUF", File: "x-q4_0.gguf", OwnMotor: true})
	b, _ = addEntry(b, Entry{ID: "ruim", Repo: "a/b", File: "../fora.gguf"})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(b) }))
	defer srv.Close()
	RemoteURL = srv.URL
	RemoteAPI = "http://127.0.0.1:1/api" // API fora do ar: usa o link comum
	saved := Models
	defer func() { Models = saved }()
	home := t.TempDir()
	LoadRemote(home)
	var got []Model
	for _, m := range Models {
		if m.Family == RemoteFamily {
			got = append(got, m)
		}
	}
	if len(got) != 2 || got[0].Label != "X novo" || !got[0].OwnMotor || got[1].ID != "y-q4_0" {
		t.Fatalf("lista: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(home, "catalogo.json")); err != nil {
		t.Fatal("nao guardou a copia")
	}
	// sem internet, usa a copia guardada
	Models = saved
	RemoteURL = "http://127.0.0.1:1/nada"
	RemoteAPI = RemoteURL
	LoadRemote(home)
	if m, ok := ByID("y-q4_0"); !ok || m.Repo != "OpenWorld-lab/Y-GGUF" {
		t.Fatal("copia guardada nao carregou")
	}
}
