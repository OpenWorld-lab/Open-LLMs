// Package runner instala o llama.cpp e roda os modelos com ele, so na CPU.
package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/fetch"
)

// Versao do llama.cpp fixada: todo mundo roda o mesmo binario.
const LlamaTag = "b13081"

type Runner struct{ Home string }

func (r Runner) BinDir() string   { return filepath.Join(r.Home, "bin", LlamaTag) }
func (r Runner) ModelDir() string { return filepath.Join(r.Home, "models") }

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func (r Runner) ModelPath(m catalog.Model) string { return filepath.Join(r.ModelDir(), m.File) }

func (r Runner) HasModel(m catalog.Model) bool {
	_, err := os.Stat(r.ModelPath(m))
	return err == nil
}

func (r Runner) HasEngine() bool {
	_, err := os.Stat(filepath.Join(r.BinDir(), exe("llama-server")))
	return err == nil
}

func asset() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "windows/amd64":
		return "win-cpu-x64.zip", nil
	case "windows/arm64":
		return "win-cpu-arm64.zip", nil
	case "linux/amd64":
		return "ubuntu-x64.tar.gz", nil
	case "linux/arm64":
		return "ubuntu-arm64.tar.gz", nil
	case "darwin/arm64":
		return "macos-arm64.tar.gz", nil
	case "darwin/amd64":
		return "macos-x64.tar.gz", nil
	}
	return "", fmt.Errorf("sistema %s/%s ainda nao suportado", runtime.GOOS, runtime.GOARCH)
}

// InstallEngine baixa e extrai o llama.cpp, se ainda nao estiver instalado.
func (r Runner) InstallEngine(prog fetch.Progress) error {
	return r.InstallEngineCtx(context.Background(), prog)
}

// InstallEngineCtx e o InstallEngine que da para cancelar.
func (r Runner) InstallEngineCtx(ctx context.Context, prog fetch.Progress) error {
	if r.HasEngine() {
		return nil
	}
	a, err := asset()
	if err != nil {
		return err
	}
	name := fmt.Sprintf("llama-%s-bin-%s", LlamaTag, a)
	url := fmt.Sprintf("https://github.com/ggml-org/llama.cpp/releases/download/%s/%s", LlamaTag, name)
	pkg := filepath.Join(r.Home, name)
	if err := fetch.DownloadCtx(ctx, url, pkg, prog); err != nil {
		return err
	}
	defer os.Remove(pkg)
	return fetch.ExtractBinaries(pkg, r.BinDir(), exe("llama-server"))
}

// InstallModel baixa o GGUF do modelo, se ainda nao estiver baixado.
func (r Runner) InstallModel(m catalog.Model, prog fetch.Progress) error {
	return r.InstallModelCtx(context.Background(), m, prog)
}

// InstallModelCtx e o InstallModel que da para cancelar.
func (r Runner) InstallModelCtx(ctx context.Context, m catalog.Model, prog fetch.Progress) error {
	if r.HasModel(m) {
		return nil
	}
	if m.Local {
		return fmt.Errorf("o arquivo de %s sumiu; converta de novo com open-llms converter", m.Label)
	}
	url := fmt.Sprintf("https://huggingface.co/%s/resolve/main/%s", m.Repo, m.File)
	return fetch.DownloadCtx(ctx, url, r.ModelPath(m), prog)
}

func (r Runner) args(m catalog.Model, ramGB float64) []string {
	return []string{"-m", r.ModelPath(m), "-c", fmt.Sprint(r.CtxFor(m, ramGB)), "-ngl", "0", "--jinja"}
}

func run(path string, args []string) error {
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// Chat abre o chat do llama.cpp no proprio terminal.
func (r Runner) Chat(m catalog.Model, ramGB float64) error {
	return run(filepath.Join(r.BinDir(), exe("llama-cli")), r.args(m, ramGB))
}

// ServerCommand monta o llama-server (sem iniciar), para rodar em segundo plano.
func (r Runner) ServerCommand(m catalog.Model, ramGB float64, port int) *exec.Cmd {
	a := append(r.args(m, ramGB), "--host", "127.0.0.1", "--port", fmt.Sprint(port))
	return exec.Command(filepath.Join(r.BinDir(), exe("llama-server")), a...)
}

// Serve sobe a interface web + API compativel com OpenAI.
func (r Runner) Serve(m catalog.Model, ramGB float64, port int) error {
	a := append(r.args(m, ramGB), "--host", "127.0.0.1", "--port", fmt.Sprint(port))
	return run(filepath.Join(r.BinDir(), exe("llama-server")), a)
}
