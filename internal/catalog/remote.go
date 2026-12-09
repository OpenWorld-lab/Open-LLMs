package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// RemoteURL e a lista de IAs publicadas pela comunidade. Fica no GitHub para
// que uma IA nova apareca no seletor de todo mundo sem precisar de versao nova.
var RemoteURL = "https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/catalogo.json"

// RemoteFamily e o grupo dessas IAs no seletor.
const RemoteFamily = "Comunidade"

// Entry e uma linha de catalogo.json (os campos em portugues ficam no arquivo).
type Entry struct {
	ID       string  `json:"id"`
	Label    string  `json:"nome"`
	Repo     string  `json:"repo"`
	File     string  `json:"arquivo"`
	SizeGB   float64 `json:"gb"`
	Strong   string  `json:"descricao"`
	OwnMotor bool    `json:"motor_proprio"`
	By       string  `json:"enviado_por,omitempty"`
}

// Catalog e o conteudo de catalogo.json.
type Catalog struct {
	Models []Entry `json:"modelos"`
}

func cachePath(home string) string { return filepath.Join(home, "catalogo.json") }

// LoadRemote acrescenta a Models as IAs de catalogo.json. Usa a copia salva
// em home (abre na hora, mesmo sem internet) e busca a lista nova: se ainda
// nao ha copia, espera a busca; se ja ha, atualiza em segundo plano e a
// novidade aparece na proxima vez que o app abrir.
func LoadRemote(home string) {
	if b, err := os.ReadFile(cachePath(home)); err == nil {
		addRemote(b)
		go fetchRemote(home)
		return
	}
	if b, err := fetchRemote(home); err == nil {
		addRemote(b)
	}
}

func fetchRemote(home string) ([]byte, error) {
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get(RemoteURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalogo: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var c2 Catalog
	if json.Unmarshal(b, &c2) != nil {
		return nil, fmt.Errorf("catalogo invalido")
	}
	os.MkdirAll(home, 0o755)
	tmp := cachePath(home) + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, cachePath(home))
	}
	return b, nil
}

func addRemote(b []byte) {
	var c Catalog
	if json.Unmarshal(b, &c) != nil {
		return
	}
	for _, e := range c.Models {
		if e.ID == "" || e.Repo == "" || e.File == "" || filepath.Base(e.File) != e.File {
			continue // linha incompleta ou caminho estranho
		}
		if _, ok := ByID(e.ID); ok {
			continue
		}
		desc := e.Strong
		if desc == "" {
			desc = "Convertida pela comunidade do Open-LLMs."
		}
		Models = append(Models, Model{
			ID: e.ID, Family: RemoteFamily, Label: e.Label, Repo: e.Repo, File: e.File,
			SizeGB: e.SizeGB, Strong: desc, OwnMotor: e.OwnMotor,
		})
	}
}
