package ui

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/chat"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

type App struct {
	R    runner.Runner
	Info sys.Info
}

func gb(x float64) string { return strings.Replace(fmt.Sprintf("%.1f", x), ".", ",", 1) }

// fit diz se o modelo cabe na RAM deste PC.
func (a *App) fit(m catalog.Model) (string, rgb) {
	switch {
	case a.Info.RAMGB >= float64(m.MinRAM())-0.5:
		return "cabe", cSuccess
	case a.Info.RAMGB >= m.SizeGB+2:
		return "apertado", cWarning
	default:
		return "nao cabe", cDanger
	}
}

func (a *App) header() []string {
	i := a.Info
	return []string{
		"",
		"  " + bold(gradient("◯ Open-LLMs")) + "  " + Dim("IAs no seu PC, so com o processador e a RAM"),
		"  " + cText2.fg(fmt.Sprintf("%s · %d threads · %s GB de RAM · %s GB livres no disco", cut(i.CPU, 40), i.Threads, gb(i.RAMGB), gb(i.FreeGB))),
		"",
	}
}

// Run mostra o menu principal ate a pessoa sair.
func (a *App) Run() error {
	cur := 0
	for {
		sc, err := enterScreen()
		if err != nil {
			return err
		}
		choice := -1
		for choice < 0 {
			a.drawList(cur)
			k, _ := readKey()
			switch k {
			case keyUp:
				cur = (cur - 1 + len(catalog.Models)) % len(catalog.Models)
			case keyDown:
				cur = (cur + 1) % len(catalog.Models)
			case keyEnter:
				choice = cur
			case keyQuit, keyBack:
				sc.leave()
				return nil
			}
		}
		act := a.modelScreen(catalog.Models[choice])
		sc.leave()
		if act == "" {
			continue
		}
		a.do(catalog.Models[choice], act)
	}
}

func (a *App) drawList(cur int) {
	w := width()
	lines := a.header()
	lines = append(lines, "  "+Dim(pad("MODELO", 30)+pad("TAMANHO", 10)+pad("NESTE PC", 12)+"PONTO FORTE"))
	fam := ""
	rows := []string{}
	selRow := 0
	for i, m := range catalog.Models {
		if m.Family != fam {
			fam = m.Family
			rows = append(rows, "", "  "+Dim(bold(strings.ToUpper(fam))))
		}
		status, col := a.fit(m)
		mark := "  "
		if a.R.HasModel(m) {
			mark = cSuccess.fg("✓ ")
		}
		name := pad(mark+cut(m.Label, 26), 30)
		strong := cut(m.Strong, w-58)
		line := name + pad(cText2.fg(gb(m.SizeGB)+" GB"), 10) + pad(col.fg("● "+status), 12) + cText3.fg(strong)
		if i == cur {
			selRow = len(rows)
			line = gradient("▌") + " " + cActive.bgCode() + pad(cText.fg(bold(stripTo(line))), w-4) + "\x1b[49m"
		} else {
			line = "  " + cText.fg(line)
		}
		rows = append(rows, line)
	}
	// rolagem simples se a lista nao couber
	avail := height() - len(lines) - 3
	start := 0
	if len(rows) > avail && avail > 0 {
		start = min(max(0, selRow-avail/2), len(rows)-avail)
		rows = rows[start : start+avail]
	}
	lines = append(lines, rows...)
	lines = append(lines, "", "  "+Dim("↑↓ escolher · Enter abrir · Q sair · ✓ ja baixado"))
	draw(lines)
}

// stripTo devolve a linha sem mudar (os estilos internos continuam).
func stripTo(s string) string { return s }

var actionsBase = []struct{ id, label string }{
	{"chat", "Conversar no terminal"},
	{"serve", "Abrir no navegador (interface web e API)"},
}

func (a *App) actions(m catalog.Model) []struct{ id, label string } {
	acts := append([]struct{ id, label string }{}, actionsBase...)
	if m.OwnMotor {
		acts = append(acts, struct{ id, label string }{"motor", "Conversar no motor Open-LLMs (experimental)"})
	}
	if a.R.HasModel(m) {
		acts = append(acts, struct{ id, label string }{"delete", fmt.Sprintf("Apagar o modelo do disco (libera %s GB)", gb(m.SizeGB))})
	}
	return append(acts, struct{ id, label string }{"", "Voltar"})
}

