// open-llms: baixa e roda IAs no seu PC, so com o processador e a RAM.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/OpenWorld-lab/Open-LLMs/convert"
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
  open-llms converter <usuario/modelo> [q4_0|q8_0|f16]
                            baixa um modelo do Hugging Face e converte para o
                            Open-LLMs (Qwen3, Qwen2.5, DeepSeek-R1 Distill, Llama 3);
                            aceita tambem uma pasta com config.json e .safetensors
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
	catalog.LoadLocal(app.R.ModelDir())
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
	case "converter", "convert":
		if len(args) < 2 {
			fail(fmt.Errorf("falta o modelo: open-llms converter usuario/modelo [q4_0|q8_0|f16]"))
		}
		q := "q4_0"
		if len(args) > 2 {
			q = strings.ToLower(args[2])
		}
		if err := runConvert(app.R.Home, app.R.ModelDir(), args[1], q); err != nil {
			fail(err)
		}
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

// runConvert baixa (se for um repositorio) e converte um modelo do Hugging Face.
func runConvert(home, modelDir, src, q string) error {
	dir, name, cleanup := src, filepath.Base(filepath.Clean(src)), false
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		if strings.Count(src, "/") != 1 {
			return fmt.Errorf("use usuario/modelo (como Qwen/Qwen2.5-1.5B-Instruct) ou uma pasta")
		}
		src = strings.TrimPrefix(strings.TrimPrefix(src, "https://huggingface.co/"), "hf.co/")
		fmt.Println("Conferindo " + src + " no Hugging Face...")
		files, err := convert.HubFiles(src)
		if err != nil {
			return err
		}
		var total int64
		for _, f := range files {
			total += f.Size
		}
		fmt.Printf("Baixando %d arquivos (%.1f GB)...\n", len(files), float64(total)/(1<<30))
		dir = filepath.Join(home, "hf", strings.ReplaceAll(src, "/", "__"))
		name = src[strings.Index(src, "/")+1:]
		err = convert.Download(src, files, dir, func(n string) func(int64, int64) {
			fmt.Println()
			return ui.ProgressBar(n)
		})
		fmt.Println()
		if err != nil {
			return err
		}
		cleanup = true
	}
	id := strings.ToLower(name) + "-" + q
	out := filepath.Join(modelDir, catalog.LocalDir, id+".gguf")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	fmt.Println("Convertendo para " + strings.ToUpper(q) + "...")
	err := convert.Convert(convert.Options{Dir: dir, Out: out, Type: q, Name: name,
		Progress: func(d, t int) { fmt.Printf("\n  %d de %d tensores", d, t) }})
	fmt.Println()
	if err != nil {
		return err
	}
	if cleanup {
		os.RemoveAll(dir) // os originais ocupam muito espaco
	}
	st, _ := os.Stat(out)
	fmt.Printf("Pronto: %s (%.1f GB).\nAbra o open-llms e escolha em Ctrl+P > %s, ou rode: open-llms run %s\n",
		filepath.Base(out), float64(st.Size())/(1<<30), catalog.LocalFamily, id)
	return nil
}
