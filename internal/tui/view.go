package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/history"
	"github.com/OpenWorld-lab/Open-LLMs/internal/memory"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

// Logo grande: blocos no ciano da marca e sombra ciano escura.
var logo = []string{
	" ██████╗ ██████╗ ███████╗███╗   ██╗      ██╗     ██╗     ███╗   ███╗███████╗",
	"██╔═══██╗██╔══██╗██╔════╝████╗  ██║      ██║     ██║     ████╗ ████║██╔════╝",
	"██║   ██║██████╔╝█████╗  ██╔██╗ ██║█████╗██║     ██║     ██╔████╔██║███████╗",
	"██║   ██║██╔═══╝ ██╔══╝  ██║╚██╗██║╚════╝██║     ██║     ██║╚██╔╝██║╚════██║",
	"╚██████╔╝██║     ███████╗██║ ╚████║      ███████╗███████╗██║ ╚═╝ ██║███████║",
	" ╚═════╝ ╚═╝     ╚══════╝╚═╝  ╚═══╝      ╚══════╝╚══════╝╚═╝     ╚═╝╚══════╝",
}

// logo pequeno, para janelas estreitas.
var logoSmall = []string{
	"█▀▀█ █▀▀█ █▀▀▀ █▄ █      █    █    █▀▄▀█ █▀▀▀",
	"█  █ █▄▄█ █▀▀  █ ▀█ ▀▀▀  █    █    █ ▀ █ ▀▀▀█",
	"▀▀▀▀ ▀    ▀▀▀▀ ▀  ▀      ▀▀▀▀ ▀▀▀▀ ▀   ▀ ▀▀▀▀",
}

// Simbolo da marca (brand/logo.svg) em meios-blocos: o contorno e o L em
// branco e o quadrado em ciano. Nos desenhos, 'b' e 'B' sao o quadrado azul
// ('b' = metade de baixo, 'B' = metade de cima).
var mark = []string{
	"  ▄███████████",
	"▄██▀        ██",
	"██  ██      ██",
	"██  ██      ██",
	"██  ██▄▄▄▄▄ bb",
	"██  ▀▀▀▀▀▀▀ BB",
	"██▄▄▄▄▄▄▄▄▄▄  ",
	"▀▀▀▀▀▀▀▀▀▀    ",
}

// simbolo pequeno, ao lado do logo pequeno.
var markSmall = []string{
	"▄▀▀▀▀▀█",
	"█ █   █",
	"█ ▀▀▀ B",
	"▀▀▀▀▀▀ ",
}

const (
	cMarkWhite = "#ffffff"
	cMarkBlue  = "#00e5ff"
)

func renderMark(rows []string) []string {
	white := lipgloss.NewStyle().Foreground(lipgloss.Color(cMarkWhite))
	blue := lipgloss.NewStyle().Foreground(lipgloss.Color(cMarkBlue))
	var out []string
	for _, r := range rows {
		var b strings.Builder
		for _, ch := range r {
			switch ch {
			case ' ':
				b.WriteRune(' ')
			case 'b':
				b.WriteString(blue.Render("▄"))
			case 'B':
				b.WriteString(blue.Render("▀"))
			default:
				b.WriteString(white.Render(string(ch)))
			}
		}
		out = append(out, b.String())
	}
	return out
}

// markGlyph e o simbolo em duas celulas, para titulos curtos.
func markGlyph() string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(cMarkWhite)).Bold(true).Render("▙") +
		lipgloss.NewStyle().Foreground(lipgloss.Color(cMarkBlue)).Render("▪")
}

// withMark poe o simbolo a esquerda do nome; o nome comeca na linha top.
func withMark(markRows, nameRows []string, top int) []string {
	mw, nw := 0, 0
	for _, r := range markRows {
		mw = max(mw, len([]rune(r)))
	}
	for _, r := range nameRows {
		nw = max(nw, len([]rune(r)))
	}
	ms, ns := renderMark(markRows), renderLogo(nameRows)
	var out []string
	for i := 0; i < max(len(ms), top+len(ns)); i++ {
		l := strings.Repeat(" ", mw)
		if i < len(ms) {
			l = ms[i]
		}
		name := strings.Repeat(" ", nw)
		if i >= top && i-top < len(ns) {
			name = ns[i-top] + strings.Repeat(" ", nw-len([]rune(nameRows[i-top])))
		}
		out = append(out, l+"   "+name)
	}
	return out
}

