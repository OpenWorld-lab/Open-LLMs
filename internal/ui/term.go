// Package ui desenha o menu do Open-LLMs no terminal, com as cores do Open World.
package ui

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

// Cores do Open Build (brand/tokens.json, tema escuro).
var (
	cText    = rgb{0xf2, 0xf4, 0xf7}
	cText2   = rgb{0xb3, 0xb8, 0xc2}
	cText3   = rgb{0x86, 0x8c, 0x98}
	cPrimary = rgb{0x6e, 0xa2, 0xf7} // primary_ink
	cSuccess = rgb{0x36, 0xc9, 0x76}
	cWarning = rgb{0xf2, 0xb7, 0x4a}
	cDanger  = rgb{0xf3, 0x7c, 0x84}
	cActive  = rgb{0x31, 0x36, 0x3f} // surface_active
	gFrom    = rgb{0x38, 0xc8, 0xff}
	gTo      = rgb{0x1d, 0x4e, 0xd8}
)

type rgb struct{ r, g, b uint8 }

func (c rgb) fg(s string) string { return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[39m", c.r, c.g, c.b, s) }
func (c rgb) bgCode() string     { return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", c.r, c.g, c.b) }

func bold(s string) string { return "\x1b[1m" + s + "\x1b[22m" }

func lerp(a, b rgb, t float64) rgb {
	f := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return rgb{f(a.r, b.r), f(a.g, b.g), f(a.b, b.b)}
}

// gradient pinta o texto com o degrade da logo (#38c8ff -> #1d4ed8).
func gradient(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		t := 0.0
		if len(rs) > 1 {
			t = float64(i) / float64(len(rs)-1)
		}
		b.WriteString(lerp(gFrom, gTo, t).fg(string(r)))
	}
	return b.String()
}

func Accent(s string) string { return cPrimary.fg(s) }
func Dim(s string) string    { return cText3.fg(s) }

func width() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 {
		return 80
	}
	return w
}

func height() int {
	_, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || h <= 0 {
		return 25
	}
	return h
}

// visible conta caracteres visiveis (ignora codigos ANSI).
func visible(s string) int {
	n, esc := 0, false
	for _, r := range s {
		switch {
		case r == 0x1b:
			esc = true
		case esc:
			if r == 'm' {
				esc = false
			}
		default:
			n++
		}
	}
	return n
}

func cut(s string, n int) string {
	if n <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return string(rs[:n-1]) + "…"
}

func pad(s string, n int) string {
	if v := visible(s); v < n {
		return s + strings.Repeat(" ", n-v)
	}
	return s
}

type key int

const (
	keyNone key = iota
	keyUp
	keyDown
	keyEnter
	keyQuit
	keyBack
)

// readKey le uma tecla em modo cru.
func readKey() (key, rune) {
	buf := make([]byte, 8)
	n, err := os.Stdin.Read(buf)
	if err != nil || n == 0 {
		return keyQuit, 0
	}
	b := buf[:n]
	switch {
	case n >= 3 && b[0] == 27 && (b[1] == '[' || b[1] == 'O'):
		switch b[2] {
		case 'A':
			return keyUp, 0
		case 'B':
			return keyDown, 0
		case 'D':
			return keyBack, 0
		case 'C':
			return keyEnter, 0
		}
		return keyNone, 0
	case b[0] == 27:
		return keyBack, 0
	case b[0] == '\r' || b[0] == '\n':
		return keyEnter, 0
	case b[0] == 3: // Ctrl+C
		return keyQuit, 0
	case b[0] == 'k' || b[0] == 'K':
		return keyUp, 0
	case b[0] == 'j' || b[0] == 'J':
		return keyDown, 0
	case b[0] == 'q' || b[0] == 'Q':
		return keyQuit, 0
	}
	return keyNone, rune(b[0])
}

// screen entra no modo cheio (tela alternativa, cursor escondido, modo cru).
type screen struct{ old *term.State }

func enterScreen() (*screen, error) {
	old, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return nil, err
	}
	fmt.Print("\x1b[?1049h\x1b[?25l")
	return &screen{old: old}, nil
}

func (s *screen) leave() {
	fmt.Print("\x1b[0m\x1b[?25h\x1b[?1049l")
	term.Restore(int(os.Stdin.Fd()), s.old)
}

func draw(lines []string) {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(l)
	}
	fmt.Print(b.String())
}
