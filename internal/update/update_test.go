package update

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.6.1", "v0.6.0", true},
		{"v0.10.0", "v0.9.9", true},
		{"v1.0.0", "v0.99.99", true},
		{"v0.6.0", "v0.6.0", false},
		{"v0.5.9", "v0.6.0", false},
		{"v0.6.1", "dev", false},
		{"lixo", "v0.1.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// Simula o GitHub: /releases/latest redireciona para a tag, e os arquivos
// ficam em /releases/download/<tag>/.
func fakeGitHub(t *testing.T, tag string, bin []byte, sumOK bool) {
	h := sha256.Sum256(bin)
	s := hex.EncodeToString(h[:])
	if !sumOK {
		s = "00" + s[2:]
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/r/x/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/r/x/releases/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("/r/x/releases/download/"+tag+"/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("abc  outro-arquivo\n" + s + "  " + Asset() + "\n"))
	})
	mux.HandleFunc("/r/x/releases/download/"+tag+"/"+Asset(), func(w http.ResponseWriter, r *http.Request) {
		w.Write(bin)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oldBase, oldRepo := Base, Repo
	Base, Repo = srv.URL, "r/x"
	t.Cleanup(func() { Base, Repo = oldBase, oldRepo })
}

func TestInstall(t *testing.T) {
	bin := []byte("executavel novo")
	fakeGitHub(t, "v9.9.9", bin, true)
	tag, err := Latest()
	if err != nil || tag != "v9.9.9" {
		t.Fatalf("Latest = %q, %v", tag, err)
	}
	exe := filepath.Join(t.TempDir(), "open-llms.exe")
	os.WriteFile(exe, []byte("velho"), 0o755)
	if err := Install(tag, exe, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(bin) {
		t.Fatalf("executavel = %q", got)
	}
	if _, err := os.Stat(exe + ".new"); err == nil {
		t.Error("sobrou o .new")
	}
}

func TestInstallRecusaArquivoErrado(t *testing.T) {
	fakeGitHub(t, "v9.9.9", []byte("adulterado"), false)
	exe := filepath.Join(t.TempDir(), "open-llms.exe")
	os.WriteFile(exe, []byte("velho"), 0o755)
	if err := Install("v9.9.9", exe, nil); err == nil {
		t.Fatal("aceitou arquivo com SHA256 errado")
	}
	if got, _ := os.ReadFile(exe); string(got) != "velho" {
		t.Fatalf("mexeu no executavel: %q", got)
	}
}

func TestApplyIgnoraDev(t *testing.T) {
	if v, err := Apply("dev", nil); v != "" || err != nil {
		t.Fatalf("Apply(dev) = %q, %v", v, err)
	}
}
