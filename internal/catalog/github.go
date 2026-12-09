package catalog

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// GitHubRepo e onde fica catalogo.json.
var GitHubRepo = "OpenWorld-lab/Open-LLMs"

// EditURL e a pagina para editar a lista pelo navegador.
var EditURL = "https://github.com/" + GitHubRepo + "/edit/main/catalogo.json"

// AddToGitHub acrescenta (ou troca, se o id ja existe) uma IA em catalogo.json
// direto no GitHub, usando o gh de quem tem permissao no repositorio.
func AddToGitHub(e Entry) error {
	if _, err := exec.LookPath("gh"); err != nil {
		return fmt.Errorf("o gh (GitHub CLI) nao esta instalado")
	}
	api := "repos/" + GitHubRepo + "/contents/catalogo.json"
	out, err := exec.Command("gh", "api", api).Output()
	if err != nil {
		return fmt.Errorf("ler a lista: %w", err)
	}
	var cur struct {
		SHA     string `json:"sha"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(out, &cur); err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(cur.Content, "\n", ""))
	if err != nil {
		return err
	}
	b, err := addEntry(raw, e)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{
		"message": "Catalogo: " + e.Label,
		"content": base64.StdEncoding.EncodeToString(b),
		"sha":     cur.SHA,
		"branch":  "main",
	})
	cmd := exec.Command("gh", "api", "-X", "PUT", api, "--input", "-")
	cmd.Stdin = strings.NewReader(string(body))
	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gravar a lista: %s", strings.TrimSpace(string(msg)))
	}
	return nil
}

// addEntry poe e em catalogo.json, trocando a linha de mesmo id.
func addEntry(raw []byte, e Entry) ([]byte, error) {
	var c Catalog
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, fmt.Errorf("catalogo.json invalido: %w", err)
		}
	}
	found := false
	for i := range c.Models {
		if c.Models[i].ID == e.ID {
			c.Models[i], found = e, true
		}
	}
	if !found {
		c.Models = append(c.Models, e)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	return append(b, '\n'), err
}
