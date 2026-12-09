package api

import "testing"

func TestCamadaQueMaisSepara(t *testing.T) {
	a := [][]float32{{1, 0}, {1, 0}, {1, 0}, {1, 0}, {1, 0}, {1, 0}, {1, 0}, {1, 0}}
	b := [][]float32{{1, 0}, {1, 0}, {1, 0}, {0, 1}, {1, 0}, {1, 0}, {1, 0}, {0, 1}}
	l, sep := bestLayer(a, b)
	if l != 3 {
		t.Fatalf("camada %d, queria 3 (a do fim fica de fora)", l)
	}
	if sep[0] != 0 || sep[3] == 0 || len(sep) != 8 {
		t.Fatalf("separacao %v", sep)
	}
}
