// open-llms: baixa e roda IAs no seu PC, so com o processador e a RAM.
package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/convert"
	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/chat"
	"github.com/OpenWorld-lab/Open-LLMs/internal/desktop"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
	"github.com/OpenWorld-lab/Open-LLMs/internal/tui"
	"github.com/OpenWorld-lab/Open-LLMs/internal/ui"
	"github.com/OpenWorld-lab/Open-LLMs/internal/update"
	"golang.org/x/term"
)

var version = "dev"

const usage = `Open-LLMs: IAs no seu PC, so com o processador e a RAM.

  open-llms                 abre a interface no terminal (lateral com as IAs + chat)
  open-llms app             abre o app de janela: chat, agente que programa, terminal,
                            caderno Python, navegador e arquivos
  open-llms api [--porta N] servidor local no formato da API de chat (/v1), com
                            todas as IAs do catalogo; padrao http://127.0.0.1:11435/v1
  open-llms list            lista os modelos e mostra quais cabem neste PC
  open-llms pull <id>       so baixa o modelo (e o llama.cpp)
  open-llms run <id>        baixa (se precisar) e abre o chat
  open-llms serve <id>      interface web e API em http://localhost:8080
  open-llms motor <id>      chat no motor proprio do Open-LLMs (experimental)
  open-llms info            mostra o que foi detectado neste PC
  open-llms converter <usuario/modelo> [q4_0|q4_k|q8_0|f16]
                            baixa um modelo do Hugging Face e converte para o
                            Open-LLMs (Qwen3, Qwen2.5, DeepSeek-R1 Distill, Llama 3);
                            aceita tambem uma pasta com config.json e .safetensors;
                            com --publicar (so a equipe), sobe para a Openworld-lab
                            e coloca na lista de IAs de todo mundo
  open-llms hf-login        so a equipe: guarda a chave do Hugging Face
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
	catalog.LoadRemote(app.R.Home)
	catalog.LoadLocal(app.R.ModelDir())
	args := os.Args[1:]
	// aberto com dois cliques: pergunta se quer o app de janela (o padrao,
	// para quem nao usa terminal) ou a interface no terminal
	clicked := len(args) == 0 && (sys.OpenedByClick() || os.Getenv("OPEN_LLMS_CLIQUE") == "1") // a variavel e para os testes
	if clicked && askTerminal() {
		clicked = false
	}
	if clicked {
		args = []string{"app"}
		failHook = func() {
			fmt.Println("\nAperte Enter para fechar.")
			fmt.Scanln()
		}
	}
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
			fail(fmt.Errorf("falta o modelo: open-llms converter usuario/modelo [q4_0|q4_k|q8_0|f16]"))
		}
		q, pub, js := "q4_0", false, false
		for _, a := range args[2:] {
			switch a = strings.ToLower(a); a {
			case "--publicar", "-p", "--publish":
				pub = true
			case "--json":
				js = true // o app de janela le o progresso linha por linha
			default:
				q = a
			}
		}
		rep := &convReport{js: js}
		if err := runConvert(app.R.Home, app.R.ModelDir(), args[1], q, pub, rep); err != nil {
			if js {
				rep.emit(map[string]any{"erro": strings.TrimSpace(err.Error())})
				os.Exit(1)
			}
			fail(err)
		}
	case "app":
		exe := desktop.Find(app.R.Home, version)
		if exe == "" {
			fmt.Println("Baixando o app do Open-LLMs (so na primeira vez)...")
			var err error
			if exe, err = desktop.Install(app.R.Home, version, ui.ProgressBar("app   ")); err != nil {
				fail(err)
			}
			fmt.Println()
		}
		if err := desktop.Start(exe); err != nil {
			fail(err)
		}
	case "api":
		if err := runAPI(app.R, app.Info, args[1:]); err != nil {
			fail(err)
		}
	case "hf-login":
		if err := hfLogin(); err != nil {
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
				err = chat.Run(app.R.ModelPath(m), chat.Options{Ctx: runner.ContextSize(app.R.ModelPath(m), app.Info.RAMGB, 2), Accent: ui.Accent, Dim: ui.Dim})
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

// failHook roda antes de sair com erro (aberto com dois cliques, segura a
// janela para a pessoa conseguir ler o que aconteceu).
var failHook = func() {}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "open-llms: "+strings.TrimSpace(err.Error()))
	failHook()
	os.Exit(1)
}

// convReport mostra o progresso da conversao: barras no terminal ou, com
// --json, uma linha JSON por evento para o app de janela.
type convReport struct {
	js   bool
	last time.Time
}

func (r *convReport) emit(m map[string]any) {
	b, _ := json.Marshal(m)
	fmt.Println(string(b))
}

// step conta uma etapa ("conferindo", "baixando", "convertendo").
func (r *convReport) step(etapa, text string) {
	if r.js {
		r.emit(map[string]any{"etapa": etapa})
		return
	}
	fmt.Println(text)
}

// progress manda o andamento sem inundar o app (no maximo 8 por segundo).
func (r *convReport) progress(etapa string, done, total int64) {
	if done < total && time.Since(r.last) < 125*time.Millisecond {
		return
	}
	r.last = time.Now()
	r.emit(map[string]any{"etapa": etapa, "feito": done, "total": total})
}

// runConvert baixa (se for um repositorio) e converte um modelo do Hugging Face.
func runConvert(home, modelDir, src, q string, pub bool, rep *convReport) error {
	if q != "q4_0" && q != "q4_k" && q != "q8_0" && q != "f16" {
		return fmt.Errorf("compressao %q desconhecida: use q4_0, q4_k, q8_0 ou f16", q)
	}
	if pub { // confere a chave antes de baixar e converter
		user, err := convert.CheckAccess(convert.Token())
		if err != nil {
			return err
		}
		fmt.Println("Vai publicar como " + user + " na " + convert.HubOrg + ".")
	}
	dir, name, cleanup, srcRepo := src, filepath.Base(filepath.Clean(src)), false, ""
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		if strings.Count(src, "/") != 1 {
			return fmt.Errorf("use usuario/modelo (como Qwen/Qwen2.5-1.5B-Instruct) ou uma pasta")
		}
		src = strings.TrimPrefix(strings.TrimPrefix(src, "https://huggingface.co/"), "hf.co/")
		rep.step("conferindo", "Conferindo "+src+" no Hugging Face...")
		files, err := convert.HubFiles(src)
		if err != nil {
			return err
		}
		var total int64
		for _, f := range files {
			total += f.Size
		}
		dir = filepath.Join(home, "hf", strings.ReplaceAll(src, "/", "__"))
		name = src[strings.Index(src, "/")+1:]
		if rep.js {
			// soma o que ja estava baixado (de uma tentativa anterior) e cada arquivo
			var base int64
			for _, f := range files {
				if st, err := os.Stat(filepath.Join(dir, f.Name)); err == nil && st.Size() == f.Size {
					base += f.Size
				}
			}
			rep.progress("baixando", base, total)
			err = convert.Download(src, files, dir, func(n string) func(int64, int64) {
				var size int64
				for _, f := range files {
					if f.Name == n {
						size = f.Size
					}
				}
				start := base
				base += size
				return func(d, _ int64) { rep.progress("baixando", start+d, total) }
			})
		} else {
			fmt.Printf("Baixando %d arquivos (%.1f GB)...\n", len(files), float64(total)/(1<<30))
			err = convert.Download(src, files, dir, func(n string) func(int64, int64) {
				fmt.Println()
				return ui.ProgressBar(n)
			})
			fmt.Println()
		}
		if err != nil {
			return err
		}
		cleanup = true
		srcRepo = src
	}
	id := strings.ToLower(name) + "-" + q
	out := filepath.Join(modelDir, catalog.LocalDir, id+".gguf")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	rep.step("convertendo", "Convertendo para "+strings.ToUpper(q)+"...")
	prog := func(d, t int) { fmt.Printf("\n  %d de %d tensores", d, t) }
	if rep.js {
		prog = func(d, t int) { rep.progress("convertendo", int64(d), int64(t)) }
	}
	err := convert.Convert(convert.Options{Dir: dir, Out: out, Type: q, Name: name, Progress: prog})
	if !rep.js {
		fmt.Println()
	}
	if err != nil {
		return err
	}
	if pub {
		if err := publish(out, dir, name, id, q, srcRepo); err != nil {
			return err
		}
	}
	if cleanup {
		os.RemoveAll(dir) // os originais ocupam muito espaco
	}
	st, _ := os.Stat(out)
	if rep.js {
		rep.emit(map[string]any{"pronto": true, "id": id, "arquivo": filepath.Base(out), "gb": float64(st.Size()) / (1 << 30)})
		return nil
	}
	fmt.Printf("Pronto: %s (%.1f GB).\nAbra o open-llms e escolha em Ctrl+P > %s, ou rode: open-llms run %s\n",
		filepath.Base(out), float64(st.Size())/(1<<30), catalog.LocalFamily, id)
	return nil
}

// publish sobe a IA convertida para a Openworld-lab e coloca ela na lista.
func publish(out, dir, name, id, q, srcRepo string) error {
	st, err := os.Stat(out)
	if err != nil {
		return err
	}
	repo := name + "-GGUF"
	license := ""
	if srcRepo != "" {
		license = convert.SourceInfo(srcRepo)
	}
	var extra []string
	for _, l := range []string{"LICENSE", "LICENSE.txt", "LICENSE.md"} {
		if _, err := os.Stat(filepath.Join(dir, l)); err == nil {
			extra = append(extra, filepath.Join(dir, l))
		}
	}
	card := "---\n"
	if license != "" {
		card += "license: " + license + "\n"
	}
	if srcRepo != "" {
		card += "base_model: " + srcRepo + "\n"
	}
	card += "tags:\n- gguf\n- open-llms\n---\n\n# " + name + " (GGUF)\n\n"
	if srcRepo != "" {
		card += "Conversão de [" + srcRepo + "](https://huggingface.co/" + srcRepo + ") para GGUF, "
	} else {
		card += "Conversão para GGUF, "
	}
	card += "feita com o conversor do [Open-LLMs](https://github.com/OpenWorld-lab/Open-LLMs). " +
		"Os pesos são os do modelo original; a licença e os créditos são os dele.\n\n" +
		"Para usar: instale o Open-LLMs e escolha a IA no seletor (Ctrl+P), no grupo " + catalog.RemoteFamily + ".\n"
	err = convert.Publish(convert.PublishOptions{
		Token: convert.Token(), Repo: repo, GGUF: out, Extra: extra, Card: card,
		Progress: ui.ProgressBar(filepath.Base(out)),
		Log:      func(s string) { fmt.Println(s) },
	})
	fmt.Println()
	if err != nil {
		return err
	}
	fmt.Println("No ar: https://huggingface.co/" + convert.HubOrg + "/" + repo)
	e := catalog.Entry{
		ID: id, Label: name + " (" + strings.ToUpper(q) + ")", Repo: convert.HubOrg + "/" + repo,
		File: filepath.Base(out), SizeGB: math.Round(float64(st.Size())/(1<<30)*10) / 10,
		Strong: "Convertida pela comunidade a partir de " + cmp.Or(srcRepo, name) + ".", OwnMotor: catalog.MotorFile(out),
	}
	if err := catalog.AddToGitHub(e); err != nil {
		b, _ := json.MarshalIndent(e, "    ", "  ")
		fmt.Printf("Nao consegui colocar na lista sozinho (%v).\nAbra %s e acrescente dentro de \"modelos\":\n    %s\n",
			err, catalog.EditURL, b)
		return nil
	}
	fmt.Println("Pronto: " + e.Label + " já aparece em Ctrl+P > " + catalog.RemoteFamily + " para todo mundo.")
	return nil
}

// hfLogin guarda a chave do Hugging Face no lugar padrao.
func hfLogin() error {
	fmt.Println("Crie uma chave com permissao de escrita em https://huggingface.co/settings/tokens")
	fmt.Print("e cole aqui (ela nao aparece na tela): ")
	var t string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, _ := term.ReadPassword(int(os.Stdin.Fd()))
		t = string(b)
		fmt.Println()
	} else {
		fmt.Scanln(&t)
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return fmt.Errorf("nenhuma chave colada")
	}
	user, err := convert.CheckAccess(t)
	if user == "" {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(convert.TokenPath()), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(convert.TokenPath(), []byte(t), 0o600); err != nil {
		return err
	}
	fmt.Println("Chave de " + user + " guardada.")
	if err != nil {
		fmt.Println("Aviso: " + err.Error())
	}
	return nil
}

// askTerminal pergunta, quando o programa foi aberto com dois cliques, se a
// pessoa quer a interface no terminal. Enter (ou nada em 10 segundos) abre o
// app de janela.
func askTerminal() bool {
	fmt.Println("Open-LLMs")
	fmt.Println()
	fmt.Println("  1  App de janela (padrao)")
	fmt.Println("  2  Aqui no terminal")
	fmt.Println()
	fmt.Print("Escolha e aperte Enter: ")
	ans := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans <- strings.TrimSpace(s)
	}()
	select {
	case s := <-ans:
		return s == "2"
	case <-time.After(10 * time.Second):
		fmt.Println()
		return false
	}
}
