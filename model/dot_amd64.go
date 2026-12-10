//go:build amd64

package model

import (
	"unsafe"

	"golang.org/x/sys/cpu"
)

//go:noescape
func dotQ4_0AVX2(row *byte, xq *q8, nb int) float32

//go:noescape
func dotQ8_0AVX2(row *byte, xq *q8, nb int) float32

//go:noescape
func q4kBlockAVX2(qs *byte, xq *q8, out *int32)

//go:noescape
func q6kBlockAVX2(ql, qh *byte, xq *q8, out *int32)

//go:noescape
func dotQ4KRowAVX2(row *byte, xq *q8, xd, xdsum *float32, nb int) float32

//go:noescape
func dotQ5KRowAVX2(row *byte, xq *q8, xd, xdsum *float32, nb int) float32

//go:noescape
func dotQ6KRowAVX2(row *byte, xq *q8, xd2, xdh *float32, nb int) float32

//go:noescape
func dotQ4KRow4AVX2(row *byte, xq *q8, xstride int, aux *float32, astride int, nb int, out *float32)

//go:noescape
func dotF16AVX2(row *byte, x *float32, n int) float32

//go:noescape
func axpyF16AVX2(out *float32, row *byte, w float32, n int)

var hasAVX2 = cpu.X86.HasAVX2 && cpu.X86.HasFMA

func init() {
	if !hasAVX2 {
		return
	}
	dotQ4_0 = func(row []byte, xq []q8) float32 {
		if len(xq) == 0 {
			return 0
		}
		_ = row[len(xq)*18-1]
		return dotQ4_0AVX2(unsafe.SliceData(row), &xq[0], len(xq))
	}
	dotQ8_0 = func(row []byte, xq []q8) float32 {
		if len(xq) == 0 {
			return 0
		}
		_ = row[len(xq)*34-1]
		return dotQ8_0AVX2(unsafe.SliceData(row), &xq[0], len(xq))
	}
	dotQ4K = dotQ4KAVX2
	dotQ6K = dotQ6KAVX2
	rowQ4K = func(row []byte, xq []q8, a *aux) float32 {
		nb := len(row) / 144
		_, _ = xq[nb*8-1], a.dsum[nb*8-1]
		return dotQ4KRowAVX2(&row[0], &xq[0], &a.d[0], &a.dsum[0], nb)
	}
	dotF16 = func(row []byte, x []float32) float32 {
		n := len(x) &^ 7
		var s float32
		if n > 0 {
			_ = row[2*n-1]
			s = dotF16AVX2(&row[0], &x[0], n)
		}
		for i := n; i < len(x); i++ {
			s += f16(row[2*i:]) * x[i]
		}
		return s
	}
	axpyF16 = func(out []float32, w float32, row []byte) {
		n := len(out) &^ 7
		if n > 0 {
			_ = row[2*n-1]
			axpyF16AVX2(&out[0], &row[0], w, n)
		}
		for i := n; i < len(out); i++ {
			out[i] += w * f16(row[2*i:])
		}
	}
	rowQ4K4 = func(row []byte, xq []q8, xs int, a []float32, as int, out *[4]float32) {
		nb := len(row) / 144
		_, _ = xq[3*xs+nb*8-1], a[3*as+nb*16-1]
		dotQ4KRow4AVX2(&row[0], &xq[0], xs*int(unsafe.Sizeof(q8{})), &a[0], as*4, nb, &out[0])
	}
	rowQ5K = func(row []byte, xq []q8, a *aux) float32 {
		nb := len(row) / 176
		_, _ = xq[nb*8-1], a.dsum[nb*8-1]
		return dotQ5KRowAVX2(&row[0], &xq[0], &a.d[0], &a.dsum[0], nb)
	}
	rowQ6K = func(row []byte, xq []q8, a *aux) float32 {
		nb := len(row) / 210
		_, _ = xq[nb*8-1], a.dh[nb*16-1]
		return dotQ6KRowAVX2(&row[0], &xq[0], &a.d2[0], &a.dh[0], nb)
	}
}

func dotQ4KAVX2(row []byte, xq []q8) float32 {
	var sum float32
	var is [8]int32
	nb := len(row) / 144
	_ = xq[nb*8-1]
	for b := 0; b < nb; b++ {
		blk := row[b*144 : b*144+144]
		q4kBlockAVX2(&blk[16], &xq[b*8], &is[0])
		d, dmin := f16(blk), f16(blk[2:])
		sc := blk[4:16]
		var acc, accm float32
		for j := 0; j < 8; j++ {
			s, m := scaleMinK4(j, sc)
			x := &xq[b*8+j]
			acc += x.d * float32(int32(s)*is[j])
			accm += x.d * float32(int32(m)*q8sum(x))
		}
		sum += d*acc - dmin*accm
	}
	return sum
}

func dotQ6KAVX2(row []byte, xq []q8) float32 {
	var sum float32
	var is [16]int32
	nb := len(row) / 210
	_ = xq[nb*8-1]
	for b := 0; b < nb; b++ {
		blk := row[b*210 : b*210+210]
		q6kBlockAVX2(&blk[0], &blk[128], &xq[b*8], &is[0])
		sc := blk[192:208]
		var acc float32
		for n := 0; n < 2; n++ {
			for k := 0; k < 4; k++ {
				x := &xq[b*8+n*4+k]
				acc += x.d * float32(int32(int8(sc[n*8+2*k]))*(is[n*8+k]-32*int32(x.s[0]))+
					int32(int8(sc[n*8+2*k+1]))*(is[n*8+4+k]-32*int32(x.s[1])))
			}
		}
		sum += f16(blk[208:]) * acc
	}
	return sum
}