func renderLogo(rows []string) []string {
	wmax := 0
	for _, r := range rows {
		wmax = max(wmax, len([]rune(r)))
	}
	shadow := lipgloss.NewStyle().Foreground(lipgloss.Color(cShadow))
	var out []string
	for _, r := range rows {
		var b strings.Builder
		for i, ch := range []rune(r) {
			switch ch {
			case ' ':
				b.WriteRune(' ')
			case '█', '▀', '▄':
				b.WriteString(lipgloss.NewStyle().Foreground(logoColorAt(float64(i) / float64(wmax-1))).Render(string(ch)))
			default:
				b.WriteString(shadow.Render(string(ch)))
			}
		}
		out = append(out, b.String())
	}
	return out
}

func (m *Model) home() bool { return len(m.msgs) == 0 }

func (m *Model) panelW() int {
	switch {
	case m.w >= 110:
		return 36
	case m.w >= 96:
		return 32
	}
	return 0
}

func (m *Model) homeBoxW() int { return min(80, m.w-4) }

// layout acerta os tamanhos para a tela atual.
func (m *Model) layout() {
	if m.w == 0 {
		return
	}
	if m.home() {
		m.ta.SetWidth(m.homeBoxW() - 6)
	} else {
		left := m.w - m.panelW()
		m.ta.SetWidth(left - 4 - 6)
		m.vp.Width = left - 4
		m.vp.Height = max(3, m.h-11)
	}
	m.bar.Width = min(50, m.homeBoxW()-4)
	if m.mdW != m.vp.Width && m.vp.Width > 10 {
		m.mdW = m.vp.Width
		m.md, _ = glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(m.vp.Width-4), glamour.WithColorProfile(lipgloss.ColorProfile()))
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
	m.layout()
	var base string
	if m.home() {
		base = m.homeView()
	} else {
		base = m.sessionView()
	}
	switch m.ov {
	case ovModels:
		base = place(base, m.modelsModal(), m.w, m.h)
	case ovCommands:
		base = place(base, m.commandsModal(), m.w, m.h)
	case ovHistory:
		base = place(base, m.historyModal(), m.w, m.h)
	case ovMemory:
		base = place(base, m.memoryModal(), m.w, m.h)
	}
	return paint(base, m.w, bgApp)
}

// modelLine: "Gemma 4 12B · llama.cpp · pronto", mostrada embaixo da caixa de texto.
func (m *Model) modelLine() string {
	mo := catalog.Models[m.cur]
	parts := []string{sAccent.Bold(true).Render(mo.Label)}
	switch {
	case m.be != nil && m.active == m.cur:
		parts = append(parts, sText2.Render(m.be.Engine()))
	case m.motor && m.active == m.cur:
		parts = append(parts, sText2.Render("motor Open-LLMs"))
	case m.r.HasModel(mo):
		parts = append(parts, sText2.Render("baixada"))
	default:
		parts = append(parts, sText2.Render("baixa "+gb(mo.SizeGB)+" na primeira mensagem"))
	}
	fit := mo.Fit(m.info.RAMGB)
	if fit > 0 {
		parts = append(parts, lipgloss.NewStyle().Foreground(fitColor[fit]).Render(fitLabel[fit]+" na RAM"))
	}
	return strings.Join(parts, sDim.Render(" · "))
}

func (m *Model) inputBox(w int) string {
	box := barBox(m.ta.View()+"\n\n"+m.modelLine(), w, bgBox, 1)
	edge := lipgloss.NewStyle().Foreground(lipgloss.Color(bgBox)).Render(strings.Repeat("▀", w))
	return box + "\n" + edge
}

func keys(pairs ...string) string {
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, sKey.Render(pairs[i])+" "+sDim.Render(pairs[i+1]))
	}
	return strings.Join(out, "  ")
}

