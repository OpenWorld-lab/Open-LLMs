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
	case gguf.TypeQ8_0:
		for i := 0; i < len(b); i += 34 {
			binary.LittleEndian.PutUint16(b[i:], 0x2000+uint16(r.IntN(0x800)))
		}
	case gguf.TypeQ4_0:
		for i := 0; i < len(b); i += 18 {
			binary.LittleEndian.PutUint16(b[i:], 0x2000+uint16(r.IntN(0x800)))
		}
	case gguf.TypeQ4_K, gguf.TypeQ5_K:
		for i := 0; i < len(b); i += bb {
			binary.LittleEndian.PutUint16(b[i:], 0x2000+uint16(r.IntN(0x800)))
			binary.LittleEndian.PutUint16(b[i+2:], 0x1C00+uint16(r.IntN(0x400)))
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
	// compara com o x ja quantizado: o resultado tem de bater quase exato
	for i := range x {
		x[i] = xq[i/32].d * float32(xq[i/32].qs[i%32])
	}
	for _, tc := range []struct {
		name string
		typ  gguf.GGMLType
		fn   func([]byte, []q8) float32
	}{
		{"q4_0 go", gguf.TypeQ4_0, dotQ4_0Go},
		{"q4_0 simd", gguf.TypeQ4_0, dotQ4_0},
		{"q6_k go", gguf.TypeQ6_K, dotQ6KGo},
		{"q6_k simd", gguf.TypeQ6_K, dotQ6K},
		{"q4_k go", gguf.TypeQ4_K, dotQ4KGo},
		{"q4_k simd", gguf.TypeQ4_K, dotQ4K},
		{"q4_k row", gguf.TypeQ4_K, rowFn(rowQ4K)},
		{"q6_k row", gguf.TypeQ6_K, rowFn(rowQ6K)},
		{"q5_k row", gguf.TypeQ5_K, rowFn(rowQ5K)},
		{"q8_0 go", gguf.TypeQ8_0, dotQ8_0Go},
		{"q8_0 simd", gguf.TypeQ8_0, dotQ8_0},
		{"q5_k", gguf.TypeQ5_K, dotQ5K},
	} {
		if tc.fn == nil {
			continue
		}
		row := randRow(r, n, tc.typ)
		want := refDot(tc.typ, row, x)
		got := float64(tc.fn(row, xq))
		if math.Abs(got-want) > 1e-4*math.Abs(want)+1e-3 {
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

func rowFn(f func([]byte, []q8, *aux) float32) func([]byte, []q8) float32 {
	if f == nil {
		return nil
	}
	p := &Pool{}
	return func(row []byte, xq []q8) float32 { return f(row, xq, p.prepAux(xq)) }
}

func TestDotF16(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	const n = 1539 // forca o resto fora do SIMD
	row := make([]byte, 2*n)
	x := make([]float32, n)
	var want float64
	for i := range x {
		x[i] = float32(r.NormFloat64())
		binary.LittleEndian.PutUint16(row[2*i:], 0x3000+uint16(r.IntN(0x1000)))
		want += float64(f16(row[2*i:])) * float64(x[i])
	}
	if got := float64(dotF16(row, x)); math.Abs(got-want) > 1e-3*math.Abs(want)+1e-3 {
		t.Errorf("f16: got %v want %v", got, want)
	}
}

func TestCacheF16(t *testing.T) {
	// F16 ida e volta: todo F16 finito volta igual
	for h := 0; h < 1<<16; h++ {
		if (h>>10)&0x1f == 0x1f {
			continue
		}
		if got := floatToHalf(halfToFloat(uint16(h))); got != uint16(h) && h != 0x8000 {
			t.Fatalf("%04x virou %04x", h, got)
		}
	}
	for _, n := range []int{1, 7, 8, 64, 100, 128, 256} {
		x := make([]float32, n)
		for i := range x {
			x[i] = float32(math.Sin(float64(i)*0.7)) * 3
		}
		row := make([]byte, 2*n)
		putF16(row, x)
		for i := range x {
			if d := math.Abs(float64(f16(row[2*i:]) - x[i])); d > 0.002 {
				t.Fatalf("n=%d: putF16 errou %v", n, d)
			}
		}
		out := make([]float32, n)
		want := make([]float32, n)
		for i := range out {
			out[i] = float32(i) * 0.1
			want[i] = out[i] + 0.37*f16(row[2*i:])
		}
		axpyF16(out, 0.37, row)
		for i := range out {
			if math.Abs(float64(out[i]-want[i])) > 1e-5 {
				t.Fatalf("n=%d: axpyF16[%d] = %v, queria %v", n, i, out[i], want[i])
			}
		}
		var dw float32
		for i := range x {
			dw += f16(row[2*i:]) * x[i]
		}
		if d := math.Abs(float64(dotF16(row, x) - dw)); d > 1e-3*math.Abs(float64(dw))+1e-4 {
			t.Fatalf("n=%d: dotF16 %v, queria %v", n, dotF16(row, x), dw)
		}
	}
}
