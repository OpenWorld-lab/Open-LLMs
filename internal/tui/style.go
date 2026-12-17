package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/charmbracelet/lipgloss"
)

// Cores do Open Build (brand/tokens.json, tema escuro).
var (
	cText    = lipgloss.Color("#f2f4f7")
	cText2   = lipgloss.Color("#b3b8c2")
	cText3   = lipgloss.Color("#868c98")
	cPrimary = lipgloss.Color("#6ea2f7")
	cBrand   = lipgloss.Color("#1d4ed8")
	cSuccess = lipgloss.Color("#36c976")
	cWarning = lipgloss.Color("#f2b74a")
	cDanger  = lipgloss.Color("#f37c84")
	cActive  = lipgloss.Color("#31363f")
	cBorder  = lipgloss.Color("#2a2e35")
	cFocus   = lipgloss.Color("#4287f5")

	sText   = lipgloss.NewStyle().Foreground(cText)
	sText2  = lipgloss.NewStyle().Foreground(cText2)
	sDim    = lipgloss.NewStyle().Foreground(cText3)
	sAccent = lipgloss.NewStyle().Foreground(cPrimary)
	sBold   = lipgloss.NewStyle().Foreground(cText).Bold(true)
	sErr    = lipgloss.NewStyle().Foreground(cDanger)
	sOK     = lipgloss.NewStyle().Foreground(cSuccess)
	sKey    = lipgloss.NewStyle().Foreground(cText2).Bold(true)
)

var fitColor = []lipgloss.Color{cSuccess, cWarning, cDanger}
var fitLabel = []string{"cabe", "apertado", "não cabe"}

// gradient pinta o texto com o degrade da logo (#38c8ff -> #1d4ed8).
func gradient(s string, bold bool) string {
	from := [3]float64{0x38, 0xc8, 0xff}
	to := [3]float64{0x1d, 0x4e, 0xd8}
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		t := 0.0
		if len(rs) > 1 {
			t = float64(i) / float64(len(rs)-1)
		}
		var c [3]int
		for k := range c {
			c[k] = int(from[k] + (to[k]-from[k])*t)
		}
		st := lipgloss.NewStyle().Foreground(lipgloss.Color(hex(c))).Bold(bold)
		b.WriteString(st.Render(string(r)))
	}
	return b.String()
}

func hex(c [3]int) string {
	const d = "0123456789abcdef"
	out := []byte{'#'}
	for _, v := range c {
		out = append(out, d[v>>4], d[v&15])
	}
	return string(out)
}

func gb(x float64) string {
	s := strings.Replace(strings.TrimRight(strings.TrimRight(fmtF(x), "0"), "."), ".", ",", 1)
	return s + " GB"
}

func fmtF(x float64) string {
	b := []byte{}
	n := int(x*10 + 0.5)
	b = append(b, []byte(itoa(n/10))...)
	return string(b) + "." + itoa(n%10)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func cut(s string, n int) string {
	rs := []rune(s)
	if n <= 0 {
		return ""
	}
	if len(rs) <= n {
		return s
	}
	return string(rs[:n-1]) + "…"
}

var cPanel = lipgloss.Color("#181b20")

func homeDir() (string, error) { return os.UserHomeDir() }

// Fundos (do mais escuro ao mais claro).
const (
	bgApp   = "#0d0f12"
	bgPanel = "#13161a"
	bgBox   = "#191d23"
	bgModal = "#15191e"
	bgSel   = "#22314a"
	cShadow = "#0b4a55"
)

// colorAt e a cor do degrade da marca na posicao t (0..1).
func colorAt(t float64) lipgloss.Color {
	from := [3]float64{0x38, 0xc8, 0xff}
	to := [3]float64{0x1d, 0x4e, 0xd8}
	var c [3]int
	for k := range c {
		c[k] = int(from[k] + (to[k]-from[k])*t)
	}
	return lipgloss.Color(hex(c))
}

// logoColorAt e o ciano do logo na posicao t (0..1).
func logoColorAt(t float64) lipgloss.Color {
	from := [3]float64{0x7a, 0xf3, 0xff}
	to := [3]float64{0x00, 0xb8, 0xd4}
	var c [3]int
	for k := range c {
		c[k] = int(from[k] + (to[k]-from[k])*t)
	}
	return lipgloss.Color(hex(c))
}

// logoGradient pinta o nome do app no ciano do logo.
func logoGradient(s string, bold bool) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		t := 0.0
		if len(rs) > 1 {
			t = float64(i) / float64(len(rs)-1)
		}
		b.WriteString(lipgloss.NewStyle().Foreground(logoColorAt(t)).Bold(bold).Render(string(r)))
	}
	return b.String()
}

func bgSeq(h string) string {
	var r, g, b int
	fmt.Sscanf(h, "#%02x%02x%02x", &r, &g, &b)
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

// paint pinta o fundo de um bloco inteiro (w colunas), mesmo depois dos resets internos.
func paint(s string, w int, bg string) string {
	if lipgloss.ColorProfile() == termenv.Ascii {
		return padLines(s, w)
	}
	seq := bgSeq(bg)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if pad := w - ansi.StringWidth(l); pad > 0 {
			l += strings.Repeat(" ", pad)
		}
		l = strings.ReplaceAll(l, "\x1b[0m", "\x1b[0m"+seq)
		l = strings.ReplaceAll(l, "\x1b[49m", seq)
		lines[i] = seq + l + "\x1b[0m"
	}
	return strings.Join(lines, "\n")
}

func padLines(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if pad := w - ansi.StringWidth(l); pad > 0 {
			lines[i] = l + strings.Repeat(" ", pad)
		}
	}
	return strings.Join(lines, "\n")
}

// barBox: bloco com fundo proprio e uma barra em degrade na esquerda.
func barBox(content string, w int, bg string, padY int) string {
	lines := strings.Split(content, "\n")
	for i := 0; i < padY; i++ {
		lines = append([]string{""}, append(lines, "")...)
	}
	n := len(lines)
	for i, l := range lines {
		t := 0.0
		if n > 1 {
			t = float64(i) / float64(n-1)
		}
		lines[i] = lipgloss.NewStyle().Foreground(colorAt(t)).Render("▌") + "  " + ansi.Truncate(l, w-5, "…")
	}
	return paint(strings.Join(lines, "\n"), w, bg)
}