// statusText: o que esta acontecendo agora (ou o aviso mais recente).
func (m *Model) statusText() string {
	if m.confirm >= 0 {
		mo := catalog.Models[m.confirm]
		return lipgloss.NewStyle().Foreground(cWarning).Render(fmt.Sprintf("Apagar %s (%s) do disco? s = sim, outra tecla = não", mo.Label, gb(mo.SizeGB)))
	}
	switch m.ph {
	case downloading:
		frac := 0.0
		if m.pTotal > 0 {
			frac = float64(m.pDone) / float64(m.pTotal)
		}
		return m.sp.View() + sText2.Render(fmt.Sprintf(" %s · %.0f%%", m.pLabel, frac*100))
	case loading:
		return m.sp.View() + sText2.Render(fmt.Sprintf(" Carregando %s na RAM… %.0f s", catalog.Models[m.cur].Label, time.Since(m.loadStart).Seconds()))
	case generating:
		st := " gerando"
		if d := time.Since(m.genStart).Seconds(); d > 1 && m.genChars > 0 {
			st += fmt.Sprintf(" · ~%s tok/s", comma(float64(m.genChars)/4/d))
		}
		return m.sp.View() + sAccent.Render(st)
	}
	return m.notice
}

func spread(l, r string, w int) string {
	gap := w - lipgloss.Width(l) - lipgloss.Width(r)
	if gap < 1 {
		return ansi.Truncate(l, w, "…")
	}
	return l + strings.Repeat(" ", gap) + r
}

func center(s string, w int) string {
	return lipgloss.PlaceHorizontal(w, lipgloss.Center, s)
}

func (m *Model) homeView() string {
	w, h := m.w, m.h
	bw := m.homeBoxW()
	var mid []string
	if w >= 97 && h >= 32 {
		for _, l := range withMark(mark, logo, 1) {
			mid = append(mid, center(l, w))
		}
	} else if w >= 59 {
		for _, l := range withMark(markSmall, logoSmall, 0) {
			mid = append(mid, center(l, w))
		}
	} else {
		mid = append(mid, center(markGlyph()+" "+logoGradient("Open-LLMs", true), w))
	}
	mid = append(mid, "", center(sText2.Render("IA no seu PC, só com o processador e a RAM"), w), "", "")
	for _, l := range strings.Split(m.inputBox(bw), "\n") {
		mid = append(mid, center(l, w))
	}
	mid = append(mid, center(spread("", keys("enter", "enviar", "ctrl+p", "trocar IA", "ctrl+k", "comandos"), bw), w), "")
	if m.ph == downloading {
		frac := 0.0
		if m.pTotal > 0 {
			frac = float64(m.pDone) / float64(m.pTotal)
		}
		mid = append(mid,
			center(sText.Render(m.pLabel), w),
			center(m.bar.ViewAs(frac), w),
			center(sDim.Render(fmt.Sprintf("%.0f%% · %s de %s · se a internet cair, continua de onde parou", frac*100, gb(float64(m.pDone)/(1<<30)), gb(float64(m.pTotal)/(1<<30)))), w))
	} else {
		mid = append(mid, center(m.statusText(), w))
	}
	tip := lipgloss.NewStyle().Foreground(cWarning).Render("●") + " " + sText.Bold(true).Render("Dica") + "  " + sText2.Render(m.tip)
	badge := lipgloss.NewStyle().Background(cBrand).Foreground(lipgloss.Color("#ffffff")).Bold(true).Padding(0, 1).Render("open-llms " + m.version)
	shown := shortHome(m.r.Home)
	if m.homeShown != "" {
		shown = m.homeShown
	}
	if u := m.updText(); u != "" {
		badge += " " + u + sDim.Render("  ·")
	}
	foot := paint(spread(badge+" "+sDim.Render(shown), sText2.Render(fmt.Sprintf("%s · %s de RAM · %d threads ", shortCPU(m.info.CPU), gb(m.info.RAMGB), m.info.Threads)), w), w, bgPanel)

	lines := make([]string, h)
	top := max(0, (h-len(mid)-3)/2-1)
	for i, l := range mid {
		if top+i < h-3 {
			lines[top+i] = l
		}
	}
	if h >= 3 {
		lines[h-3] = center(ansi.Truncate(tip, w-2, "…"), w)
		lines[h-1] = foot
	}
	return strings.Join(lines, "\n")
}

