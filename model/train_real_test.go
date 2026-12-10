package model

import (
	"math/rand"
	"os"
	"testing"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// Mede o treino numa IA de verdade: OPEN_LLMS_TREINO_GGUF=arquivo.gguf
func TestTreinoReal(t *testing.T) {
	p := os.Getenv("OPEN_LLMS_TREINO_GGUF")
	if p == "" {
		t.Skip("sem OPEN_LLMS_TREINO_GGUF")
	}
	g, err := gguf.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	m, err := LoadDecoder(g, 512, 0)
	if err != nil {
		t.Fatal(err)
	}
	l, err := NewLora(m, 8, 16, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := NewTrainer(m, l, 2e-4)
	r := rand.New(rand.NewSource(1))
	ex := Example{IDs: make([]int32, 200), Mask: make([]bool, 200)}
	for i := range ex.IDs {
		ex.IDs[i] = int32(r.Intn(1000) + 100)
		ex.Mask[i] = i >= 60
	}
	t0 := time.Now()
	tr.Prepare(&ex)
	t.Logf("camadas congeladas: %v", time.Since(t0))
	for i := 0; i < 3; i++ {
		t0 := time.Now()
		loss, err := tr.Step([]Example{ex})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("passo %d: perda %.3f em %v", i, loss, time.Since(t0))
	}
}
