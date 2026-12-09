package memory

import (
	"os"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	cases := map[string]string{
		"lembra que eu programo em Go":                  "Eu programo em Go",
		"Lembre-se de que meu nome é Davi.":             "Meu nome é Davi",
		"por favor, lembra que moro em Recife!":         "Moro em Recife",
		"Não esqueça que tenho um gato chamado Bolinha": "Tenho um gato chamado Bolinha",
		"remember that I like short answers":            "I like short answers",
		"lembra disso: prefiro respostas curtas":        "Prefiro respostas curtas",
	}
	for in, want := range cases {
		if got, ok := Detect(in); !ok || got != want {
			t.Errorf("%q -> %q %v, queria %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"oi", "você lembra que dia é hoje?", "lembra que", "o que é lembrar que?"} {
		if got, ok := Detect(in); ok {
			t.Errorf("%q nao devia virar memoria (%q)", in, got)
		}
	}
}

func TestArquivo(t *testing.T) {
	home := t.TempDir()
	if Load(home) != nil || Prompt(nil) != "" {
		t.Fatal("memoria devia comecar vazia")
	}
	for _, f := range []string{"Meu nome é Davi", "meu nome é davi", "Moro em\nRecife", "Gosto de Go"} {
		Add(home, f)
	}
	got := Load(home)
	if strings.Join(got, "|") != "Meu nome é Davi|Moro em Recife|Gosto de Go" {
		t.Fatalf("memoria: %q", got)
	}
	if err := Delete(home, 1); err != nil {
		t.Fatal(err)
	}
	if p := Prompt(Load(home)); !strings.Contains(p, "- Meu nome é Davi\n- Gosto de Go\n") || strings.Contains(p, "Recife") {
		t.Fatalf("prompt: %q", p)
	}
	if _, err := os.Stat(Path(home) + ".tmp"); err == nil {
		t.Fatal("sobrou arquivo temporario")
	}
}