func shortHome(p string) string {
	if h, err := homeDir(); err == nil && strings.HasPrefix(p, h) {
		return "~" + strings.ReplaceAll(p[len(h):], "\\", "/")
	}
	return p
}

func shortCPU(s string) string { return sys.ShortCPU(s) }

func (m *Model) sessionView() string {
	pw := m.panelW()
	left := m.w - pw
	var col []string
	for _, l := range strings.Split(m.vp.View(), "\n") {
		col = append(col, "  "+l)
	}
	col = append(col, "")
	for _, l := range strings.Split(m.inputBox(left-4), "\n") {
		col = append(col, "  "+l)
	}
	col = append(col, "  "+spread(m.statusText(), m.sessionKeys(), left-4))
	leftView := lipgloss.NewStyle().Width(left).Height(m.h).MaxHeight(m.h).Render(strings.Join(col, "\n"))
	if pw == 0 {
		return leftView
	}
	panel := lipgloss.NewStyle().Padding(1, 2).Width(pw).Height(m.h).MaxHeight(m.h).Render(m.panel(pw - 4))
	return lipgloss.JoinHorizontal(lipgloss.Top, leftView, paint(panel, pw, bgPanel))
}

func (m *Model) sessionKeys() string {
	if m.ph == generating {
		return keys("esc", "parar", "ctrl+k", "comandos")
	}
	return keys("ctrl+p", "trocar IA", "ctrl+n", "nova", "ctrl+r", "histórico", "ctrl+k", "comandos")
}

// panel e a coluna da direita: conversa, IA, contexto, velocidade e maquina.
func (m *Model) panel(w int) string {
	h := func(s string) string { return sAccent.Bold(true).Render(strings.ToUpper(s)) }
	var b []string
	title := "Conversa nova"
	if len(m.msgs) > 0 {
		title = m.msgs[0].text
	}
	b = append(b, markGlyph()+" "+logoGradient("Open-LLMs", true)+sDim.Render("  "+m.version), m.updText(),
		sBold.Render(cut(strings.ReplaceAll(title, "\n", " "), w)), sDim.Render(fmt.Sprintf("%d mensagens", len(m.msgs))), "")
	if m.active >= 0 {
		mo := catalog.Models[m.active]
		eng := "carregando…"
		if m.be != nil {
			eng = m.be.Engine()
		}
		b = append(b, h("IA"), sText2.Render(cut(mo.Label, w)), sDim.Render(cut(eng, w)), "")
	}
	if m.be != nil {
		max := m.be.CtxMax()
		frac := 0.0
		if max > 0 {
			frac = float64(m.ctxUsed) / float64(max)
		}
		b = append(b, h("Contexto"),
			sText2.Render(fmt.Sprintf("%s de %s tokens", thousands(m.ctxUsed), thousands(max))),
			meter(frac, w)+" "+sDim.Render(fmt.Sprintf("%.0f%%", frac*100)), "")
	}
	if m.lastTokS > 0 {
		b = append(b, h("Velocidade"), sText2.Render(comma(m.lastTokS)+" tok/s")+sDim.Render(" (última)"), "")
	}
	b = append(b, h("Este PC"), sText2.Render(cut(shortCPU(m.info.CPU), w)),
		sDim.Render(fmt.Sprintf("%s de RAM · %d threads", gb(m.info.RAMGB), m.info.Threads)), "")
	if m.be != nil && m.be.URL() != "" {
		b = append(b, h("API"), sAccent.Render(cut(m.be.URL(), w)), sDim.Render("compatível com OpenAI"), "")
	}
	return strings.Join(b, "\n")
}

