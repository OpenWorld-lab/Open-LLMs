package model

import (
	"encoding/binary"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// f16 -> f32 por tabela (65536 entradas).
var f16tab [65536]float32

func init() {
	for i := range f16tab {
		f16tab[i] = halfToFloat(uint16(i))
	}
}

func halfToFloat(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff
	switch {
	case exp == 0 && mant == 0:
		return math.Float32frombits(sign)
	case exp == 0: // subnormal
		for mant&0x400 == 0 {
			mant <<= 1
			exp--
		}
		exp++
		mant &= 0x3ff
	case exp == 31:
		return math.Float32frombits(sign | 0x7f800000 | mant<<13)
	}
	return math.Float32frombits(sign | (exp+112)<<23 | mant<<13)
}

func f16(b []byte) float32 { return f16tab[binary.LittleEndian.Uint16(b)] }

// floats32 reinterpreta bytes de um tensor F32 como []float32 (sem copia).
func floats32(b []byte) []float32 {
	if len(b) == 0 {
		return nil
	}
	return unsafe.Slice((*float32)(unsafe.Pointer(&b[0])), len(b)/4)
}

// ---------- ativacoes quantizadas em Q8 (blocos de 32) ----------

type q8 struct {
	d  float32
	qs [32]int8
}

func quantizeQ8(x []float32, out []q8) {
	for b := range out {
		xs := x[b*32 : b*32+32]
		var amax float32
		for _, v := range xs {
			if v < 0 {
				v = -v
			}
			if v > amax {
				amax = v
			}
		}
		d := amax / 127
		out[b].d = d
		var id float32
		if d != 0 {
			id = 1 / d
		}
		for j, v := range xs {
			out[b].qs[j] = int8(math.Round(float64(v * id)))
		}
	}
}

// ---------- produtos escalares por tipo ----------

func dotQ4_0(row []byte, xq []q8) float32 {
	var sum float32
	for b := range xq {
		blk := row[b*18 : b*18+18]
		d := f16(blk)
		qs := blk[2:18]
		y := &xq[b].qs
		var s int32
		for j := 0; j < 16; j++ {
			v := qs[j]
			s += (int32(v&15) - 8) * int32(y[j])
			s += (int32(v>>4) - 8) * int32(y[j+16])
		}
		sum += d * xq[b].d * float32(s)
	}
	return sum
}

func dotQ8_0(row []byte, xq []q8) float32 {
	var sum float32
	for b := range xq {
		blk := row[b*34 : b*34+34]
		d := f16(blk)
		y := &xq[b].qs
		var s int32
		for j := 0; j < 32; j++ {
			s += int32(int8(blk[2+j])) * int32(y[j])
		}
		sum += d * xq[b].d * float32(s)
	}
	return sum
}

// dequantRow converte uma linha quantizada inteira para float32.
func dequantRow(t gguf.GGMLType, row []byte, out []float32) {
	switch t {
	case gguf.TypeF32:
		copy(out, floats32(row))
	case gguf.TypeF16:
		for i := range out {
			out[i] = f16(row[i*2:])
		}
	case gguf.TypeBF16:
		for i := range out {
			out[i] = math.Float32frombits(uint32(binary.LittleEndian.Uint16(row[i*2:])) << 16)
		}
	case gguf.TypeQ4_0:
		for b := 0; b < len(out)/32; b++ {
			blk := row[b*18:]
			d := f16(blk)
			for j := 0; j < 16; j++ {
				v := blk[2+j]
				out[b*32+j] = float32(int32(v&15)-8) * d
				out[b*32+j+16] = float32(int32(v>>4)-8) * d
			}
		}
	case gguf.TypeQ8_0:
		for b := 0; b < len(out)/32; b++ {
			blk := row[b*34:]
			d := f16(blk)
			for j := 0; j < 32; j++ {
				out[b*32+j] = float32(int8(blk[2+j])) * d
			}
		}
	case gguf.TypeQ6_K:
		for b := 0; b < len(out)/256; b++ {
			blk := row[b*210:]
			ql := blk[0:128]
			qh := blk[128:192]
			sc := blk[192:208]
			d := f16(blk[208:])
			y := out[b*256:]
			for n := 0; n < 2; n++ {
				l0, h0, s0, y0 := ql[n*64:], qh[n*32:], sc[n*8:], y[n*128:]
				for l := 0; l < 32; l++ {
					is := l / 16
					q1 := int32(l0[l]&0xF|((h0[l]>>0)&3)<<4) - 32
					q2 := int32(l0[l+32]&0xF|((h0[l]>>2)&3)<<4) - 32
					q3 := int32(l0[l]>>4|((h0[l]>>4)&3)<<4) - 32
					q4 := int32(l0[l+32]>>4|((h0[l]>>6)&3)<<4) - 32
					y0[l] = d * float32(int8(s0[is+0])) * float32(q1)
					y0[l+32] = d * float32(int8(s0[is+2])) * float32(q2)
					y0[l+64] = d * float32(int8(s0[is+4])) * float32(q3)
					y0[l+96] = d * float32(int8(s0[is+6])) * float32(q4)
				}
			}
		}
	default:
		panic("dequant: tipo nao suportado: " + t.String())
	}
}

// ---------- pool de threads ----------

type Pool struct{ n int }

func NewPool(n int) *Pool {
	if n <= 0 {
		n = runtime.NumCPU()
	}
	return &Pool{n: n}
}

// For divide [0,n) em pedacos e roda fn em paralelo.
func (p *Pool) For(n int, fn func(lo, hi int)) {
	w := p.n
	if n < w*4 {
		fn(0, n)
		return
	}
	chunk := (n + w - 1) / w
	var wg sync.WaitGroup
	for lo := 0; lo < n; lo += chunk {
		hi := min(lo+chunk, n)
		wg.Add(1)
		go func(lo, hi int) {
			fn(lo, hi)
			wg.Done()
		}(lo, hi)
	}
	wg.Wait()
}

// Matvec: out[r] = linha_r(W) . x, para todas as linhas de W.
// xq e um buffer de trabalho com len(x)/32 blocos.
func (p *Pool) Matvec(w *gguf.Tensor, x []float32, xq []q8, out []float32) {
	cols := w.Cols()
	rows := w.Rows()
	switch w.Type {
	case gguf.TypeQ4_0, gguf.TypeQ8_0:
		xq = xq[:cols/32]
		quantizeQ8(x, xq)
		dot := dotQ4_0
		if w.Type == gguf.TypeQ8_0 {
			dot = dotQ8_0
		}
		p.For(rows, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				out[r] = dot(w.Row(r), xq)
			}
		})
	default:
		// caminho generico: desquantiza a linha e faz o produto em float
		p.For(rows, func(lo, hi int) {
			buf := make([]float32, cols)
			for r := lo; r < hi; r++ {
				dequantRow(w.Type, w.Row(r), buf)
				var s float32
				for i, v := range buf {
					s += v * x[i]
				}
				out[r] = s
			}
		})
	}
}
