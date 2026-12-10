package model

import (
	"math"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// A conta em bloco tem de dar exatamente o mesmo que a conta de uma linha.
func TestMatmulIgualMatvec(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	const in, out, T = 512, 40, 5
	X := make([]float32, T*in)
	for i := range X {
		X[i] = float32(r.NormFloat64())
	}
	p := NewPool(4)
	for _, typ := range []gguf.GGMLType{gguf.TypeQ4_0, gguf.TypeQ8_0, gguf.TypeQ4_K, gguf.TypeQ5_K, gguf.TypeQ6_K, gguf.TypeF16} {
		var data []byte
		for i := 0; i < out; i++ {
			if typ == gguf.TypeF16 {
				row := make([]float32, in)
				for j := range row {
					row[j] = float32(r.NormFloat64())
				}
				b := make([]byte, 2*in)
				putF16(b, row)
				data = append(data, b...)
				continue
			}
			data = append(data, randRow(r, in, typ)...)
		}
		w := &gguf.Tensor{Dims: []uint64{in, out}, Type: typ, Data: data}
		Y := make([]float32, T*out)
		p.Matmul(w, X, T, Y)
		want := make([]float32, out)
		xq := make([]q8, in/32)
		for k := 0; k < T; k++ {
			p.Matvec(w, X[k*in:(k+1)*in], xq, want)
			for j := range want {
				if Y[k*out+j] != want[j] {
					t.Fatalf("tipo %v, posicao %d, linha %d: bloco %v, uma por vez %v", typ, k, j, Y[k*out+j], want[j])
				}
			}
		}
	}
}

// Com uma IA de verdade (OPEN_LLMS_TEST_GGUF): ler o pedido em bloco tem de
// deixar a IA no mesmo estado que ler palavra por palavra.
func TestLeituraEmBlocoIgualPalavraPorPalavra(t *testing.T) {
	path := os.Getenv("OPEN_LLMS_TEST_GGUF")
	if path == "" {
		t.Skip("defina OPEN_LLMS_TEST_GGUF com um arquivo .gguf")
	}
	g, err := gguf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(g, 512, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.(Batcher); !ok {
		t.Skip("esta IA ainda le palavra por palavra")
	}
	toks := make([]int32, 100) // mais de um bloco, e um pedaco no fim
	r := rand.New(rand.NewPCG(5, 6))
	for i := range toks {
		toks[i] = int32(r.IntN(min(a.Vocab(), 20000)))
	}
	compareBatch(t, a, toks)
	// e com uma IA treinada (LoRA com numeros de verdade nas pecinhas)
	if d, ok := a.(*Decoder); ok && d.Trainable() == nil {
		l, err := NewLora(d, 4, 8, 4, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, ly := range l.Layers {
			for _, lm := range ly {
				for k := range lm.B {
					lm.B[k] = float32(r.NormFloat64()) * 0.02
				}
			}
		}
		if err := d.SetLora(l); err != nil {
			t.Fatal(err)
		}
		a.Reset()
		t.Log("com LoRA:")
		compareBatch(t, a, toks)
	}
}

func compareBatch(t *testing.T, a LM, toks []int32) {
	t.Helper()
	t0 := time.Now()
	var one []float32
	for i, tk := range toks {
		l, err := a.Forward(tk, i == len(toks)-1)
		if err != nil {
			t.Fatal(err)
		}
		one = l
	}
	one = append([]float32(nil), one...)
	dOne := time.Since(t0)
	a.Reset()
	t0 = time.Now()
	many, err := ForwardMany(a, toks, true)
	if err != nil {
		t.Fatal(err)
	}
	dMany := time.Since(t0)
	if a.Pos() != len(toks) {
		t.Fatalf("posicao %d, queria %d", a.Pos(), len(toks))
	}
	var worst float64
	for i := range one {
		worst = max(worst, math.Abs(float64(one[i]-many[i])))
	}
	if worst > 1e-3 || argmax(one) != argmax(many) {
		t.Fatalf("resultado diferente: diferenca maxima %g, palavra %d x %d", worst, argmax(one), argmax(many))
	}
	// e continua igual depois: a proxima palavra le o cache escrito em bloco
	l1, _ := a.Forward(toks[0], true)
	l1 = append([]float32(nil), l1...)
	a.Reset()
	for _, tk := range toks {
		a.Forward(tk, false)
	}
	l2, _ := a.Forward(toks[0], true)
	for i := range l1 {
		worst = max(worst, math.Abs(float64(l1[i]-l2[i])))
	}
	if worst > 1e-3 {
		t.Fatalf("cache diferente: diferenca maxima %g", worst)
	}
	t.Logf("%d palavras: uma por vez %v, em bloco %v (%.1fx), diferenca maxima %g", len(toks), dOne, dMany, dOne.Seconds()/dMany.Seconds(), worst)
}
