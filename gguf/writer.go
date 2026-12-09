package gguf

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
)

// KV e um metadado para gravar. Val pode ser string, bool, uint32, int32,
// uint64, float32, []string, []int32, []uint32, []float32 ou []bool.
type KV struct {
	Key string
	Val any
}

// WTensor e um tensor para gravar. Fill escreve exatamente os bytes do tensor.
type WTensor struct {
	Name string
	Dims []uint64 // Dims[0] e a dimensao contigua
	Type GGMLType
	Fill func(w io.Writer) error
}

// Size devolve quantos bytes o tensor ocupa.
func (t *WTensor) Size() uint64 {
	be, bb, _ := t.Type.BlockInfo()
	n := uint64(1)
	for _, d := range t.Dims {
		n *= d
	}
	return n / uint64(be) * uint64(bb)
}

const alignment = 32

type countWriter struct {
	w *bufio.Writer
	n uint64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += uint64(n)
	return n, err
}

// Write grava um arquivo GGUF v3. Os tensores sao escritos na ordem dada.
func Write(path string, kvs []KV, ts []WTensor) error {
	for i := range ts {
		be, _, ok := ts[i].Type.BlockInfo()
		if !ok || ts[i].Dims[0]%uint64(be) != 0 {
			return fmt.Errorf("gguf: tensor %s nao cabe em blocos de %s", ts[i].Name, ts[i].Type)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	w := &countWriter{w: bw}
	le := binary.LittleEndian
	u32 := func(v uint32) { binary.Write(w, le, v) }
	u64 := func(v uint64) { binary.Write(w, le, v) }
	str := func(s string) { u64(uint64(len(s))); w.Write([]byte(s)) }

	w.Write([]byte("GGUF"))
	u32(3)
	u64(uint64(len(ts)))
	u64(uint64(len(kvs)))
	for _, kv := range kvs {
		str(kv.Key)
		if err := writeValue(w, kv.Val, u32, u64, str); err != nil {
			f.Close()
			return fmt.Errorf("gguf: %s: %w", kv.Key, err)
		}
	}
	var off uint64
	for _, t := range ts {
		str(t.Name)
		u32(uint32(len(t.Dims)))
		for _, d := range t.Dims {
			u64(d)
		}
		u32(uint32(t.Type))
		u64(off)
		off += (t.Size() + alignment - 1) / alignment * alignment
	}
	pad := func() {
		for w.n%alignment != 0 {
			w.Write([]byte{0})
		}
	}
	pad()
	for _, t := range ts {
		start := w.n
		if err := t.Fill(w); err != nil {
			f.Close()
			return fmt.Errorf("gguf: tensor %s: %w", t.Name, err)
		}
		if got := w.n - start; got != t.Size() {
			f.Close()
			return fmt.Errorf("gguf: tensor %s escreveu %d bytes, esperava %d", t.Name, got, t.Size())
		}
		pad()
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func writeValue(w io.Writer, v any, u32 func(uint32), u64 func(uint64), str func(string)) error {
	le := binary.LittleEndian
	switch x := v.(type) {
	case string:
		u32(8)
		str(x)
	case bool:
		u32(7)
		b := byte(0)
		if x {
			b = 1
		}
		w.Write([]byte{b})
	case uint32:
		u32(4)
		u32(x)
	case int32:
		u32(5)
		u32(uint32(x))
	case uint64:
		u32(10)
		u64(x)
	case float32:
		u32(6)
		u32(math.Float32bits(x))
	case []string:
		u32(9)
		u32(8)
		u64(uint64(len(x)))
		for _, s := range x {
			str(s)
		}
	case []int32:
		u32(9)
		u32(5)
		u64(uint64(len(x)))
		binary.Write(w, le, x)
	case []uint32:
		u32(9)
		u32(4)
		u64(uint64(len(x)))
		binary.Write(w, le, x)
	case []float32:
		u32(9)
		u32(6)
		u64(uint64(len(x)))
		binary.Write(w, le, x)
	case []bool:
		u32(9)
		u32(7)
		u64(uint64(len(x)))
		for _, b := range x {
			c := byte(0)
			if b {
				c = 1
			}
			w.Write([]byte{c})
		}
	default:
		return fmt.Errorf("tipo %T nao suportado", v)
	}
	return nil
}
