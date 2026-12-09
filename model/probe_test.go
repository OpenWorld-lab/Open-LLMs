package model

import "testing"

func TestProbeMedeEDesliga(t *testing.T) {
	var p Probe
	p.begin(2)
	p.block('a', []float32{1, 1}, []float32{1, 1})
	if len(p.Kinds) != 0 {
		t.Fatal("desligada nao pode medir")
	}
	p.On = true
	p.begin(2)
	x := make([]float32, 32)
	o := make([]float32, 32)
	for i := range x {
		x[i] = 2
		o[i] = 1
	}
	p.block('f', o, x)
	if string(p.Kinds) != "f" || len(p.Regions) != Regions {
		t.Fatalf("tipos %q faixas %d", p.Kinds, len(p.Regions))
	}
	if f := p.Force[0]; f < 0.49 || f > 0.51 {
		t.Fatalf("forca %v, queria 0.5", f)
	}
	// duas cabecas, tres posicoes: pesos normalizados de cada cabeca
	scores := []float32{0.5, 0.25, 0.25, 0, 0.5, 0.5}
	p.attend(scores, 3, 2, 3, 0)
	p.end()
	want := []float32{0.25, 0.375, 0.375}
	for i, w := range want {
		if p.Focus[i] != w {
			t.Fatalf("foco %v, queria %v", p.Focus, want)
		}
	}
}

func TestAjusteSomaNaCamada(t *testing.T) {
	var p Probe
	p.Steer = [][]float32{nil, {1, 2}}
	x := []float32{1, 1}
	p.layerDone(0, x)
	if x[0] != 1 {
		t.Fatal("camada sem ajuste mudou")
	}
	var seen int
	p.Capture = func(l int, v []float32) { seen = l }
	p.layerDone(1, x)
	if x[0] != 2 || x[1] != 3 || seen != 1 {
		t.Fatalf("x %v camada %d", x, seen)
	}
}
