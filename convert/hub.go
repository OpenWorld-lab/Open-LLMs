package convert

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/fetch"
)

// arquivos do repositorio que a conversao usa
func wanted(name string) bool {
	if strings.Contains(name, "/") {
		return false // so a raiz do repositorio
	}
	switch name {
	case "config.json", "generation_config.json", "tokenizer.json", "tokenizer.model", "tokenizer_config.json", "chat_template.jinja", "LICENSE", "LICENSE.txt", "LICENSE.md":
		return true
	}
	return strings.HasSuffix(name, ".safetensors")
}

// RepoFile e um arquivo do repositorio no Hugging Face.
type RepoFile struct {
	Name string
	Size int64
}

// HubFiles lista os arquivos de um repositorio (usuario/modelo) que a
// conversao precisa, ja conferindo se a arquitetura e suportada.
func HubFiles(repo string) ([]RepoFile, error) {
	c := &http.Client{Timeout: 30 * time.Second}
	get := func(url string) (*http.Response, error) {
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("User-Agent", "open-llms")
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		switch resp.StatusCode {
		case http.StatusOK:
			return resp, nil
		case http.StatusUnauthorized, http.StatusForbidden:
			resp.Body.Close()
			return nil, fmt.Errorf("%s exige login ou aceitar a licenca no site do Hugging Face; baixe pelo navegador e converta a pasta", repo)
		case http.StatusNotFound:
			resp.Body.Close()
			return nil, fmt.Errorf("repositorio %s nao encontrado no Hugging Face", repo)
		}
		resp.Body.Close()
		return nil, fmt.Errorf("Hugging Face respondeu %s", resp.Status)
	}
	resp, err := get("https://huggingface.co/api/models/" + repo + "/tree/main")
	if err != nil {
		return nil, err
	}
	var tree []struct {
		Type string `json:"type"`
		Path string `json:"path"`
		Size int64  `json:"size"`
		LFS  *struct {
			Size int64 `json:"size"`
		} `json:"lfs"`
	}
	err = json.NewDecoder(resp.Body).Decode(&tree)
	resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("lista de arquivos de %s: %w", repo, err)
	}
	var files []RepoFile
	hasST := false
	for _, t := range tree {
		if t.Type != "file" || !wanted(t.Path) {
			continue
		}
		size := t.Size
		if t.LFS != nil {
			size = t.LFS.Size
		}
		files = append(files, RepoFile{t.Path, size})
		hasST = hasST || strings.HasSuffix(t.Path, ".safetensors")
	}
	if !hasST {
		return nil, fmt.Errorf("%s nao tem arquivos .safetensors na raiz", repo)
	}
	// confere a arquitetura antes de baixar gigas
	resp, err = get("https://huggingface.co/" + repo + "/resolve/main/config.json")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "olm-cfg")
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	defer os.RemoveAll(dir)
	f, _ := os.Create(filepath.Join(dir, "config.json"))
	_, err = f.ReadFrom(resp.Body)
	f.Close()
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if _, err := readConfig(dir); err != nil {
		return nil, err
	}
	return files, nil
}

// Download baixa os arquivos para dir. prog recebe o nome do arquivo e o progresso.
func Download(repo string, files []RepoFile, dir string, prog func(name string) func(done, total int64)) error {
	for _, f := range files {
		dest := filepath.Join(dir, f.Name)
		if st, err := os.Stat(dest); err == nil && st.Size() == f.Size {
			continue
		}
		var p fetch.Progress
		if prog != nil {
			p = prog(f.Name)
		}
		if err := fetch.Download("https://huggingface.co/"+repo+"/resolve/main/"+f.Name, dest, p); err != nil {
			return err
		}
	}
	return nil
}