func meter(frac float64, w int) string {
	n := max(4, w-6)
	f := min(n, int(frac*float64(n)+0.5))
	return gradient(strings.Repeat("█", f), false) + lipgloss.NewStyle().Foreground(cActive).Render(strings.Repeat("█", n-f))
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

// refresh redesenha a conversa no viewport.
func (m *Model) refresh() {
	if len(m.msgs) == 0 || m.vp.Width <= 0 {
		return
	}
	w := m.vp.Width
	var parts []string
	for i, mm := range m.msgs {
		if mm.user {
			txt := lipgloss.NewStyle().Foreground(cText).Width(w - 6).Render(mm.text)
			parts = append(parts, barBox(txt, w, bgBox, 1))
			continue
		}
		ind := lipgloss.NewStyle().PaddingLeft(2)
		var body []string
		streaming := i == len(m.msgs)-1 && m.ph == generating
		if mm.think != "" {
			th := strings.TrimSpace(mm.think)
			if streaming && mm.text == "" {
				lines := strings.Split(lipgloss.NewStyle().Width(w-4).Render(th), "\n")
				if len(lines) > 6 {
					lines = lines[len(lines)-6:]
				}
				body = append(body, ind.Render(sDim.Italic(true).Render("Pensando…\n"+strings.Join(lines, "\n"))))
			} else {
				body = append(body, ind.Render(sDim.Italic(true).Render(fmt.Sprintf("Pensou antes de responder (%d palavras)", len(strings.Fields(th))))))
			}
		}
		switch {
		case mm.rendered != "":
			body = append(body, mm.rendered)
		case mm.text != "":
			body = append(body, ind.Render(lipgloss.NewStyle().Width(w-4).Foreground(cText).Render(mm.text)))
		case streaming && mm.think == "":
			body = append(body, ind.Render(m.sp.View()+sDim.Render(" lendo a mensagem…")))
		}
		if mm.err != "" {
			body = append(body, ind.Render(sErr.Render("Erro: "+mm.err)))
		}
		foot := gradient("▣", false) + " " + sText2.Render(mm.model)
		if mm.stats != "" {
			foot += sDim.Render(" · " + mm.stats)
		} else if streaming {
			foot += sDim.Render(" · escrevendo…")
		}
		body = append(body, ind.Render(foot))
		parts = append(parts, strings.Join(body, "\n\n"))
	}
	atBottom := m.vp.AtBottom() || m.ph == generating
	m.vp.SetContent(strings.Join(parts, "\n\n"))
	if atBottom {
		m.vp.GotoBottom()
	}
}

// ---------- janelas por cima ----------

func (m *Model) modal(title string, body []string, w int) string {
	iw := w - 4
	q := sDim.Render("buscar…")
	if m.ov == ovMemory {
		q = sDim.Render("escreva algo para as IAs lembrarem e aperte Enter…")
	}
	if m.q != "" {
		q = sText.Render(m.q) + sAccent.Render("▏")
	}
	head := []string{spread(sBold.Render(title), sDim.Render("esc"), iw), sAccent.Render("› ") + q, ""}
	inner := paint(strings.Join(append(head, body...), "\n"), iw, bgModal)
	inner = lipgloss.NewStyle().Padding(1, 1).Render(inner)
	inner = paint(inner, w-2, bgModal)
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFocus).
		BorderBackground(lipgloss.Color(bgApp)).Render(inner)
}

