package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
)

const inputH = 3

// layout recalcula os tamanhos quando a janela muda.
func (m *Model) layout() {
	m.side = 36
	if m.w < 100 {
		m.side = 30
	}
	mainW := m.w - m.side
	m.ta.SetWidth(mainW - 4)
	m.vp.Width = mainW - 4
	m.vp.Height = max(3, m.h-1-(inputH+2)-2)
	m.bar.Width = min(50, mainW-10)
	if m.mdW != m.vp.Width {
		m.mdW = m.vp.Width
		m.md, _ = glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(m.vp.Width-2))
		for i := range m.msgs {
			if !m.msgs[i].user && m.msgs[i].rendered != "" {
				m.msgs[i].rendered = m.markdown(m.msgs[i].text)
			}
		}
	}
}

func (m *Model) markdown(s string) string {
	if m.md == nil || strings.TrimSpace(s) == "" {
		return ""
	}
	out, err := m.md.Render(s)
	if err != nil {
		return ""
	}
	return strings.Trim(out, "\n")
}

func (m *Model) View() string {
	if m.w == 0 {
		return ""
	}
	bodyH := m.h - 1
	border := func(focus bool) lipgloss.Style {
		c := cBorder
		if focus {
			c = cFocus
		}
		return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(c)
	}
	side := border(m.focusSide).Width(m.side - 2).Height(bodyH - 2).MaxHeight(bodyH).Render(m.sidebar(bodyH - 2))
	mainW := m.w - m.side
	var content string
	if len(m.msgs) == 0 {
		content = lipgloss.NewStyle().Width(m.vp.Width).Height(m.vp.Height).MaxHeight(m.vp.Height).Render(m.welcome())
	} else {
		content = m.vp.View()
	}
	chatBox := border(false).Width(mainW - 2).Height(bodyH - inputH - 4).MaxHeight(bodyH - inputH - 2).Padding(0, 1).Render(content)
	inputBox := border(!m.focusSide && m.be != nil).Width(mainW - 2).Height(inputH).Padding(0, 1).Render(m.ta.View())
	main := lipgloss.JoinVertical(lipgloss.Left, chatBox, inputBox)
	return lipgloss.JoinVertical(lipgloss.Left, lipgloss.JoinHorizontal(lipgloss.Top, side, main), m.status())
}

func (m *Model) sidebar(h int) string {
	w := m.side - 4
	var top []string
	top = append(top,
		" "+gradient("◯ Open-LLMs", true),
		" "+sDim.Render("IA no seu PC, só com CPU e RAM"),
		"",
		" "+sText2.Render(cut(shortCPU(m.info.CPU), w-1)),
		" "+sText2.Render(fmt.Sprintf("%s de RAM · %d threads", gb(m.info.RAMGB), m.info.Threads)),
		" "+sDim.Render(strings.Repeat("─", w-1)),
	)
	var rows []string
	selRow := 0
	fam := ""
	for i, mo := range catalog.Models {
		if mo.Family != fam {
			fam = mo.Family
			if len(rows) > 0 {
				rows = append(rows, "")
			}
			rows = append(rows, " "+sDim.Bold(true).Render(strings.ToUpper(fam)))
		}
		fit := mo.Fit(m.info.RAMGB)
		dot := lipgloss.NewStyle().Foreground(fitColor[fit]).Render("●")
		have := " "
		if m.r.HasModel(mo) {
			have = sOK.Render("✓")
		}
		size := sDim.Render(strings.Replace(fmt.Sprintf("%4.1fG", mo.SizeGB), ".", ",", 1))
		nameW := w - 10
		nameSt := sText2
		if i == m.active {
			nameSt = sAccent.Bold(true)
		}
		label := mo.Label
		if i == m.active {
			label = "▸ " + label
		}
		name := nameSt.Render(cut(label, nameW))
		pad := nameW - lipgloss.Width(name)
		line := fmt.Sprintf("%s %s%s %s %s", dot, name, strings.Repeat(" ", max(0, pad)), size, have)
		if i == m.cursor {
			selRow = len(rows)
			bg := lipgloss.NewStyle().Background(cActive).Width(w + 1)
			if !m.focusSide {
				bg = lipgloss.NewStyle().Width(w + 1)
			}
			line = bg.Render(gradient("▌", false) + line)
		} else {
			line = " " + line
		}
		rows = append(rows, line)
	}
	help := []string{
		" " + sDim.Render(strings.Repeat("─", w-1)),
		" " + sKey.Render("↑↓") + sDim.Render(" escolher  ") + sKey.Render("enter") + sDim.Render(" usar"),
		" " + sKey.Render("x") + sDim.Render(" apagar do disco  ") + sOK.Render("✓") + sDim.Render(" baixado"),
	}
	avail := h - len(top) - len(help)
	if len(rows) > avail && avail > 0 {
		start := min(max(0, selRow-avail/2), len(rows)-avail)
		rows = rows[start : start+avail]
	}
	for len(rows) < avail {
		rows = append(rows, "")
	}
	return strings.Join(append(append(top, rows...), help...), "\n")
}

