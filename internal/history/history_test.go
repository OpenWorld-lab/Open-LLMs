package history

import (
	"testing"
	"time"
)

func TestSalvarListarApagar(t *testing.T) {
	home := t.TempDir()
	a := &Conv{ID: "a", ModelID: "qwen3-4b", Msgs: []Msg{{User: true, Text: "  Oi,\n tudo   bem?"}, {Model: "Qwen3 4B", Text: "Tudo!"}}}
	if err := Save(home, a); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	b := &Conv{ID: "b", Msgs: []Msg{{User: true, Text: "segunda"}}}
	Save(home, b)
	Save(home, &Conv{ID: "vazia"}) // sem mensagens: nao grava
	l := List(home)
	if len(l) != 2 || l[0].ID != "b" || l[1].Title != "Oi, tudo bem?" || len(l[1].Msgs) != 2 {
		t.Fatalf("lista: %+v", l)
	}
	c, err := Load(home, "a")
	if err != nil || c.Msgs[1].Text != "Tudo!" || c.ModelID != "qwen3-4b" {
		t.Fatalf("load: %+v %v", c, err)
	}
	created := c.Created
	c.Msgs = append(c.Msgs, Msg{User: true, Text: "mais"})
	Save(home, c)
	if l = List(home); l[0].ID != "a" {
		t.Fatal("atualizada nao subiu para o topo")
	}
	if c2, _ := Load(home, "a"); !c2.Created.Equal(created) {
		t.Fatal("data de criacao mudou")
	}
	if Delete(home, "a") != nil || len(List(home)) != 1 {
		t.Fatal("nao apagou")
	}
	if _, err := Load(home, "../fora"); err == nil {
		t.Fatal("aceitou id com caminho")
	}
}
