package model

import (
	"encoding/binary"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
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
	s  [2]int16 // soma de cada metade (usada pelas compressoes K)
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
		var s0, s1 int16
		for j, v := range xs {
			q := int8(math.Round(float64(v * id)))
			out[b].qs[j] = q
			if j < 16 {
				s0 += int16(q)
			} else {
				s1 += int16(q)
			}
		}
		out[b].s = [2]int16{s0, s1}
	}
}

// ---------- produtos escalares por tipo ----------

// dotQ4_0 pode ser trocado por uma versao SIMD no init().
var (
	dotQ4_0 = dotQ4_0Go
	dotQ8_0 = dotQ8_0Go
	dotQ4K  = dotQ4KGo
	dotQ6K  = dotQ6KGo
)

func dotQ4_0Go(row []byte, xq []q8) float32 {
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

// Q5_0: blocos de 32 com escala F16, 4 bytes com o 5o bit e 16 bytes de 4 bits.
func q5_0(blk []byte, j int) (int32, int32) {
	qh := binary.LittleEndian.Uint32(blk[2:6])
	v := blk[6+j]
	lo := int32(v&15) | int32((qh>>uint(j))<<4&0x10)
	hi := int32(v>>4) | int32((qh>>uint(j+12))&0x10)
	return lo - 16, hi - 16
}

func dotQ5_0(row []byte, xq []q8) float32 {
	var sum float32
	for b := range xq {
		blk := row[b*22 : b*22+22]
		y := &xq[b].qs
		var s int32
		for j := 0; j < 16; j++ {
			lo, hi := q5_0(blk, j)
			s += lo*int32(y[j]) + hi*int32(y[j+16])
		}
		sum += f16(blk) * xq[b].d * float32(s)
	}
	return sum
}

// fastQ8 troca um tensor Q5_0 por Q8_0 com os mesmos numeros (sem perda):
// o Q8_0 tem o caminho rapido (AVX2), ao custo de 50% mais RAM nesse tensor.
func fastQ8(t *gguf.Tensor) *gguf.Tensor {
	if t == nil || t.Type != gguf.TypeQ5_0 {
		return t
	}
	nb := int(t.NumElements() / 32)
	data := make([]byte, nb*34)
	for b := 0; b < nb; b++ {
		src, dst := t.Data[b*22:], data[b*34:]
		dst[0], dst[1] = src[0], src[1] // a mesma escala F16
		for j := 0; j < 16; j++ {
			lo, hi := q5_0(src, j)
			dst[2+j], dst[2+j+16] = byte(int8(lo)), byte(int8(hi))
		}
	}
	return &gguf.Tensor{Name: t.Name, Dims: t.Dims, Type: gguf.TypeQ8_0, Data: data}
}

func dotQ8_0Go(row []byte, xq []q8) float32 {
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

func dotQ6KGo(row []byte, xq []q8) float32 {
	var sum float32
	for b := 0; b < len(row)/210; b++ {
		blk := row[b*210 : b*210+210]
		ql := blk[0:128]
		qh := blk[128:192]
		sc := blk[192:208]
		d := f16(blk[208:])
		var isum [16]int32
		for n := 0; n < 2; n++ {
			l0, h0 := ql[n*64:n*64+64], qh[n*32:n*32+32]
			xb := xq[b*8+n*4 : b*8+n*4+4]
			y0, y1, y2, y3 := &xb[0].qs, &xb[1].qs, &xb[2].qs, &xb[3].qs
			for l := 0; l < 32; l++ {
				is := n*8 + l/16
				a, c, h := l0[l], l0[l+32], h0[l]
				isum[is+0] += (int32(a&0xF|(h&3)<<4) - 32) * int32(y0[l])
				isum[is+2] += (int32(c&0xF|((h>>2)&3)<<4) - 32) * int32(y1[l])
				isum[is+4] += (int32(a>>4|((h>>4)&3)<<4) - 32) * int32(y2[l])
				isum[is+6] += (int32(c>>4|((h>>6)&3)<<4) - 32) * int32(y3[l])
			}
		}
		for s := 0; s < 16; s++ {
			sum += d * xq[b*8+s/2].d * float32(int8(sc[s])) * float32(isum[s])
		}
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
	case gguf.TypeQ5_0:
		for b := 0; b < len(out)/32; b++ {
			blk := row[b*22:]
			d := f16(blk)
			for j := 0; j < 16; j++ {
				lo, hi := q5_0(blk, j)
				out[b*32+j] = float32(lo) * d
				out[b*32+j+16] = float32(hi) * d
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
	case gguf.TypeQ4_K:
		dequantQ4K(row, out)
	case gguf.TypeQ5_K:
		dequantQ5K(row, out)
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

// Pool mantem goroutines fixas e divide o trabalho em pedacos pequenos
// pegos por contador atomico: nucleos rapidos (P) pegam mais pedacos que
// os lentos (E), em vez de todo mundo esperar o mais lento.
type Pool struct {
	n     int
	jobs  chan *job
	aux   aux
	batch batchScratch
}

// aux guarda, por bloco de x, a escala e as somas ja multiplicadas, para
// as rotinas SIMD das compressoes K nao precisarem recalcular a cada linha.
type aux struct {
	d, dsum []float32 // por bloco de 32
	d2, dh  []float32 // por metade (16)
}

// versoes de linha inteira (SIMD), definidas no init de cada arquitetura
// dotF16 faz o produto de uma linha F16 com x em float (SIMD no init)
var dotF16 = func(row []byte, x []float32) float32 {
	var s float32
	for i, v := range x {
		s += f16(row[2*i:]) * v
	}
	return s
}

var rowQ4K, rowQ5K, rowQ6K func(row []byte, xq []q8, a *aux) float32

func (p *Pool) prepAux(xq []q8) *aux {
	a := &p.aux
	n := len(xq)
	if cap(a.d) < n {
		a.d, a.dsum = make([]float32, n), make([]float32, n)
		a.d2, a.dh = make([]float32, 2*n), make([]float32, 2*n)
	}
	a.d, a.dsum, a.d2, a.dh = a.d[:n], a.dsum[:n], a.d2[:2*n], a.dh[:2*n]
	for b := range xq {
		d := xq[b].d
		s0, s1 := float32(xq[b].s[0]), float32(xq[b].s[1])
		a.d[b], a.dsum[b] = d, d*(s0+s1)
		a.d2[2*b], a.d2[2*b+1] = d, d
		a.dh[2*b], a.dh[2*b+1] = d*s0, d*s1
	}
	return a
}

type job struct {
	n, chunk int
	next     atomic.Int64
	fn       func(lo, hi int)
	wg       sync.WaitGroup
}

func (j *job) run() {
	for {
		lo := int(j.next.Add(int64(j.chunk))) - j.chunk
		if lo >= j.n {
			return
		}
		j.fn(lo, min(lo+j.chunk, j.n))
	}
}

func NewPool(n int) *Pool {
	if n <= 0 {
		n = runtime.NumCPU()
	}
	p := &Pool{n: n, jobs: make(chan *job, n)}
	for i := 0; i < n-1; i++ {
		go func() {
			for j := range p.jobs {
				j.run()
				j.wg.Done()
			}
		}()
	}
	return p
}

// For divide [0,n) em pedacos e roda fn em paralelo.
func (p *Pool) For(n int, fn func(lo, hi int)) {
	if p.n == 1 || n < 8 {
		fn(0, n)
		return
	}
	chunk := max(1, n/(p.n*16))
	j := &job{n: n, chunk: chunk, fn: fn}
	j.wg.Add(p.n - 1)
	for i := 0; i < p.n-1; i++ {
		p.jobs <- j
	}
	j.run()
	j.wg.Wait()
}

// Matvec: out[r] = linha_r(W) . x, para todas as linhas de W.
// xq e um buffer de trabalho com len(x)/32 blocos.
func (p *Pool) Matvec(w *gguf.Tensor, x []float32, xq []q8, out []float32) {
	cols := w.Cols()
	rows := w.Rows()
	switch w.Type {
	case gguf.TypeQ4_0, gguf.TypeQ5_0, gguf.TypeQ8_0, gguf.TypeQ6_K, gguf.TypeQ4_K, gguf.TypeQ5_K:
		xq = xq[:cols/32]
		quantizeQ8(x, xq)
		dot := dotQ4_0
		switch w.Type {
		case gguf.TypeQ8_0:
			dot = dotQ8_0
		case gguf.TypeQ5_0:
			dot = dotQ5_0
		case gguf.TypeQ6_K:
			dot = dotQ6K
		case gguf.TypeQ4_K:
			dot = dotQ4K
		case gguf.TypeQ5_K:
			dot = dotQ5K
		}
		var row func([]byte, []q8, *aux) float32
		switch w.Type {
		case gguf.TypeQ4_K:
			row = rowQ4K
		case gguf.TypeQ5_K:
			row = rowQ5K
		case gguf.TypeQ6_K:
			row = rowQ6K
		}
		if row != nil {
			a := p.prepAux(xq)
			p.For(rows, func(lo, hi int) {
				for r := lo; r < hi; r++ {
					out[r] = row(w.Row(r), xq, a)
				}
			})
			return
		}
		p.For(rows, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				out[r] = dot(w.Row(r), xq)
			}
		})
	case gguf.TypeF16:
		p.For(rows, func(lo, hi int) {
			for r := lo; r < hi; r++ {
				out[r] = dotF16(w.Row(r), x)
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

// ---------- cache da conversa em F16 ----------
// O cache KV guarda cada numero em 2 bytes (F16), como o llama.cpp: metade
// da RAM do F32, entao cabe o dobro de contexto.

// floatToHalf(f float32) uint16 { converte para F16 arredondando para o par mais proximo.
func floatToHalf(f float32) uint16 {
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

// putF16 grava src em dst (2 bytes por numero).
func putF16(dst []byte, src []float32) {
	_ = dst[2*len(src)-1]
	for i, v := range src {
		binary.LittleEndian.PutUint16(dst[2*i:], floatToHalf(v))
	}
}

// axpyF16 faz out += w * row, com row em F16 (SIMD no init).
var axpyF16 = func(out []float32, w float32, row []byte) {
	for i := range out {
		out[i] += w * f16(row[2*i:])
	}
}
