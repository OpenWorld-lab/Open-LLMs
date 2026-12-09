// Package desktop abre o app de janela do Open-LLMs. O app e um programa a
// parte (feito em Rust); este pacote acha ele ao lado do open-llms ou baixa
// a versao igual a deste open-llms, e abre.
package desktop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/OpenWorld-lab/Open-LLMs/internal/fetch"
	"github.com/OpenWorld-lab/Open-LLMs/internal/update"
)

// Asset e o nome do app deste sistema no release.
func Asset() string {
	n := "open-llms-app-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return n
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "open-llms-app.exe"
	}
	return "open-llms-app"
}

// Find devolve o app: ao lado do open-llms (quem compilou junto) ou na pasta
// da versao em home/app/<versao>. Vazio se ainda nao foi baixado.
func Find(home, version string) string {
	if self, err := update.Exe(); err == nil {
		if p := filepath.Join(filepath.Dir(self), exeName()); exists(p) {
			return p
		}
	}
	if p := filepath.Join(home, "app", version, exeName()); exists(p) {
		return p
	}
	return ""
}

// Install baixa o app da versao (as outras versoes baixadas saem).
func Install(home, version string, prog fetch.Progress) (string, error) {
	tag := version
	if _, err := update.Parse(tag); err != nil { // compilado a mao: usa a ultima
		if tag, err = update.Latest(); err != nil {
			return "", fmt.Errorf("nao consegui ver a ultima versao: %w", err)
		}
	}
	dir := filepath.Join(home, "app", tag)
	dest := filepath.Join(dir, exeName())
	if exists(dest) {
		return dest, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := update.Fetch(tag, Asset(), dest, prog); err != nil {
		if errors.Is(err, update.ErrMissing) {
			return "", fmt.Errorf("a versao %s ainda nao tem o app de janela para %s/%s; use a interface do terminal (open-llms) ou tente de novo depois de atualizar (open-llms atualizar)", tag, runtime.GOOS, runtime.GOARCH)
		}
		return "", fmt.Errorf("nao consegui baixar o app: %w", err)
	}
	old, _ := filepath.Glob(filepath.Join(home, "app", "*"))
	for _, d := range old {
		if d != dir {
			os.RemoveAll(d)
		}
	}
	return dest, nil
}

// Start abre o app e volta na hora. O app recebe o caminho deste open-llms,
// que ele usa para ligar o servidor das IAs.
func Start(app string) error {
	self, err := update.Exe()
	if err != nil {
		return err
	}
	cmd := exec.Command(app)
	cmd.Env = append(os.Environ(), "OPEN_LLMS_EXE="+self)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func exists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
