package convert

import (
	"encoding/binary"
	"math"
)

// f16to32 converte meia precisao (IEEE 754) para float32.
func f16to32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	man := uint32(h) & 0x3ff
	switch {
	case exp == 0 && man == 0:
		return math.Float32frombits(sign)
	case exp == 0: // subnormal
		e := uint32(127 - 15 + 1)
		for man&0x400 == 0 {
			man <<= 1
			e--
		}
		man &= 0x3ff
		return math.Float32frombits(sign | e<<23 | man<<13)
	case exp == 0x1f:
		return math.Float32frombits(sign | 0xff<<23 | man<<13)
	}
	return math.Float32frombits(sign | (exp+127-15)<<23 | man<<13)
}

// f32to16 converte para meia precisao arredondando para o par mais proximo,
// como a instrucao F16C usada pelo ggml.
func f32to16(f float32) uint16 {
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	exp := int32(b>>23) & 0xff
	man := b & 0x7fffff
	if exp == 0xff { // inf ou nan
		if man != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	e := exp - 127 + 15
	if e >= 0x1f {
		return sign | 0x7c00
	}
	if e <= 0 { // subnormal ou zero
		if e < -10 {
			return sign
		}
		man |= 0x800000
		shift := uint32(14 - e)
		half := uint32(1) << (shift - 1)
		r := man >> shift
		rem := man & (1<<shift - 1)
		if rem > half || (rem == half && r&1 == 1) {
			r++
		}
		return sign | uint16(r)
	}
	r := uint32(e)<<10 | man>>13
	rem := man & 0x1fff
	if rem > 0x1000 || (rem == 0x1000 && r&1 == 1) {
		r++ // pode subir o expoente, o que esta certo
	}
	return sign | uint16(r)
}

// quantQ8_0 comprime x (multiplo de 32) em blocos Q8_0, igual ao ggml.
func quantQ8_0(x []float32, out []byte) {
	for b := 0; b < len(x)/32; b++ {
		v := x[b*32 : b*32+32]
		o := out[b*34 : b*34+34]
		var amax float32
		for _, f := range v {
			amax = max(amax, float32(math.Abs(float64(f))))
		}
		d := amax / 127
		var id float32
		if d != 0 {
			id = 1 / d
		}
		binary.LittleEndian.PutUint16(o, f32to16(d))
		for j, f := range v {
			o[2+j] = byte(int8(math.Round(float64(f * id))))
		}
	}
}

// quantQ4_0 comprime x (multiplo de 32) em blocos Q4_0, igual ao ggml.
func quantQ4_0(x []float32, out []byte) {
	for b := 0; b < len(x)/32; b++ {
		v := x[b*32 : b*32+32]
		o := out[b*18 : b*18+18]
		var amax, mx float32
		for _, f := range v {
			if a := float32(math.Abs(float64(f))); amax < a {
				amax, mx = a, f
			}
		}
		d := mx / -8
		var id float32
		if d != 0 {
			id = 1 / d
		}
		binary.LittleEndian.PutUint16(o, f32to16(d))
		for j := 0; j < 16; j++ {
			x0 := min(15, int8(v[j]*id+8.5))
			x1 := min(15, int8(v[16+j]*id+8.5))
			o[2+j] = byte(x0) | byte(x1)<<4
		}
	}
}

// toF16 grava x em meia precisao.
func toF16(x []float32, out []byte) {
	for i, f := range x {
		binary.LittleEndian.PutUint16(out[2*i:], f32to16(f))
	}
}
