// Package history guarda as conversas em disco, uma por arquivo JSON.
package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Msg e uma mensagem salva.
type Msg struct {
	User  bool   `json:"usuario,omitempty"`
	Model string `json:"ia,omitempty"`
	Text  string `json:"texto"`
	Think string `json:"raciocinio,omitempty"`
	Stats string `json:"stats,omitempty"`
	Err   string `json:"erro,omitempty"`
}

// Conv e uma conversa.
type Conv struct {
	ID      string    `json:"id"`
	Title   string    `json:"titulo"`
	ModelID string    `json:"modelo"`
	Created time.Time `json:"criada"`
	Updated time.Time `json:"atualizada"`
	Msgs    []Msg     `json:"mensagens"`
}

// Dir e a pasta das conversas dentro de home.
func Dir(home string) string { return filepath.Join(home, "conversas") }

// NewID gera um id que ordena por data.
func NewID() string { return time.Now().Format("20060102-150405.000000") }

func path(home, id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\:`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("id de conversa invalido: %q", id)
	}
	return filepath.Join(Dir(home), id+".json"), nil
}

// Title tira um titulo curto da primeira mensagem.
func Title(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:57]) + "…"
	}
	return s
}

// Save grava a conversa (sem mensagens, nao grava nada).
func Save(home string, c *Conv) error {
	if len(c.Msgs) == 0 {
		return nil
	}
	p, err := path(home, c.ID)
	if err != nil {
		return err
	}
	if c.Created.IsZero() {
		c.Created = time.Now()
	}
	c.Updated = time.Now()
	if c.Title == "" {
		for _, m := range c.Msgs {
			if m.User {
				c.Title = Title(m.Text)
				break
			}
		}
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(home), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Load le uma conversa.
func Load(home, id string) (*Conv, error) {
	p, err := path(home, id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var c Conv
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("conversa %s estragada: %w", id, err)
	}
	return &c, nil
}

// List devolve as conversas, da mais recente para a mais antiga (sem as mensagens).
func List(home string) []Conv {
	paths, _ := filepath.Glob(filepath.Join(Dir(home), "*.json"))
	var out []Conv
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c Conv
		if json.Unmarshal(b, &c) != nil || c.ID == "" {
			continue
		}
		n := len(c.Msgs)
		c.Msgs = make([]Msg, n) // so a contagem importa na lista
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

// Delete apaga uma conversa.
func Delete(home, id string) error {
	p, err := path(home, id)
	if err != nil {
		return err
	}
	return os.Remove(p)
}
