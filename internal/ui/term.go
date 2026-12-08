// Package ui desenha o menu do Open-LLMs no terminal, com as cores do Open World.
package ui

import (
	"fmt"
	"strings"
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

