package convert

import (
	"math"
	"math/rand"
	"testing"
)

// dequantQ4K desfaz o Q4_K como o llama.cpp le.
func dequantQ4K(b []byte, out []float32) {
	for blk := 0; blk < len(b)/144; blk++ {
		o := b[blk*144:]
		d := f16to32(uint16(o[0]) | uint16(o[1])<<8)
		dm := f16to32(uint16(o[2]) | uint16(o[3])<<8)
		sc, q := o[4:16], o[16:144]
		y := out[blk*256:]
		for j, is := 0, 0; j < 256; j, is = j+64, is+2 {
			s1, m1 := scaleMinK4(is, sc)
			s2, m2 := scaleMinK4(is+1, sc)
			for l := 0; l < 32; l++ {
				y[j+l] = d*float32(s1)*float32(q[l]&0xF) - dm*float32(m1)
				y[j+32+l] = d*float32(s2)*float32(q[l]>>4) - dm*float32(m2)
			}
			q = q[32:]
		}
	}
}

func rmsErr(a, b []float32) float64 {
	var s float64
	for i := range a {
		d := float64(a[i] - b[i])
		s += d * d
	}
	return math.Sqrt(s / float64(len(a)))
}

// TestQ4K: o Q4_K volta perto do original e erra menos que o Q4_0.
func TestQ4K(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	x := make([]float32, 256*64)
	for i := range x {
		x[i] = float32(rng.NormFloat64()) * 0.02
		if i%97 == 0 {
			x[i] *= 8 // alguns valores grandes, como nos pesos de verdade
		}
	}
	qk := make([]byte, len(x)/256*144)
	quantQ4_K(x, qk)
	yk := make([]float32, len(x))
	dequantQ4K(qk, yk)

	q0 := make([]byte, len(x)/32*18)
	quantQ4_0(x, q0)
	y0 := make([]float32, len(x))
	for b := 0; b < len(x)/32; b++ {
		o := q0[b*18:]
		d := f16to32(uint16(o[0]) | uint16(o[1])<<8)
		for j := 0; j < 16; j++ {
			y0[b*32+j] = d * float32(int(o[2+j]&0xF)-8)
			y0[b*32+16+j] = d * float32(int(o[2+j]>>4)-8)
		}
	}
	ek, e0 := rmsErr(x, yk), rmsErr(x, y0)
	t.Logf("erro Q4_K %.5f, Q4_0 %.5f", ek, e0)
	if ek > 0.004 || ek >= e0 {
		t.Fatalf("Q4_K errou demais: %.5f (Q4_0 %.5f)", ek, e0)
	}
	// bloco todo igual a zero nao pode virar NaN
	z := make([]byte, 144)
	quantQ4_K(make([]float32, 256), z)
	zz := make([]float32, 256)
	dequantQ4K(z, zz)
	for _, v := range zz {
		if v != 0 {
			t.Fatalf("zero virou %v", v)
		}
	}
}
