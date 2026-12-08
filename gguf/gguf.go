// Package gguf le arquivos GGUF (o formato de modelos do llama.cpp):
// metadados, informacoes dos tensores e os dados via mmap, sem copiar.
package gguf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
)

// Tipos de tensor do ggml que conhecemos.
type GGMLType uint32

const (
	TypeF32  GGMLType = 0
	TypeF16  GGMLType = 1
	TypeQ4_0 GGMLType = 2
	TypeQ4_1 GGMLType = 3
	TypeQ5_0 GGMLType = 6
	TypeQ5_1 GGMLType = 7
	TypeQ8_0 GGMLType = 8
	TypeQ2_K GGMLType = 10
	TypeQ3_K GGMLType = 11
	TypeQ4_K GGMLType = 12
	TypeQ5_K GGMLType = 13
	TypeQ6_K GGMLType = 14
	TypeBF16 GGMLType = 30
)

var typeNames = map[GGMLType]string{
	TypeF32: "F32", TypeF16: "F16", TypeQ4_0: "Q4_0", TypeQ4_1: "Q4_1",
	TypeQ5_0: "Q5_0", TypeQ5_1: "Q5_1", TypeQ8_0: "Q8_0", TypeQ2_K: "Q2_K",
	TypeQ3_K: "Q3_K", TypeQ4_K: "Q4_K", TypeQ5_K: "Q5_K", TypeQ6_K: "Q6_K", TypeBF16: "BF16",
}

func (t GGMLType) String() string {
	if s, ok := typeNames[t]; ok {
		return s
	}
	return fmt.Sprintf("type%d", uint32(t))
}

// BlockInfo devolve (elementos por bloco, bytes por bloco).
func (t GGMLType) BlockInfo() (int, int, bool) {
	switch t {
	case TypeF32:
		return 1, 4, true
	case TypeF16, TypeBF16:
		return 1, 2, true
	case TypeQ4_0:
		return 32, 18, true
	case TypeQ4_1:
		return 32, 20, true
	case TypeQ5_0:
		return 32, 22, true
	case TypeQ5_1:
		return 32, 24, true
	case TypeQ8_0:
		return 32, 34, true
	case TypeQ2_K:
		return 256, 84, true
	case TypeQ3_K:
		return 256, 110, true
	case TypeQ4_K:
		return 256, 144, true
	case TypeQ5_K:
		return 256, 176, true
	case TypeQ6_K:
		return 256, 210, true
	}
	return 0, 0, false
}

type Tensor struct {
	Name   string
	Dims   []uint64 // Dims[0] e a dimensao contigua (linha)
	Type   GGMLType
	Offset uint64 // relativo ao inicio da secao de dados
	Data   []byte // fatia do mmap
}

func (t *Tensor) NumElements() uint64 {
	n := uint64(1)
	for _, d := range t.Dims {
		n *= d
	}
	return n
}

func (t *Tensor) Rows() int { return int(t.NumElements() / t.Dims[0]) }
func (t *Tensor) Cols() int { return int(t.Dims[0]) }

// RowBytes = bytes de uma linha (Dims[0] elementos).
func (t *Tensor) RowBytes() int {
	be, bb, _ := t.Type.BlockInfo()
	return int(t.Dims[0]) / be * bb
}

func (t *Tensor) Row(i int) []byte {
	rb := t.RowBytes()
	return t.Data[i*rb : (i+1)*rb]
}

type File struct {
	Version  uint32
	Meta     map[string]any
	Tensors  map[string]*Tensor
	Order    []string
	mm       *mmap
	DataBase uint64
}

type reader struct {
	b   []byte
	pos uint64
	err error
}

func (r *reader) need(n uint64) []byte {
	if r.err != nil {
		return nil
	}
	if r.pos+n > uint64(len(r.b)) {
		r.err = errors.New("gguf: arquivo truncado")
		return nil
	}
	s := r.b[r.pos : r.pos+n]
	r.pos += n
	return s
}
func (r *reader) u8() uint8 {
	s := r.need(1)
	if s == nil {
		return 0
	}
	return s[0]
}
func (r *reader) u16() uint16 {
	s := r.need(2)
	if s == nil {
		return 0
	}
	return binary.LittleEndian.Uint16(s)
}
func (r *reader) u32() uint32 {
	s := r.need(4)
	if s == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(s)
}
func (r *reader) u64() uint64 {
	s := r.need(8)
	if s == nil {
		return 0
	}
	return binary.LittleEndian.Uint64(s)
}
func (r *reader) str() string {
	n := r.u64()
	if n > 1<<30 {
		r.err = errors.New("gguf: string grande demais")
		return ""
	}
	return string(r.need(n))
}