func shortCPU(s string) string {
	for _, junk := range []string{"(R)", "(TM)", "CPU", "Processor", "13th Gen ", "12th Gen ", "14th Gen ", "11th Gen "} {
		s = strings.ReplaceAll(s, junk, "")
	}
	return strings.Join(strings.Fields(s), " ")
}

// welcome mostra os detalhes da IA escolhida, o download ou o carregamento.
func (m *Model) welcome() string {
	w := m.vp.Width
	mo := m.sel()
	var b []string
	switch {
	case m.ph == downloading:
		frac := 0.0
		if m.pTotal > 0 {
			frac = float64(m.pDone) / float64(m.pTotal)
		}
		b = append(b, "", sBold.Render(m.pLabel), "",
			m.bar.ViewAs(frac),
			sText2.Render(fmt.Sprintf("%.0f%%  ·  %s de %s", frac*100, gb(float64(m.pDone)/(1<<30)), gb(float64(m.pTotal)/(1<<30)))),
			"", sDim.Render("Se a internet cair, da próxima vez continua de onde parou."))
		return strings.Join(b, "\n")
	case m.ph == loading:
		a := catalog.Models[m.active]
		b = append(b, "", m.sp.View()+" "+sBold.Render("Carregando "+a.Label+" na RAM…"),
			sDim.Render(fmt.Sprintf("%.0f s", time.Since(m.loadStart).Seconds())),
			"", sDim.Render("Os modelos grandes levam até um minuto na primeira vez."))
		return strings.Join(b, "\n")
	case m.be != nil && !m.focusSide:
		a := catalog.Models[m.active]
		b = append(b, "", gradient(a.Label, true)+sDim.Render("  ·  "+m.be.Engine()), "",
			sText.Render("Pronto. Escreva sua mensagem na caixa abaixo."), "")
		if u := m.be.URL(); u != "" {
			b = append(b, sText2.Render("Interface web e API compatível com OpenAI em ")+sAccent.Render(u),
				sDim.Render("Ctrl+O abre no navegador."))
		}
		if a.OwnMotor {
			b = append(b, sDim.Render("Ctrl+E troca para o "+map[bool]string{true: "llama.cpp", false: "motor Open-LLMs (experimental)"}[m.motor]+"."))
		}
		return strings.Join(b, "\n")
	}
	fit := mo.Fit(m.info.RAMGB)
	b = append(b, "",
		gradient(mo.Label, true)+sDim.Render("  ·  "+mo.Family),
		lipgloss.NewStyle().Foreground(cText2).Width(w).Render(mo.Strong),
		"",
		sDim.Render("Download        ")+sText.Render(gb(mo.SizeGB)),
		sDim.Render("RAM recomendada ")+sText.Render(fmt.Sprintf("%d GB", mo.MinRAM())),
		sDim.Render("Neste PC        ")+lipgloss.NewStyle().Foreground(fitColor[fit]).Render("● "+fitLabel[fit]),
		sDim.Render("Origem          ")+sText2.Render(cut("huggingface.co/"+mo.Repo, w-16)),
		sDim.Render("Projeto         ")+sText2.Render("github.com/OpenWorld-lab/"+mo.Home),
		"")
	switch {
	case m.cursor == m.active && m.be != nil:
		b = append(b, sOK.Render("Carregado.")+sDim.Render(" Tab vai para a conversa."))
	case m.r.HasModel(mo):
		b = append(b, sOK.Render("✓ Já baixado.")+sDim.Render(" Enter carrega na hora."))
	default:
		b = append(b, sText.Render("Enter baixa ("+gb(mo.SizeGB)+") e carrega.")+sDim.Render(" Só na primeira vez."))
	}
	if fit == 2 {
		b = append(b, "", sErr.Width(w).Render("Este PC tem pouca RAM para ele: vai rodar lendo do disco, bem devagar. Prefira um menor."))
	}
	if mo.OwnMotor {
		b = append(b, "", sAccent.Width(w).Render("Também roda no motor próprio do Open-LLMs: depois de carregar, Ctrl+E troca."))
	}
	return strings.Join(b, "\n")
}

