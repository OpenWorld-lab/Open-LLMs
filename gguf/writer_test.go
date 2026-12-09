package gguf

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"
)

func TestWriteRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.gguf")
	a := make([]byte, 3*34) // 3 blocos Q8_0
	for i := range a {
		a[i] = byte(i)
	}
	b := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	err := Write(p, []KV{
		{Key: "general.architecture", Val: "teste"},
		{Key: "teste.block_count", Val: uint32(2)},
		{Key: "teste.eps", Val: float32(1e-6)},
		{Key: "tokenizer.ggml.tokens", Val: []string{"a", "b", "c"}},
		{Key: "tokenizer.ggml.token_type", Val: []int32{1, 1, 3}},
		{Key: "flag", Val: true},
	}, []WTensor{
		{Name: "x", Dims: []uint64{32, 3}, Type: TypeQ8_0, Fill: func(w io.Writer) error { _, err := w.Write(a); return err }},
		{Name: "y", Dims: []uint64{2}, Type: TypeF32, Fill: func(w io.Writer) error { _, err := w.Write(b); return err }},
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if g.String("general.architecture") != "teste" || g.Int("teste.block_count", 0) != 2 {
		t.Fatalf("metadados errados: %v", g.Meta)
	}
	if f := g.Float("teste.eps", 0); f < 0.9e-6 || f > 1.1e-6 {
		t.Errorf("eps = %v", f)
	}
	if s := g.Strings("tokenizer.ggml.tokens"); len(s) != 3 || s[2] != "c" {
		t.Errorf("tokens = %v", s)
	}
	if !bytes.Equal(g.Tensors["x"].Data, a) || !bytes.Equal(g.Tensors["y"].Data, b) {
		t.Error("dados dos tensores nao conferem")
	}
	if g.Tensors["x"].Rows() != 3 {
		t.Errorf("rows = %d", g.Tensors["x"].Rows())
	}
}