func (a *App) modelScreen(m catalog.Model) string {
	acts := a.actions(m)
	cur := 0
	for {
		status, col := a.fit(m)
		lines := a.header()
		lines = append(lines,
			"  "+bold(cText.fg(m.Label))+"  "+Dim(m.Family),
			"  "+cText2.fg(m.Strong),
			"",
			"  "+Dim("Download   ")+cText.fg(gb(m.SizeGB)+" GB")+Dim("    RAM recomendada   ")+cText.fg(fmt.Sprintf("%d GB", m.MinRAM()))+Dim("    Neste PC   ")+col.fg("● "+status),
			"  "+Dim("Origem     ")+cText2.fg("huggingface.co/"+m.Repo),
			"  "+Dim("Projeto    ")+cText2.fg("github.com/OpenWorld-lab/"+m.Home),
		)
		if a.R.HasModel(m) {
			lines = append(lines, "  "+cSuccess.fg("✓ Ja baixado: abre na hora."))
		} else {
			lines = append(lines, "  "+Dim("Na primeira vez, baixa o modelo. Se a internet cair, continua de onde parou."))
		}
		if status == "nao cabe" {
			lines = append(lines, "  "+cDanger.fg("Este PC tem pouca RAM para ele: vai rodar lendo do disco, bem devagar. Prefira um menor."))
		}
		lines = append(lines, "")
		for i, ac := range acts {
			if i == cur {
				lines = append(lines, gradient("▌")+" "+cActive.bgCode()+pad(" "+cText.fg(bold(ac.label))+" ", 50)+"\x1b[49m")
			} else {
				lines = append(lines, "   "+cText2.fg(ac.label))
			}
		}
		lines = append(lines, "", "  "+Dim("↑↓ escolher · Enter confirmar · Esc voltar"))
		draw(lines)
		k, _ := readKey()
		switch k {
		case keyUp:
			cur = (cur - 1 + len(acts)) % len(acts)
		case keyDown:
			cur = (cur + 1) % len(acts)
		case keyEnter:
			return acts[cur].id
		case keyBack, keyQuit:
			return ""
		}
	}
}

// ProgressBar desenha "  [████░░░░] 45%  3,1 / 7,0 GB  28 MB/s".
func ProgressBar(label string) func(done, total int64) {
	start := time.Now()
	return func(done, total int64) {
		const n = 30
		frac := 0.0
		if total > 0 {
			frac = float64(done) / float64(total)
		}
		filled := int(frac * n)
		var bar strings.Builder
		for i := 0; i < n; i++ {
			if i < filled {
				bar.WriteString(lerp(gFrom, gTo, float64(i)/n).fg("█"))
			} else {
				bar.WriteString(cActive.fg("░"))
			}
		}
		speed := float64(done) / time.Since(start).Seconds() / (1 << 20)
		tot := "?"
		if total > 0 {
			tot = gb(float64(total) / (1 << 30))
		}
		fmt.Printf("\r  %s %s %s  %s %s  %s   ", Dim(label), bar.String(), cText.fg(fmt.Sprintf("%3.0f%%", frac*100)),
			cText2.fg(gb(float64(done)/(1<<30))+" / "+tot+" GB"), "", Dim(fmt.Sprintf("%.0f MB/s", speed)))
	}
}

func (a *App) install(m catalog.Model) error {
	if !a.R.HasEngine() {
		fmt.Println("  " + cText.fg("Instalando o llama.cpp "+runner.LlamaTag+" (so CPU)..."))
		if err := a.R.InstallEngine(ProgressBar("motor ")); err != nil {
			return err
		}
		fmt.Println()
	}
	if !a.R.HasModel(m) {
		fmt.Println("  " + cText.fg("Baixando "+m.Label+"..."))
		if err := a.R.InstallModel(m, ProgressBar("modelo")); err != nil {
			return err
		}
		fmt.Println()
	}
	return nil
}

func pause() {
	fmt.Print("\n  " + Dim("Enter para voltar ao menu..."))
	bufio.NewReader(os.Stdin).ReadString('\n')
}

func (a *App) do(m catalog.Model, act string) {
	fmt.Print("\x1b[H\x1b[2J")
	for _, l := range a.header() {
		fmt.Println(l)
	}
	var err error
	switch act {
	case "chat", "serve", "motor":
		if act == "motor" {
			if !a.R.HasModel(m) {
				err = a.R.InstallModel(m, ProgressBar("modelo"))
				fmt.Println()
			}
		} else {
			err = a.install(m)
		}
		if err != nil {
			break
		}
		switch act {
		case "chat":
			fmt.Println("  " + cText.fg("Abrindo "+m.Label+". Digite /exit para voltar ao menu.") + "\n")
			err = a.R.Chat(m, a.Info.RAMGB)
		case "serve":
			fmt.Println("  " + cText.fg("Abra ") + Accent("http://localhost:8080") + cText.fg(" no navegador. Ctrl+C para parar.") + "\n")
			err = a.R.Serve(m, a.Info.RAMGB, 8080)
		case "motor":
			err = chat.Run(a.R.ModelPath(m), chat.Options{Ctx: 4096, Out: os.Stdout, Accent: Accent, Dim: Dim})
		}
	case "delete":
		fmt.Print("  " + cText.fg("Apagar "+m.File+" ("+gb(m.SizeGB)+" GB)? Digite s para confirmar: "))
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(strings.ToLower(ans)) == "s" {
			if err = os.Remove(a.R.ModelPath(m)); err == nil {
				fmt.Println("  " + cSuccess.fg("Apagado."))
			}
		} else {
			fmt.Println("  " + Dim("Nada foi apagado."))
		}
	}
	if err != nil {
		fmt.Println("\n  " + cDanger.fg("Nao deu certo: "+err.Error()))
	}
	pause()
}
