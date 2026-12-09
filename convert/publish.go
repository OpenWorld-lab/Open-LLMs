package convert

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HubOrg e a organizacao do Hugging Face onde as IAs convertidas sao publicadas.
var HubOrg = "Openworld-lab"

// HubURL e o endereco do Hugging Face (trocado nos testes).
var HubURL = "https://huggingface.co"

// Token le a chave do Hugging Face: HF_TOKEN ou o arquivo padrao do Hugging Face.
func Token() string {
	if t := strings.TrimSpace(os.Getenv("HF_TOKEN")); t != "" {
		return t
	}
	if b, err := os.ReadFile(TokenPath()); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// TokenPath e onde a chave fica salva (o mesmo lugar que as ferramentas do Hugging Face usam).
func TokenPath() string {
	if h := os.Getenv("HF_HOME"); h != "" {
		return filepath.Join(h, "token")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "huggingface", "token")
}

type hub struct {
	token string
	c     *http.Client
}

func (h hub) do(method, url, ctype string, body io.Reader, out any) error {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("User-Agent", "open-llms")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
		if strings.Contains(ctype, "git-lfs") {
			req.Header.Set("Accept", ctype)
		}
	}
	resp, err := h.c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(b))
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		return &hubError{resp.StatusCode, msg}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

type hubError struct {
	Code int
	Msg  string
}

func (e *hubError) Error() string { return fmt.Sprintf("Hugging Face respondeu %d: %s", e.Code, e.Msg) }

// CheckAccess confere a chave e se a conta pode publicar na organizacao.
func CheckAccess(token string) (user string, err error) {
	if token == "" {
		return "", fmt.Errorf("falta a chave do Hugging Face: rode open-llms hf-login")
	}
	h := hub{token, &http.Client{Timeout: 30 * time.Second}}
	var who struct {
		Name string `json:"name"`
		Orgs []struct {
			Name string `json:"name"`
		} `json:"orgs"`
		Auth struct {
			AccessToken struct {
				Role        string `json:"role"`
				FineGrained struct {
					Scoped []struct {
						Entity struct {
							Type string `json:"type"`
							Name string `json:"name"`
						} `json:"entity"`
						Permissions []string `json:"permissions"`
					} `json:"scoped"`
				} `json:"fineGrained"`
			} `json:"accessToken"`
		} `json:"auth"`
	}
	if err := h.do("GET", HubURL+"/api/whoami-v2", "", nil, &who); err != nil {
		return "", fmt.Errorf("chave do Hugging Face recusada (%v); gere outra com permissao de escrita", err)
	}
	if r := who.Auth.AccessToken.Role; r == "read" {
		return who.Name, fmt.Errorf("a chave de %s so tem leitura; gere uma com permissao de escrita (write)", who.Name)
	}
	member := false
	for _, o := range who.Orgs {
		member = member || strings.EqualFold(o.Name, HubOrg)
	}
	if member && who.Auth.AccessToken.Role == "fineGrained" {
		ok := false
		for _, sc := range who.Auth.AccessToken.FineGrained.Scoped {
			if sc.Entity.Type == "org" && strings.EqualFold(sc.Entity.Name, HubOrg) {
				for _, p := range sc.Permissions {
					ok = ok || p == "repo.write"
				}
			}
		}
		if !ok {
			return who.Name, fmt.Errorf("a chave e do tipo Fine-grained e nao pode escrever na %s; em huggingface.co/settings/tokens edite a chave e marque a %s com permissao de escrita em repositorios, ou crie uma do tipo Write", HubOrg, HubOrg)
		}
	}
	if member {
		return who.Name, nil
	}
	return who.Name, fmt.Errorf("publicar e so para a equipe do Open-LLMs (a conta %s nao e da %s); para usar a IA voce mesmo, rode o mesmo comando sem --publicar", who.Name, HubOrg)
}

// PublishOptions descreve o que vai para o Hugging Face.
type PublishOptions struct {
	Token    string
	Repo     string   // nome do repositorio dentro da organizacao
	GGUF     string   // arquivo convertido
	Extra    []string // arquivos que vao junto (licenca)
	Card     string   // README.md do repositorio
	Progress func(done, total int64)
	Log      func(string)
}

// Publish cria (se preciso) HubOrg/Repo e envia o GGUF, o README e os extras.
func Publish(o PublishOptions) error {
	h := hub{o.Token, &http.Client{}}
	log := o.Log
	if log == nil {
		log = func(string) {}
	}
	repo := HubOrg + "/" + o.Repo
	err := h.do("POST", HubURL+"/api/repos/create", "application/json",
		jsonBody(map[string]any{"type": "model", "name": o.Repo, "organization": HubOrg}), nil)
	if he, ok := err.(*hubError); ok && he.Code == http.StatusConflict {
		err = nil // ja existe
	}
	if err != nil {
		return fmt.Errorf("criar %s: %w", repo, err)
	}
	log("Conferindo o arquivo...")
	oid, size, err := fileSHA256(o.GGUF)
	if err != nil {
		return err
	}
	log("Enviando para huggingface.co/" + repo + "...")
	if err := h.uploadLFS(repo, o.GGUF, oid, size, o.Progress); err != nil {
		return err
	}
	var lines []string
	add := func(key string, v any) {
		b, _ := json.Marshal(map[string]any{"key": key, "value": v})
		lines = append(lines, string(b))
	}
	add("header", map[string]string{"summary": "Envia " + filepath.Base(o.GGUF), "description": "Convertido com o open-llms converter."})
	add("lfsFile", map[string]any{"path": filepath.Base(o.GGUF), "algo": "sha256", "oid": oid, "size": size})
	if o.Card != "" {
		add("file", map[string]string{"path": "README.md", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(o.Card))})
	}
	for _, p := range o.Extra {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		add("file", map[string]string{"path": filepath.Base(p), "encoding": "base64", "content": base64.StdEncoding.EncodeToString(b)})
	}
	if err := h.do("POST", HubURL+"/api/models/"+repo+"/commit/main", "application/x-ndjson",
		strings.NewReader(strings.Join(lines, "\n")+"\n"), nil); err != nil {
		return fmt.Errorf("gravar no repositorio: %w", err)
	}
	return nil
}

func jsonBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	s := sha256.New()
	n, err := io.Copy(s, f)
	return hex.EncodeToString(s.Sum(nil)), n, err
}

type lfsAction struct {
	Href   string            `json:"href"`
	Header map[string]string `json:"header"`
}

// uploadLFS envia um arquivo grande pelo protocolo Git LFS do Hugging Face,
// em partes quando o servidor pede.
func (h hub) uploadLFS(repo, path, oid string, size int64, prog func(done, total int64)) error {
	var batch struct {
		Objects []struct {
			Actions *struct {
				Upload *lfsAction `json:"upload"`
				Verify *lfsAction `json:"verify"`
			} `json:"actions"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"objects"`
	}
	err := h.do("POST", HubURL+"/"+repo+".git/info/lfs/objects/batch", "application/vnd.git-lfs+json",
		jsonBody(map[string]any{"operation": "upload", "transfers": []string{"basic", "multipart"},
			"objects": []map[string]any{{"oid": oid, "size": size}}, "hash_algo": "sha256"}), &batch)
	if err != nil {
		return err
	}
	if len(batch.Objects) != 1 {
		return fmt.Errorf("resposta inesperada do Hugging Face")
	}
	ob := batch.Objects[0]
	if ob.Error != nil {
		return fmt.Errorf("Hugging Face: %s", ob.Error.Message)
	}
	if ob.Actions == nil || ob.Actions.Upload == nil {
		if prog != nil {
			prog(size, size) // o arquivo ja estava la
		}
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	up := ob.Actions.Upload
	if cs, ok := up.Header["chunk_size"]; ok {
		chunk, err := strconv.ParseInt(cs, 10, 64)
		if err != nil || chunk <= 0 {
			return fmt.Errorf("tamanho de parte invalido: %q", cs)
		}
		var nums []int
		keys := map[int]string{} // o Hugging Face numera as partes com zeros: "00001"
		for k := range up.Header {
			if n, err := strconv.Atoi(k); err == nil {
				nums = append(nums, n)
				keys[n] = k
			}
		}
		sort.Ints(nums)
		type part struct {
			N    int    `json:"partNumber"`
			ETag string `json:"etag"`
		}
		var parts []part
		var done int64
		for i, n := range nums {
			off := int64(i) * chunk
			ln := min(chunk, size-off)
			etag, err := h.put(up.Header[keys[n]], io.NewSectionReader(f, off, ln), ln, nil, func(d int64) {
				if prog != nil {
					prog(done+d, size)
				}
			})
			if err != nil {
				return fmt.Errorf("parte %d: %w", n, err)
			}
			done += ln
			parts = append(parts, part{n, etag})
		}
		if err := h.do("POST", up.Href, "application/vnd.git-lfs+json",
			jsonBody(map[string]any{"oid": oid, "parts": parts}), nil); err != nil {
			return fmt.Errorf("fechar envio: %w", err)
		}
	} else {
		if _, err := h.put(up.Href, f, size, up.Header, func(d int64) {
			if prog != nil {
				prog(d, size)
			}
		}); err != nil {
			return err
		}
	}
	if v := ob.Actions.Verify; v != nil {
		req, _ := http.NewRequest("POST", v.Href, jsonBody(map[string]any{"oid": oid, "size": size}))
		req.Header.Set("Content-Type", "application/vnd.git-lfs+json")
		for k, val := range v.Header {
			req.Header.Set(k, val)
		}
		req.Header.Set("Authorization", "Bearer "+h.token)
		resp, err := h.c.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("verificacao do envio: %s", resp.Status)
		}
	}
	return nil
}

type countReader struct {
	r    io.Reader
	n    int64
	tick func(int64)
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.tick != nil {
		c.tick(c.n)
	}
	return n, err
}

// put envia um pedaco para uma URL assinada (sem a chave do Hugging Face).
func (h hub) put(url string, r io.Reader, n int64, hdr map[string]string, tick func(int64)) (string, error) {
	req, err := http.NewRequest("PUT", url, &countReader{r: r, tick: tick})
	if err != nil {
		return "", err
	}
	req.ContentLength = n
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := h.c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("envio: %s", resp.Status)
	}
	return resp.Header.Get("ETag"), nil
}

// SourceInfo pega a licenca do modelo original no Hugging Face.
func SourceInfo(repo string) (license string) {
	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Get(HubURL + "/api/models/" + repo)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var info struct {
		CardData struct {
			License any `json:"license"`
		} `json:"cardData"`
	}
	json.NewDecoder(resp.Body).Decode(&info)
	if s, ok := info.CardData.License.(string); ok {
		return s
	}
	return ""
}