func (m *Model) modelsModal() string {
	w := min(78, m.w-4)
	iw := w - 4
	idx := m.filtered()
	var rows []string
	sel := 0
	fam := ""
	for k, i := range idx {
		mo := catalog.Models[i]
		if mo.Family != fam {
			fam = mo.Family
			if len(rows) > 0 {
				rows = append(rows, "")
			}
			rows = append(rows, sDim.Bold(true).Render(strings.ToUpper(fam)))
		}
		fit := mo.Fit(m.info.RAMGB)
		tag := ""
		switch {
		case i == m.active && m.be != nil:
			tag = sAccent.Render("em uso")
		case m.r.HasModel(mo):
			tag = sOK.Render("✓ baixada")
		case mo.OwnMotor:
			tag = sDim.Render("motor próprio")
		}
		nameW := iw - 26
		left := lipgloss.NewStyle().Foreground(fitColor[fit]).Render("●") + " " + sText.Render(cut(mo.Label, nameW))
		right := sDim.Render(fmt.Sprintf("%7s", gb(mo.SizeGB))) + "  " + tag + strings.Repeat(" ", max(0, 13-lipgloss.Width(tag)))
		line := spread(left, right, iw-1)
		if k == m.ovCur {
			sel = len(rows)
			line = gradient("▌", false) + paint(line, iw-1, bgSel)
		} else {
			line = " " + line
		}
		rows = append(rows, line)
	}
	if len(idx) == 0 {
		rows = append(rows, sDim.Render("Nenhuma IA com esse nome."))
	}
	avail := max(4, m.h-14)
	if len(rows) > avail {
		start := min(max(0, sel-avail/2), len(rows)-avail)
		rows = rows[start : start+avail]
		// nao deixa titulo de familia sozinho no fim nem linha vazia no topo
		for len(rows) > 0 && (strings.TrimSpace(ansi.Strip(rows[len(rows)-1])) == "" || isHeader(rows[len(rows)-1])) {
			rows = rows[:len(rows)-1]
		}
		for len(rows) > 0 && strings.TrimSpace(ansi.Strip(rows[0])) == "" {
			rows = rows[1:]
		}
	}
	body := append(rows, "")
	if len(idx) > 0 {
		mo := catalog.Models[idx[m.ovCur]]
		body = append(body,
			lipgloss.NewStyle().Foreground(cText2).Width(iw).Render(mo.Strong),
			sDim.Render(cut(detailLine(mo), iw)))
	}
	legend := lipgloss.NewStyle().Foreground(cSuccess).Render("●") + sDim.Render(" cabe ") +
		lipgloss.NewStyle().Foreground(cWarning).Render("●") + sDim.Render(" apertado ") +
		lipgloss.NewStyle().Foreground(cDanger).Render("●") + sDim.Render(" não cabe")
	body = append(body, "", spread(keys("↑↓", "escolher", "enter", "usar", "ctrl+d", "apagar"), legend, iw))
	return m.modal("Escolher IA", body, w)
}

func (m *Model) commandsModal() string {
	w := min(64, m.w-4)
	iw := w - 4
	var rows []string
	for k, c := range m.commands() {
		line := spread(sText.Render(c.label), sDim.Render(c.key), iw-1)
		if k == m.ovCur {
			line = gradient("▌", false) + paint(line, iw-1, bgSel)
		} else {
			line = " " + line
		}
		rows = append(rows, line)
	}
	if len(rows) == 0 {
		rows = append(rows, sDim.Render("Nenhum comando com esse nome."))
	}
	return m.modal("Comandos", append(rows, "", keys("↑↓", "escolher", "enter", "executar")), w)
}

// place desenha fg no meio de bg, deixando o fundo apagado.
func place(bg, fg string, w, h int) string {
	bl := strings.Split(bg, "\n")
	for len(bl) < h {
		bl = append(bl, "")
	}
	for i, l := range bl {
		bl[i] = lipgloss.NewStyle().Foreground(cBorder).Render(ansi.Strip(l))
	}
	fl := strings.Split(fg, "\n")
	fw := lipgloss.Width(fg)
	x := max(0, (w-fw)/2)
	y := max(0, (h-len(fl))/2-1)
	for i, l := range fl {
		r := y + i
		if r >= len(bl) {
			break
		}
		left := ansi.Truncate(bl[r], x, "")
		if lw := ansi.StringWidth(left); lw < x {
			left += strings.Repeat(" ", x-lw)
		}
		right := ansi.TruncateLeft(bl[r], x+fw, "")
		bl[r] = left + "\x1b[0m" + l + "\x1b[0m" + right
	}
	return strings.Join(bl[:h], "\n")
}

// isHeader diz se a linha e um titulo de familia (texto todo em maiusculas, sem bolinha).
func isHeader(l string) bool {
	t := strings.TrimSpace(ansi.Strip(l))
	return t != "" && !strings.Contains(t, "●") && t == strings.ToUpper(t)
}

// updText e o estado da atualizacao, mostrado ao lado da versao.
func (m *Model) updText() string {
	switch m.upd {
	case updOK:
		return sOK.Render("●") + sDim.Render(" atualizado")
	case updOffline:
		return sDim.Render("○ sem internet para conferir atualização")
	case updDownload:
		return lipgloss.NewStyle().Foreground(cWarning).Render("● baixando " + m.updV + "…")
	case updReady:
		return lipgloss.NewStyle().Foreground(cWarning).Render("● " + m.updV + " baixada: feche e abra de novo")
	case updFailed:
		return sErr.Render("● não consegui instalar " + m.updV + " (use open-llms atualizar)")
	}
	return ""
}

