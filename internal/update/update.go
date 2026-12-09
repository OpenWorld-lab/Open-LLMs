// Package update mantem o executavel do open-llms na ultima versao publicada
// no GitHub: confere a versao, baixa o executavel do sistema, confere o
// SHA256 e troca o arquivo. A versao nova vale na proxima vez que abrir.
package update

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/fetch"
)

// Repo e o repositorio de onde vem as versoes.
var Repo = "OpenWorld-lab/Open-LLMs"

// Base e o endereco do GitHub (trocado nos testes).
var Base = "https://github.com"

// Disabled diz se a atualizacao automatica esta desligada (OPEN_LLMS_NO_UPDATE=1).
func Disabled() bool { return os.Getenv("OPEN_LLMS_NO_UPDATE") != "" }

// Asset e o nome do executavel deste sistema no release.
func Asset() string {
	n := "open-llms-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return n
}

// Latest devolve a tag da ultima versao (ex.: v0.6.1), lendo o redirecionamento
// de /releases/latest (nao gasta o limite da API do GitHub).
func Latest() (string, error) {
	c := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequest("HEAD", Base+"/"+Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "open-llms")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/tag/")
	if i < 0 {
		return "", fmt.Errorf("resposta inesperada do GitHub (%s)", resp.Status)
	}
	return loc[i+5:], nil
}

// Newer diz se a versao a e mais nova que b (formato vX.Y.Z).
// Versao fora desse formato (ex.: "dev") nunca e mais nova nem mais velha.
func Newer(a, b string) bool {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

// Parse confere se v esta no formato vX.Y.Z.
func Parse(v string) ([3]int, error) {
	p, ok := parse(v)
	if !ok {
		return p, fmt.Errorf("versao %q fora do formato vX.Y.Z", v)
	}
	return p, nil
}

func parse(v string) ([3]int, bool) {
	var p [3]int
	f := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(f) != 3 {
		return p, false
	}
	for i, s := range f {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return p, false
		}
		p[i] = n
	}
	return p, true
}

// Cleanup apaga a copia antiga que fica depois de uma troca no Windows.
func Cleanup() {
	if exe, err := os.Executable(); err == nil {
		os.Remove(exe + ".old")
	}
}

// Apply atualiza o executavel em uso se houver versao mais nova que current.
// Devolve a versao instalada, ou "" se ja estava em dia.
func Apply(current string, prog fetch.Progress) (string, error) {
	if _, ok := parse(current); !ok {
		return "", nil // compilado a mao: nao troca
	}
	latest, err := Latest()
	if err != nil {
		return "", err
	}
	if !Newer(latest, current) {
		return "", nil
	}
	exe, err := Exe()
	if err != nil {
		return "", err
	}
	if err := Install(latest, exe, prog); err != nil {
		return "", err
	}
	return latest, nil
}

// Exe e o caminho real do executavel em uso.
func Exe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Fetch baixa o arquivo name do release tag para dest, conferindo o SHA256.
func Fetch(tag, name, dest string, prog fetch.Progress) error {
	dl := Base + "/" + Repo + "/releases/download/" + tag + "/"
	want, err := sum(dl+"SHA256SUMS.txt", name)
	if err != nil {
		return err
	}
	os.Remove(dest + ".part") // nao retoma um download de outra versao
	if err := fetch.Download(dl+name, dest, prog); err != nil {
		return err
	}
	if got, err := fileSHA(dest); err != nil || got != want {
		os.Remove(dest)
		if err == nil {
			err = fmt.Errorf("o arquivo baixado nao confere (SHA256)")
		}
		return err
	}
	if err := os.Chmod(dest, 0o755); err != nil {
		os.Remove(dest)
		return err
	}
	return nil
}

// Install baixa a versao tag e coloca no lugar de exe.
func Install(tag, exe string, prog fetch.Progress) error {
	tmp := exe + ".new"
	if err := Fetch(tag, Asset(), tmp, prog); err != nil {
		return err
	}
	// No Windows o executavel aberto nao pode ser sobrescrito, mas pode ser renomeado.
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	if runtime.GOOS != "windows" {
		os.Remove(old)
	}
	return nil
}

// ErrMissing: o release nao tem esse arquivo.
var ErrMissing = errors.New("o arquivo nao esta nesta versao")

func sum(url, name string) (string, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "open-llms")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("SHA256SUMS.txt: %s", resp.Status)
	}
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, ErrMissing)
}

func fileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
