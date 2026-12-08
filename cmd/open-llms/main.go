// open-llms: baixa e roda IAs no seu PC, so com o processador e a RAM.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/chat"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
	"github.com/OpenWorld-lab/Open-LLMs/internal/tui"
	"github.com/OpenWorld-lab/Open-LLMs/internal/ui"
	"github.com/OpenWorld-lab/Open-LLMs/internal/update"
)

var version = "dev"

const usage = `Open-LLMs: IAs no seu PC, so com o processador e a RAM.

  open-llms                 abre a interface (lateral com as IAs + chat)
  open-llms list            lista os modelos e mostra quais cabem neste PC
  open-llms pull <id>       so baixa o modelo (e o llama.cpp)
  open-llms run <id>        baixa (se precisar) e abre o chat
  open-llms serve <id>      interface web e API em http://localhost:8080
  open-llms motor <id>      chat no motor proprio do Open-LLMs (experimental)
  open-llms info            mostra o que foi detectado neste PC
  open-llms atualizar       instala a ultima versao do Open-LLMs agora

Os arquivos ficam em %s (mude com OPEN_LLMS_HOME).
O Open-LLMs se atualiza sozinho ao abrir; para desligar, OPEN_LLMS_NO_UPDATE=1.
`

func main() {
	ui.Prepare()
	update.Cleanup()
	home := sys.Home()
	os.MkdirAll(home, 0o755)
	app := struct {
		R    runner.Runner
		Info sys.Info
	}{runner.Runner{Home: home}, sys.Detect(home)}
	args := os.Args[1:]
	if len(args) == 0 {
		if err := tui.Run(app.R, app.Info, version); err != nil {
			fail(err)
		}
		return
	}
	switch args[0] {
	case "list":
		fmt.Printf("RAM deste PC: %.1f GB\n\n", app.Info.RAMGB)
		for _, m := range catalog.Models {
			fit := "cabe"
			if app.Info.RAMGB < float64(m.MinRAM())-0.5 {
				fit = fmt.Sprintf("precisa de %d GB", m.MinRAM())
			}
			have := " "
			if app.R.HasModel(m) {
				have = "*"
			}
			fmt.Printf("%s %-16s %-30s %5.1f GB   %s\n", have, m.ID, m.Label, m.SizeGB, fit)
		}
		fmt.Println("\n* ja baixado")
	case "info":
		i := app.Info
		fmt.Printf("CPU: %s (%d threads)\nRAM: %.1f GB\nDisco livre: %.1f GB\nSistema: %s/%s\nPasta: %s\n", i.CPU, i.Threads, i.RAMGB, i.FreeGB, i.OS, i.Arch, home)
	case "atualizar", "update":
		if _, err := update.Parse(version); err != nil {
			fail(fmt.Errorf("esta copia foi compilada a mao (%s); baixe pelo instalador do README", version))
		}
		fmt.Println("Versao atual: " + version)
		v, err := update.Apply(version, ui.ProgressBar("open-llms"))
		fmt.Println()
		if err != nil {
			fail(err)
		}
		if v == "" {
			fmt.Println("Ja esta na ultima versao.")
		} else {
			fmt.Println("Pronto: agora e a " + v + ".")
		}
	case "run", "serve", "motor", "pull":
		if !update.Disabled() {
			go update.Apply(version, nil) // a versao nova vale na proxima vez
		}
		if len(args) < 2 {
			fail(fmt.Errorf("falta o id do modelo (veja: open-llms list)"))
		}
		m, ok := catalog.ByID(args[1])
		if !ok {
			fail(fmt.Errorf("modelo %q nao existe (veja: open-llms list)", args[1]))
		}
		if args[0] == "motor" && !m.OwnMotor {
			fail(fmt.Errorf("%s ainda nao roda no motor proprio; use: open-llms run %s", m.Label, m.ID))
		}
		var err error
		if args[0] == "motor" {
			if err = app.R.InstallModel(m, ui.ProgressBar("modelo")); err == nil {
				err = chat.Run(app.R.ModelPath(m), chat.Options{Ctx: 4096, Accent: ui.Accent, Dim: ui.Dim})
			}
		} else {
			if err = app.R.InstallEngine(ui.ProgressBar("motor ")); err == nil {
				err = app.R.InstallModel(m, ui.ProgressBar("modelo"))
			}
			fmt.Println()
			if err == nil && args[0] == "pull" {
				fmt.Println(m.Label + " pronto em " + app.R.ModelPath(m))
			} else if err == nil && args[0] == "run" {
				err = app.R.Chat(m, app.Info.RAMGB)
			} else if err == nil {
				fmt.Println("Abra http://localhost:8080 no navegador (Ctrl+C para parar).")
				err = app.R.Serve(m, app.Info.RAMGB, 8080)
			}
		}
		if err != nil {
			fail(err)
		}
	case "version", "--version", "-v", "versao":
		fmt.Println("open-llms " + version)
	case "-h", "--help", "help", "ajuda":
		fmt.Printf(usage, home)
	default:
		fmt.Printf(usage, home)
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "open-llms: "+strings.TrimSpace(err.Error()))
	os.Exit(1)
}
