package convert

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
)

// stTensor e um tensor dentro de um arquivo .safetensors.
type stTensor struct {
	Name  string
	DType string
	Shape []int
	file  *os.File
	off   int64 // inicio dos dados no arquivo
	size  int64
}

// stModel junta todos os .safetensors de uma pasta.
type stModel struct {
	files   []*os.File
	tensors map[string]*stTensor
}

func openSafetensors(dir string) (*stModel, error) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.safetensors"))
	if len(paths) == 0 {
		return nil, fmt.Errorf("nenhum arquivo .safetensors em %s", dir)
	}
	sort.Strings(paths)
	m := &stModel{tensors: map[string]*stTensor{}}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			m.Close()
			return nil, err
		}
		m.files = append(m.files, f)
		var n uint64
		if err := binary.Read(f, binary.LittleEndian, &n); err != nil || n > 100<<20 {
			m.Close()
			return nil, fmt.Errorf("%s: cabecalho invalido", filepath.Base(p))
		}
		hdr := make([]byte, n)
		if _, err := f.ReadAt(hdr, 8); err != nil {
			m.Close()
			return nil, err
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(hdr, &raw); err != nil {
			m.Close()
			return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		for name, r := range raw {
			if name == "__metadata__" {
				continue
			}
			var e struct {
				DType   string  `json:"dtype"`
				Shape   []int   `json:"shape"`
				Offsets []int64 `json:"data_offsets"`
			}
			if err := json.Unmarshal(r, &e); err != nil || len(e.Offsets) != 2 {
				m.Close()
				return nil, fmt.Errorf("%s: tensor %s invalido", filepath.Base(p), name)
			}
			m.tensors[name] = &stTensor{Name: name, DType: e.DType, Shape: e.Shape, file: f,
				off: 8 + int64(n) + e.Offsets[0], size: e.Offsets[1] - e.Offsets[0]}
		}
	}
	return m, nil
}

func (m *stModel) Close() {
	for _, f := range m.files {
		f.Close()
	}
}

// elems devolve o numero de elementos.
func (t *stTensor) elems() int {
	n := 1
	for _, d := range t.Shape {
		n *= d
	}
	return n
}

// float32s le o tensor inteiro como float32.
func (t *stTensor) float32s() ([]float32, error) {
	raw := make([]byte, t.size)
	if _, err := t.file.ReadAt(raw, t.off); err != nil {
		return nil, fmt.Errorf("%s: %w", t.Name, err)
	}
	n := t.elems()
	out := make([]float32, n)
	le := binary.LittleEndian
	switch t.DType {
	case "BF16":
		if len(raw) != 2*n {
			return nil, fmt.Errorf("%s: tamanho errado", t.Name)
		}
		for i := range out {
			out[i] = math.Float32frombits(uint32(le.Uint16(raw[2*i:])) << 16)
		}
	case "F16":
		if len(raw) != 2*n {
			return nil, fmt.Errorf("%s: tamanho errado", t.Name)
		}
		for i := range out {
			out[i] = f16to32(le.Uint16(raw[2*i:]))
		}
	case "F32":
		if len(raw) != 4*n {
			return nil, fmt.Errorf("%s: tamanho errado", t.Name)
		}
		for i := range out {
			out[i] = math.Float32frombits(le.Uint32(raw[4*i:]))
		}
	default:
		return nil, fmt.Errorf("%s: tipo %s nao suportado (so BF16, F16 e F32)", t.Name, t.DType)
	}
	return out, nil
}
