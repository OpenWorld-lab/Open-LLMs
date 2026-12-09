package backend

import "testing"

func TestThinkSplit(t *testing.T) {
	cases := []struct {
		open        bool
		in          string
		think, resp string
	}{
		{true, "Okay, the user said hi.\n</think>\n\nOlá! Tudo bem?", "Okay, the user said hi.\n", "Olá! Tudo bem?"},
		{false, "<think>\nhmm</think>\n\nResposta", "\nhmm", "Resposta"},
		{false, "Resposta direta sem pensar", "", "Resposta direta sem pensar"},
		{false, "\n\n<thinking> não é tag", "", "<thinking> não é tag"},
		{false, "a < b e </think> fica", "", "a < b e </think> fica"},
		{true, "pensando até o fim", "pensando até o fim", ""},
	}
	for _, c := range cases {
		for _, step := range []int{1, 2, 3, 100} {
			var th, re string
			sp := &thinkSplit{think: c.open, d: func(s string, think bool) {
				if think {
					th += s
				} else {
					re += s
				}
			}}
			for i := 0; i < len(c.in); i += step {
				sp.feed(c.in[i:min(i+step, len(c.in))])
			}
			sp.flush()
			if th != c.think || re != c.resp {
				t.Errorf("%q de %d em %d: pensou %q respondeu %q", c.in, step, step, th, re)
			}
		}
	}
}

func TestRespostaDentroDoRaciocinio(t *testing.T) {
	cases := []struct {
		parts  []string // pedacos; os que comecam com "~" sao raciocinio
		answer string
	}{
		{[]string{"~O nome e Davi.", "~ A cidade e Recife."}, "O nome e Davi. A cidade e Recife."},
		{[]string{"~pensando", "Davi, Recife"}, "Davi, Recife"},
		{[]string{"Resposta direta"}, "Resposta direta"},
		{[]string{"~ \n "}, ""},
	}
	for _, c := range cases {
		var re string
		g := &answerGuard{d: func(s string, think bool) {
			if !think {
				re += s
			}
		}}
		for _, p := range c.parts {
			if len(p) > 0 && p[0] == '~' {
				g.feed(p[1:], true)
			} else {
				g.feed(p, false)
			}
		}
		g.finish()
		if re != c.answer {
			t.Errorf("%q: respondeu %q, esperado %q", c.parts, re, c.answer)
		}
	}
}
