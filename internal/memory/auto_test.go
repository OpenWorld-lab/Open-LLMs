package memory

import "testing"

func TestWorth(t *testing.T) {
	sim := []string{"Eu trabalho com Rust e moro em Recife", "meu nome é Davi, me ajuda com isso?", "I'm a teacher and I prefer short answers"}
	nao := []string{"oi", "como faço um loop em Go?", "Explique o que é uma API REST."}
	for _, m := range sim {
		if !Worth(m) {
			t.Errorf("devia valer: %q", m)
		}
	}
	for _, m := range nao {
		if Worth(m) {
			t.Errorf("nao devia valer: %q", m)
		}
	}
}

func TestParseFacts(t *testing.T) {
	msg := "Oi, eu me chamo Davi, moro em Recife, trabalho com Rust e gosto de café"
	out := "- Se chama Davi\n- Trabalha com Rust.\n- Mora em Recife\n- Se chama Davi\n- Gosta de café\nobs: nada mais"
	got := ParseFacts(out, msg, []string{"Mora em Recife"})
	want := []string{"Se chama Davi", "Trabalha com Rust", "Gosta de café"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q", got)
		}
	}
	for _, o := range []string{"NADA", "- NADA", "Nada."} {
		if f := ParseFacts(o, msg, nil); f != nil {
			t.Fatalf("%q virou %q", o, f)
		}
	}
	// a IA copiou o exemplo do pedido: nada disso esta na mensagem
	copia := "- Se chama Qwen\n- E professora\n- Mora em Curitiba"
	if f := ParseFacts(copia, "Eu prefiro respostas curtas, beleza?", nil); f != nil {
		t.Fatalf("guardou o que nao estava na mensagem: %q", f)
	}
	if f := ParseFacts("- Prefere respostas curtas", "Eu prefiro respostas curtas, beleza?", nil); len(f) != 1 {
		t.Fatalf("perdeu a preferencia: %q", f)
	}
}

func TestThird(t *testing.T) {
	got := ParseFacts("- Moro em Recife\n- Trabalho com Rust\n- Se chama Davi", "eu me chamo Davi, moro em Recife e trabalho com Rust", nil)
	want := []string{"Mora em Recife", "Trabalha com Rust", "Se chama Davi"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("got %q", got)
		}
	}
}
