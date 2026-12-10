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

// quantQ4_K comprime em blocos de 256 numeros: 8 grupos de 32, cada um com
// escala e minimo de 6 bits, e os numeros em 4 bits (144 bytes por bloco).
// Mesmas contas do quantize_row_q4_K_ref do llama.cpp.
func quantQ4_K(x []float32, out []byte) {
	var L [256]uint8
	var laux [32]uint8
	var weights [32]float32
	var mins, scales [8]float32
	for b := 0; b < len(x)/256; b++ {
		xb := x[b*256 : b*256+256]
		o := out[b*144 : b*144+144]
		for i := range o {
			o[i] = 0
		}
		var maxScale, maxMin float32
		for j := 0; j < 8; j++ {
			xs := xb[32*j : 32*j+32]
			var sum2 float32
			for _, v := range xs {
				sum2 += v * v
			}
			av := float32(math.Sqrt(float64(sum2 / 32)))
			for l, v := range xs {
				weights[l] = av + float32(math.Abs(float64(v)))
			}
			scales[j] = makeQKX2(15, xs, weights[:], L[32*j:32*j+32], &mins[j], laux[:], -1, 0.1, 20)
			maxScale = max(maxScale, scales[j])
			maxMin = max(maxMin, mins[j])
		}
		var invScale, invMin float32
		if maxScale > 0 {
			invScale = 63 / maxScale
		}
		if maxMin > 0 {
			invMin = 63 / maxMin
		}
		sc := o[4:16]
		for j := 0; j < 8; j++ {
			ls := uint8(min(63, nearestInt(invScale*scales[j])))
			lm := uint8(min(63, nearestInt(invMin*mins[j])))
			if j < 4 {
				sc[j], sc[j+4] = ls, lm
			} else {
				sc[j+4] = ls&0xF | (lm&0xF)<<4
				sc[j-4] |= (ls >> 4) << 6
				sc[j] |= (lm >> 4) << 6
			}
		}
		d16, m16 := f32to16(maxScale/63), f32to16(maxMin/63)
		o[0], o[1], o[2], o[3] = byte(d16), byte(d16>>8), byte(m16), byte(m16>>8)
		d, dm := f16to32(d16), f16to32(m16)
		for j := 0; j < 8; j++ {
			s, m := scaleMinK4(j, sc)
			dd := d * float32(s)
			if dd == 0 {
				continue
			}
			mm := dm * float32(m)
			for i := 0; i < 32; i++ {
				L[32*j+i] = uint8(max(0, min(15, nearestInt((xb[32*j+i]+mm)/dd))))
			}
		}
		q := o[16:]
		for j := 0; j < 256; j += 64 {
			for l := 0; l < 32; l++ {
				q[l] = L[j+l] | L[j+l+32]<<4
			}
			q = q[32:]
		}
	}
}

// scaleMinK4 le a escala e o minimo (6 bits cada) do grupo j.
func scaleMinK4(j int, q []byte) (uint8, uint8) {
	if j < 4 {
		return q[j] & 63, q[j+4] & 63
	}
	return q[j+4]&0xF | (q[j-4]>>6)<<4, q[j+4]>>4 | (q[j]>>6)<<4
}

func nearestInt(f float32) int { return int(math.RoundToEven(float64(f))) }

// makeQKX2 acha escala e minimo para n numeros em 0..nmax, testando
// varias escalas e ficando com a de menor erro (make_qkx2_quants).
func makeQKX2(nmax int, x, w []float32, L []uint8, theMin *float32, laux []uint8, rmin, rdelta float32, nstep int) float32 {
	n := len(x)
	mn, mx := x[0], x[0]
	sumW, sumX := w[0], w[0]*x[0]
	for i := 1; i < n; i++ {
		mn, mx = min(mn, x[i]), max(mx, x[i])
		sumW += w[i]
		sumX += w[i] * x[i]
	}
	if mn > 0 {
		mn = 0
	}
	if mx == mn {
		for i := range L[:n] {
			L[i] = 0
		}
		*theMin = -mn
		return 0
	}
	iscale := float32(nmax) / (mx - mn)
	scale := 1 / iscale
	var best float32
	for i := 0; i < n; i++ {
		l := max(0, min(nmax, nearestInt(iscale*(x[i]-mn))))
		L[i] = uint8(l)
		diff := scale*float32(l) + mn - x[i]
		best += w[i] * diff * diff
	}
	for is := 0; is <= nstep; is++ {
		iscale = (rmin + rdelta*float32(is) + float32(nmax)) / (mx - mn)
		var sumL, sumL2, sumXL float32
		for i := 0; i < n; i++ {
			l := max(0, min(nmax, nearestInt(iscale*(x[i]-mn))))
			laux[i] = uint8(l)
			fl := float32(l)
			sumL += w[i] * fl
			sumL2 += w[i] * fl * fl
			sumXL += w[i] * fl * x[i]
		}
		D := sumW*sumL2 - sumL*sumL
		if D > 0 {
			thisScale := (sumW*sumXL - sumX*sumL) / D
			thisMin := (sumL2*sumX - sumL*sumXL) / D
			if thisMin > 0 {
				thisMin = 0
				thisScale = sumXL / sumL2
			}
			var cur float32
			for i := 0; i < n; i++ {
				diff := thisScale*float32(laux[i]) + thisMin - x[i]
				cur += w[i] * diff * diff
			}
			if cur < best {
				copy(L[:n], laux[:n])
				best, scale, mn = cur, thisScale, thisMin
			}
		}
	}
	*theMin = -mn
	return scale
}