// detailLine e a linha de baixo do seletor: tamanho, RAM e de onde vem.
func detailLine(mo catalog.Model) string {
	if mo.Local {
		return fmt.Sprintf("Ocupa %s · pede %d GB de RAM · arquivo em models/%s", gb(mo.SizeGB), mo.MinRAM(), mo.File)
	}
	return fmt.Sprintf("Baixa %s · pede %d GB de RAM · huggingface.co/%s", gb(mo.SizeGB), mo.MinRAM(), mo.Repo)
}

// historyModal e a lista de conversas salvas (Ctrl+R).
func (m *Model) historyModal() string {
	w := min(84, m.w-4)
	iw := w - 4
	convs := m.filteredConvs()
	maxRows := max(3, m.h-14)
	first := 0
	if m.ovCur >= maxRows {
		first = m.ovCur - maxRows + 1
	}
	var rows []string
	for k := first; k < len(convs) && k < first+maxRows; k++ {
		c := convs[k]
		right := fmt.Sprintf("%s · %s", cut(modelLabel(c.ModelID), 22), when(c.Updated))
		title := cut(c.Title, iw-1-lipgloss.Width(right)-3)
		line := spread(sText.Render(title), sDim.Render(right), iw-1)
		if k == m.ovCur {
			line = gradient("▌", false) + paint(line, iw-1, bgSel)
		} else {
			line = " " + line
		}
		rows = append(rows, line)
	}
	switch {
	case len(m.convs) == 0:
		rows = append(rows, sDim.Render("Nenhuma conversa salva ainda. Elas aparecem aqui sozinhas."))
	case len(convs) == 0:
		rows = append(rows, sDim.Render("Nenhuma conversa com esse texto."))
	}
	foot := sDim.Render(cut(fmt.Sprintf("%d conversas · salvas em %s", len(m.convs), shortHome(history.Dir(m.r.Home))), iw))
	return m.modal("Histórico", append(rows, "", foot, keys("↑↓", "escolher", "enter", "abrir", "ctrl+d", "apagar")), w)
}

// memoryModal mostra o que as IAs lembram entre conversas.
func (m *Model) memoryModal() string {
	w := min(84, m.w-4)
	iw := w - 4
	maxRows := max(3, m.h-16)
	first := 0
	if m.ovCur >= maxRows {
		first = m.ovCur - maxRows + 1
	}
	var rows []string
	for k := first; k < len(m.mem) && k < first+maxRows; k++ {
		line := sText.Render(cut(m.mem[k], iw-3))
		if k == m.ovCur {
			line = gradient("▌", false) + paint(" "+line, iw-1, bgSel)
		} else {
			line = "  " + line
		}
		rows = append(rows, line)
	}
	if len(m.mem) == 0 {
		rows = append(rows, sDim.Render(cut("Vazia. Escreva aqui em cima, ou na conversa: \"lembra que…\".", iw)))
	}
	foot := []string{
		sDim.Render(cut("Toda conversa nova começa sabendo disso, em todas as IAs.", iw)),
		sDim.Render(cut(fmt.Sprintf("%d itens · só no seu PC, em %s", len(m.mem), shortHome(memory.Path(m.r.Home))), iw)),
	}
	body := append(rows, "")
	body = append(body, foot...)
	return m.modal("Memória", append(body, keys("enter", "guardar", "↑↓", "escolher", "ctrl+d", "apagar")), w)
}

// when mostra a data de um jeito curto: "hoje 14:32", "ontem 09:10", "02/12".
func when(t time.Time) string {
	now := time.Now()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return "hoje " + t.Format("15:04")
	case y1 == y2 && m1 == m2 && d1 == d2-1:
		return "ontem " + t.Format("15:04")
	case y1 == y2:
		return t.Format("02/01")
	}
	return t.Format("02/01/2006")
}
