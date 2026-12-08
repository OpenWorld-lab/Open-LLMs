package model

// Compressoes "K" (blocos de 256 com 8 sub-blocos de 32): Q4_K e Q5_K.
// Cada sub-bloco tem escala e minimo de 6 bits: y = d*sc*q - dmin*m.

func scaleMinK4(j int, q []byte) (byte, byte) {
	if j < 4 {
		return q[j] & 63, q[j+4] & 63
	}
	return (q[j+4] & 0xF) | ((q[j-4] >> 6) << 4), (q[j+4] >> 4) | ((q[j] >> 6) << 4)
}

func dequantQ4K(row []byte, out []float32) {
	for b := 0; b < len(out)/256; b++ {
		blk := row[b*144 : b*144+144]
		d, dmin := f16(blk), f16(blk[2:])
		sc := blk[4:16]
		qs := blk[16:144]
		y := out[b*256:]
		for c := 0; c < 4; c++ {
			s1, m1 := scaleMinK4(2*c, sc)
			s2, m2 := scaleMinK4(2*c+1, sc)
			d1, mm1 := d*float32(s1), dmin*float32(m1)
			d2, mm2 := d*float32(s2), dmin*float32(m2)
			q := qs[c*32 : c*32+32]
			o := y[c*64:]
			for l := 0; l < 32; l++ {
				o[l] = d1*float32(q[l]&0xF) - mm1
				o[l+32] = d2*float32(q[l]>>4) - mm2
			}
		}
	}
}

func dequantQ5K(row []byte, out []float32) {
	for b := 0; b < len(out)/256; b++ {
		blk := row[b*176 : b*176+176]
		d, dmin := f16(blk), f16(blk[2:])
		sc := blk[4:16]
		qh := blk[16:48]
		qs := blk[48:176]
		y := out[b*256:]
		for c := 0; c < 4; c++ {
			s1, m1 := scaleMinK4(2*c, sc)
			s2, m2 := scaleMinK4(2*c+1, sc)
			d1, mm1 := d*float32(s1), dmin*float32(m1)
			d2, mm2 := d*float32(s2), dmin*float32(m2)
			u1, u2 := byte(1)<<(2*c), byte(2)<<(2*c)
			q := qs[c*32 : c*32+32]
			o := y[c*64:]
			for l := 0; l < 32; l++ {
				h1, h2 := float32(0), float32(0)
				if qh[l]&u1 != 0 {
					h1 = 16
				}
				if qh[l]&u2 != 0 {
					h2 = 16
				}
				o[l] = d1*(float32(q[l]&0xF)+h1) - mm1
				o[l+32] = d2*(float32(q[l]>>4)+h2) - mm2
			}
		}
	}
}

func q8sum(x *q8) int32 { return int32(x.s[0]) + int32(x.s[1]) }

func dotQ4KGo(row []byte, xq []q8) float32 {
	var sum float32
	for b := 0; b < len(row)/144; b++ {
		blk := row[b*144 : b*144+144]
		d, dmin := f16(blk), f16(blk[2:])
		sc := blk[4:16]
		qs := blk[16:144]
		var acc, accm float32
		for c := 0; c < 4; c++ {
			s1, m1 := scaleMinK4(2*c, sc)
			s2, m2 := scaleMinK4(2*c+1, sc)
			x1, x2 := &xq[b*8+2*c], &xq[b*8+2*c+1]
			q := qs[c*32 : c*32+32]
			var i1, i2 int32
			for l := 0; l < 32; l++ {
				i1 += int32(q[l]&0xF) * int32(x1.qs[l])
				i2 += int32(q[l]>>4) * int32(x2.qs[l])
			}
			acc += x1.d*float32(int32(s1)*i1) + x2.d*float32(int32(s2)*i2)
			accm += x1.d*float32(int32(m1)*q8sum(x1)) + x2.d*float32(int32(m2)*q8sum(x2))
		}
		sum += d*acc - dmin*accm
	}
	return sum
}

func dotQ5K(row []byte, xq []q8) float32 {
	var sum float32
	for b := 0; b < len(row)/176; b++ {
		blk := row[b*176 : b*176+176]
		d, dmin := f16(blk), f16(blk[2:])
		sc := blk[4:16]
		qh := blk[16:48]
		qs := blk[48:176]
		var acc, accm float32
		for c := 0; c < 4; c++ {
			s1, m1 := scaleMinK4(2*c, sc)
			s2, m2 := scaleMinK4(2*c+1, sc)
			x1, x2 := &xq[b*8+2*c], &xq[b*8+2*c+1]
			sh1, sh2 := uint(2*c), uint(2*c+1)
			q := qs[c*32 : c*32+32]
			var i1, i2 int32
			for l := 0; l < 32; l++ {
				i1 += (int32(q[l]&0xF) | int32((qh[l]>>sh1)&1)<<4) * int32(x1.qs[l])
				i2 += (int32(q[l]>>4) | int32((qh[l]>>sh2)&1)<<4) * int32(x2.qs[l])
			}
			acc += x1.d*float32(int32(s1)*i1) + x2.d*float32(int32(s2)*i2)
			accm += x1.d*float32(int32(m1)*q8sum(x1)) + x2.d*float32(int32(m2)*q8sum(x2))
		}
		sum += d*acc - dmin*accm
	}
	return sum
}
