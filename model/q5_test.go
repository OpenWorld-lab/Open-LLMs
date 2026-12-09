package model

import (
	"encoding/binary"
	"math"
	"math/rand"
	"testing"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// O Q5_0 virar Q8_0 nao pode mudar nenhum numero.
func TestQ5_0ViraQ8SemPerda(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const n = 64 * 32
	raw := make([]byte, n/32*22)
	for b := 0; b < n/32; b++ {
		blk := raw[b*22:]
		binary.LittleEndian.PutUint16(blk, floatToHalf(r.Float32()*0.1+0.01))
		r.Read(blk[2:22])
	}
	src := &gguf.Tensor{Name: "w", Dims: []uint64{n / 2, 2}, Type: gguf.TypeQ5_0, Data: raw}
	dst := fastQ8(src)
	a, b := make([]float32, n/2), make([]float32, n/2)
	x := make([]float32, n/2)
	for i := range x {
		x[i] = r.Float32()*2 - 1
	}
	xq := make([]q8, n/2/32)
	quantizeQ8(x, xq)
	for row := 0; row < 2; row++ {
		dequantRow(src.Type, src.Row(row), a)
		dequantRow(dst.Type, dst.Row(row), b)
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("linha %d, valor %d: %v virou %v", row, i, a[i], b[i])
			}
		}
		// os numeros sao iguais; so a ordem da soma muda no caminho rapido
		if d1, d2 := dotQ5_0(src.Row(row), xq), dotQ8_0(dst.Row(row), xq); math.Abs(float64(d1-d2)) > 1e-5*math.Abs(float64(d1)) {
			t.Fatalf("produto mudou: %v e %v", d1, d2)
		}
	}
}