// refresh redesenha a conversa no viewport.
func (m *Model) refresh() {
	if len(m.msgs) == 0 {
		return
	}
	w := m.vp.Width
	name := "IA"
	if m.active >= 0 {
		name = catalog.Models[m.active].Label
	}
	var parts []string
	for i, mm := range m.msgs {
		if mm.user {
			box := lipgloss.NewStyle().Border(lipgloss.ThickBorder(), false, false, false, true).
				BorderForeground(cFocus).PaddingLeft(1).Width(w - 2).Foreground(cText)
			parts = append(parts, box.Render(mm.text))
			continue
		}
		head := gradient("◯ "+name, true)
		var body []string
		body = append(body, head)
		streaming := i == len(m.msgs)-1 && m.ph == generating
		if mm.think != "" {
			th := strings.TrimSpace(mm.think)
			if streaming && mm.text == "" {
				lines := strings.Split(lipgloss.NewStyle().Width(w-2).Render(th), "\n")
				if len(lines) > 6 {
					lines = lines[len(lines)-6:]
				}
				body = append(body, sDim.Italic(true).Render("pensando…\n"+strings.Join(lines, "\n")))
			} else {
				body = append(body, sDim.Italic(true).Render(fmt.Sprintf("pensou antes de responder (%d palavras)", len(strings.Fields(th)))))
			}
		}
		switch {
		case mm.rendered != "":
			body = append(body, mm.rendered)
		case mm.text != "":
			body = append(body, lipgloss.NewStyle().Width(w-2).Foreground(cText).Render(mm.text))
		case streaming && mm.think == "":
			body = append(body, m.sp.View()+sDim.Render(" lendo a mensagem…"))
		}
		if mm.err != "" {
			body = append(body, sErr.Render("Erro: "+mm.err))
		}
		if mm.stats != "" {
			body = append(body, sDim.Render(mm.stats))
		}
		parts = append(parts, strings.Join(body, "\n"))
	}
	atBottom := m.vp.AtBottom() || m.ph == generating
	m.vp.SetContent(strings.Join(parts, "\n\n"))
	if atBottom {
		m.vp.GotoBottom()
	}
}

func (m *Model) status() string {
	badge := lipgloss.NewStyle().Background(cBrand).Foreground(lipgloss.Color("#ffffff")).Bold(true).Padding(0, 1).Render("OPEN-LLMS")
	var left []string
	if m.active >= 0 {
		left = append(left, sText.Render(catalog.Models[m.active].Label))
		if m.be != nil {
			left = append(left, sDim.Render(m.be.Engine()))
		}
	}
	switch m.ph {
	case downloading:
		left = append(left, m.sp.View()+sText2.Render(" baixando"))
	case loading:
		left = append(left, m.sp.View()+sText2.Render(" carregando"))
	case generating:
		st := " gerando"
		if d := time.Since(m.genStart).Seconds(); d > 1 && m.genChars > 0 {
			st += fmt.Sprintf(" · ~%.1f tok/s", float64(m.genChars)/4/d)
		}
		left = append(left, m.sp.View()+sAccent.Render(st))
	case ready:
		left = append(left, sOK.Render("● pronto"))
	}
	l := badge + " " + strings.Join(left, sDim.Render(" · "))
	if m.confirm != "" {
		l = badge + " " + lipgloss.NewStyle().Foreground(cWarning).Render(m.confirm)
	} else if m.notice != "" {
		l += sDim.Render(" · ") + m.notice
	}
	var keys []string
	add := func(k, d string) { keys = append(keys, sKey.Render(k)+sDim.Render(" "+d)) }
	add("tab", "foco")
	if m.ph == generating {
		add("esc", "parar")
	}
	if m.be != nil {
		add("ctrl+n", "nova")
		if m.be.URL() != "" {
			add("ctrl+o", "navegador")
		}
	}
	add("ctrl+c", "sair")
	r := strings.Join(keys, "  ")
	gap := m.w - lipgloss.Width(l) - lipgloss.Width(r) - 1
	if gap < 1 {
		return cut(l, m.w)
	}
	return l + strings.Repeat(" ", gap) + r
}
