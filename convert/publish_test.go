package convert

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeHub imita as partes do Hugging Face que o envio usa.
type fakeHub struct {
	mu        sync.Mutex
	chunk     int // 0 = envio simples
	got       []byte
	parts     map[int][]byte
	committed []map[string]any
	created   bool
}

func (f *fakeHub) handler(t *testing.T, base *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		auth := r.Header.Get("Authorization") == "Bearer chave"
		switch {
		case r.URL.Path == "/api/whoami-v2" && r.Header.Get("Authorization") == "Bearer fina":
			io.WriteString(w, `{"name":"davi","orgs":[{"name":"Openworld-lab"}],"auth":{"accessToken":{"role":"fineGrained","fineGrained":{"scoped":[{"entity":{"type":"user","name":"davi"},"permissions":["repo.write"]}]}}}}`)
		case r.URL.Path == "/api/whoami-v2":
			if !auth {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `{"name":"davi","orgs":[{"name":"Openworld-lab"}],"auth":{"accessToken":{"role":"write"}}}`)
		case r.URL.Path == "/api/repos/create":
			if f.created {
				w.WriteHeader(409)
				io.WriteString(w, `{"error":"ja existe"}`)
				return
			}
			f.created = true
			io.WriteString(w, `{}`)
		case strings.HasSuffix(r.URL.Path, ".git/info/lfs/objects/batch"):
			var req struct {
				Objects []struct {
					Oid  string `json:"oid"`
					Size int64  `json:"size"`
				} `json:"objects"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			size := req.Objects[0].Size
			up := map[string]any{"href": *base + "/upload"}
			if f.chunk > 0 {
				h := map[string]string{"chunk_size": strconv.Itoa(f.chunk)}
				for i := 1; int64((i-1)*f.chunk) < size; i++ {
					h[fmt.Sprintf("%05d", i)] = *base + "/part/" + strconv.Itoa(i)
				}
				up = map[string]any{"href": *base + "/complete", "header": h}
			}
			json.NewEncoder(w).Encode(map[string]any{"objects": []any{map[string]any{
				"oid": req.Objects[0].Oid, "size": size,
				"actions": map[string]any{"upload": up, "verify": map[string]any{"href": *base + "/verify"}}}}})
		case r.URL.Path == "/upload":
			f.got, _ = io.ReadAll(r.Body)
		case strings.HasPrefix(r.URL.Path, "/part/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/part/"))
			b, _ := io.ReadAll(r.Body)
			f.parts[n] = b
			w.Header().Set("ETag", "e"+strconv.Itoa(n))
		case r.URL.Path == "/complete":
			var c struct {
				Parts []struct {
					N    int    `json:"partNumber"`
					ETag string `json:"etag"`
				} `json:"parts"`
			}
			json.NewDecoder(r.Body).Decode(&c)
			for i, p := range c.Parts {
				if p.N != i+1 || p.ETag != "e"+strconv.Itoa(i+1) {
					t.Errorf("parte %d: %+v", i, p)
				}
				f.got = append(f.got, f.parts[p.N]...)
			}
		case r.URL.Path == "/verify":
		case strings.HasSuffix(r.URL.Path, "/commit/main"):
			if r.URL.Path != "/api/models/Openworld-lab/teste-GGUF/commit/main" || !auth {
				w.WriteHeader(403)
				return
			}
			for _, l := range strings.Split(strings.TrimSpace(readAll(r.Body)), "\n") {
				var m map[string]any
				json.Unmarshal([]byte(l), &m)
				f.committed = append(f.committed, m)
			}
		default:
			t.Errorf("pedido inesperado %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	})
}

func readAll(r io.Reader) string { b, _ := io.ReadAll(r); return string(b) }

func TestPublish(t *testing.T) {
	for _, chunk := range []int{0, 1000} {
		f := &fakeHub{chunk: chunk, parts: map[int][]byte{}}
		var base string
		srv := httptest.NewServer(f.handler(t, &base))
		base = srv.URL
		HubURL = srv.URL
		dir := t.TempDir()
		data := bytes.Repeat([]byte("open-llms"), 400) // 3600 bytes: 4 partes
		gg := filepath.Join(dir, "teste-q4_0.gguf")
		os.WriteFile(gg, data, 0o644)
		os.WriteFile(filepath.Join(dir, "LICENSE"), []byte("licenca"), 0o644)
		if _, err := CheckAccess("chave"); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckAccess("errada"); err == nil {
			t.Fatal("aceitou chave errada")
		}
		if _, err := CheckAccess("fina"); err == nil || !strings.Contains(err.Error(), "Fine-grained") {
			t.Fatalf("chave fine-grained sem a organizacao: %v", err)
		}
		for i := 0; i < 2; i++ { // a segunda vez o repositorio ja existe
			f.got = nil
			err := Publish(PublishOptions{Token: "chave", Repo: "teste-GGUF", GGUF: gg,
				Extra: []string{filepath.Join(dir, "LICENSE")}, Card: "# cartao"})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(f.got, data) {
				t.Fatalf("chunk %d: chegaram %d bytes", chunk, len(f.got))
			}
		}
		paths := map[string]string{}
		for _, m := range f.committed {
			v, _ := m["value"].(map[string]any)
			if p, ok := v["path"].(string); ok {
				c, _ := v["content"].(string)
				b, _ := base64.StdEncoding.DecodeString(c)
				paths[p] = m["key"].(string) + ":" + string(b)
			}
		}
		if paths["teste-q4_0.gguf"] != "lfsFile:" || paths["README.md"] != "file:# cartao" || paths["LICENSE"] != "file:licenca" {
			t.Errorf("commit: %v", paths)
		}
		srv.Close()
	}
}