func (r *reader) value(typ uint32) any {
	switch typ {
	case 0:
		return r.u8()
	case 1:
		return int8(r.u8())
	case 2:
		return r.u16()
	case 3:
		return int16(r.u16())
	case 4:
		return r.u32()
	case 5:
		return int32(r.u32())
	case 6:
		return math.Float32frombits(r.u32())
	case 7:
		return r.u8() != 0
	case 8:
		return r.str()
	case 9:
		et := r.u32()
		n := r.u64()
		if n > 1<<28 {
			r.err = errors.New("gguf: array grande demais")
			return nil
		}
		arr := make([]any, n)
		for i := range arr {
			arr[i] = r.value(et)
			if r.err != nil {
				return nil
			}
		}
		return arr
	case 10:
		return r.u64()
	case 11:
		return int64(r.u64())
	case 12:
		return math.Float64frombits(r.u64())
	}
	r.err = fmt.Errorf("gguf: tipo de valor desconhecido %d", typ)
	return nil
}

// Open abre o arquivo via mmap e le o cabecalho.
func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	mm, err := mapFile(f, st.Size())
	if err != nil {
		return nil, err
	}
	g, err := parse(mm.data)
	if err != nil {
		mm.close()
		return nil, err
	}
	g.mm = mm
	return g, nil
}

func (g *File) Close() error {
	if g.mm != nil {
		return g.mm.close()
	}
	return nil
}

func parse(b []byte) (*File, error) {
	r := &reader{b: b}
	if string(r.need(4)) != "GGUF" {
		return nil, errors.New("gguf: nao e um arquivo GGUF")
	}
	g := &File{Meta: map[string]any{}, Tensors: map[string]*Tensor{}}
	g.Version = r.u32()
	if g.Version < 2 || g.Version > 3 {
		return nil, fmt.Errorf("gguf: versao %d nao suportada", g.Version)
	}
	nt := r.u64()
	nkv := r.u64()
	for i := uint64(0); i < nkv && r.err == nil; i++ {
		k := r.str()
		t := r.u32()
		g.Meta[k] = r.value(t)
	}
	for i := uint64(0); i < nt && r.err == nil; i++ {
		t := &Tensor{Name: r.str()}
		nd := r.u32()
		if nd > 4 {
			return nil, fmt.Errorf("gguf: tensor %s com %d dimensoes", t.Name, nd)
		}
		t.Dims = make([]uint64, nd)
		for j := range t.Dims {
			t.Dims[j] = r.u64()
		}
		t.Type = GGMLType(r.u32())
		t.Offset = r.u64()
		g.Tensors[t.Name] = t
		g.Order = append(g.Order, t.Name)
	}
	if r.err != nil {
		return nil, r.err
	}
	align := uint64(32)
	if a, ok := g.Meta["general.alignment"]; ok {
		align = uint64(toInt(a))
	}
	g.DataBase = (r.pos + align - 1) / align * align
	for _, t := range g.Tensors {
		be, bb, ok := t.Type.BlockInfo()
		if !ok {
			return nil, fmt.Errorf("gguf: tensor %s usa o tipo %s, ainda nao suportado", t.Name, t.Type)
		}
		size := t.NumElements() / uint64(be) * uint64(bb)
		start := g.DataBase + t.Offset
		if start+size > uint64(len(b)) {
			return nil, fmt.Errorf("gguf: tensor %s passa do fim do arquivo", t.Name)
		}
		t.Data = b[start : start+size]
	}
	return g, nil
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case uint8:
		return int64(x)
	case int8:
		return int64(x)
	case uint16:
		return int64(x)
	case int16:
		return int64(x)
	case uint32:
		return int64(x)
	case int32:
		return int64(x)
	case uint64:
		return int64(x)
	case int64:
		return x
	case float32:
		return int64(x)
	case float64:
		return int64(x)
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// Helpers de leitura de metadados.
func (g *File) Int(key string, def int64) int64 {
	if v, ok := g.Meta[key]; ok {
		return toInt(v)
	}
	return def
}

func (g *File) Float(key string, def float64) float64 {
	switch x := g.Meta[key].(type) {
	case float32:
		return float64(x)
	case float64:
		return x
	}
	return def
}

func (g *File) String(key string) string {
	s, _ := g.Meta[key].(string)
	return s
}

func (g *File) Strings(key string) []string {
	arr, _ := g.Meta[key].([]any)
	out := make([]string, len(arr))
	for i, v := range arr {
		out[i], _ = v.(string)
	}
	return out
}

func (g *File) Ints(key string) []int64 {
	arr, _ := g.Meta[key].([]any)
	out := make([]int64, len(arr))
	for i, v := range arr {
		out[i] = toInt(v)
	}
	return out
}

func (g *File) Floats(key string) []float32 {
	arr, _ := g.Meta[key].([]any)
	out := make([]float32, len(arr))
	for i, v := range arr {
		switch x := v.(type) {
		case float32:
			out[i] = x
		case float64:
			out[i] = float32(x)
		}
	}
	return out
}

// SortedKeys devolve as chaves de metadados em ordem.
func (g *File) SortedKeys() []string {
	ks := make([]string, 0, len(g.Meta))
	for k := range g.Meta {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
