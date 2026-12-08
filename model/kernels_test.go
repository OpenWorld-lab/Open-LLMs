package model

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

func randRow(r *rand.Rand, n int, t gguf.GGMLType) []byte {
	_, bb, _ := t.BlockInfo()
	be, _, _ := t.BlockInfo()
	b := make([]byte, n/be*bb)
	for i := range b {
		b[i] = byte(r.IntN(256))
	}
	// escalas f16 razoaveis
	switch t {
	case gguf.TypeQ4_0:
		for i := 0; i < len(b); i += 18 {
			binary.LittleEndian.PutUint16(b[i:], 0x2000+uint16(r.IntN(0x800)))
		}
	case gguf.TypeQ6_K:
		for i := 0; i < len(b); i += 210 {
			binary.LittleEndian.PutUint16(b[i+208:], 0x2000+uint16(r.IntN(0x800)))
		}
	}
	return b
}

func refDot(t gguf.GGMLType, row []byte, x []float32) float64 {
	buf := make([]float32, len(x))
	dequantRow(t, row, buf)
	var s float64
	for i := range x {
		s += float64(buf[i]) * float64(x[i])
	}
	return s
}

func TestDots(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const n = 3840
	x := make([]float32, n)
	for i := range x {
		x[i] = float32(r.NormFloat64())
	}
	xq := make([]q8, n/32)
	quantizeQ8(x, xq)
	for _, tc := range []struct {
		name string
		typ  gguf.GGMLType
		fn   func([]byte, []q8) float32
	}{
		{"q4_0 go", gguf.TypeQ4_0, dotQ4_0Go},
		{"q4_0 simd", gguf.TypeQ4_0, dotQ4_0},
		{"q6_k", gguf.TypeQ6_K, dotQ6K},
	} {
		row := randRow(r, n, tc.typ)
		want := refDot(tc.typ, row, x)
		got := float64(tc.fn(row, xq))
		if math.Abs(got-want) > 0.02*math.Abs(want)+0.05 {
			t.Errorf("%s: got %v want %v", tc.name, got, want)
		}
	}
}

func BenchmarkDotQ4_0(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 2))
	row := randRow(r, 15360, gguf.TypeQ4_0)
	xq := make([]q8, 15360/32)
	b.SetBytes(int64(len(row)))
	for i := 0; i < b.N; i++ {
		dotQ4_0(row, xq)
	}
}

func BenchmarkDotQ4_0Go(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 2))
	row := randRow(r, 15360, gguf.TypeQ4_0)
	xq := make([]q8, 15360/32)
	b.SetBytes(int64(len(row)))
	for i := 0; i < b.N; i++ {
		dotQ4_0Go(row, xq)
	}
}
