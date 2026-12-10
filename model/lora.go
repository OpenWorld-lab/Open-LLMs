package model

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
)

// Alvos do LoRA em cada camada.
const (
	tQ = iota
	tK
	tV
	tO
	tGate
	tUp
	tDown
	nTargets
)

type loraMat struct {
	In, Out int
	A, B    []float32 // A: Rank x In; B: Out x Rank
}

// Lora sao pecinhas pequenas e treinaveis somadas as matrizes congeladas das
// ultimas camadas: y = W x + escala * B (A x). O arquivo da IA nao muda.
type Lora struct {
	Rank   int
	Alpha  float32
	From   int // primeira camada com LoRA (as de cima ate o fim)
	Layers [][nTargets]*loraMat
}

// Scale e o peso das pecinhas na soma.
func (l *Lora) Scale() float32 { return l.Alpha / float32(l.Rank) }

func (l *Lora) mat(li, t int) *loraMat {
	if l == nil || li < l.From || li-l.From >= len(l.Layers) {
		return nil
	}
	return l.Layers[li-l.From][t]
}

// apply: y += s * B (A x); u tem Rank posicoes.
func (lm *loraMat) apply(x, y []float32, s float32, u []float32) {
	r := len(lm.A) / lm.In
	for j := 0; j < r; j++ {
		u[j] = dot32(lm.A[j*lm.In:(j+1)*lm.In], x) * s
	}
	for o := 0; o < lm.Out; o++ {
		b := lm.B[o*r : (o+1)*r]
		var acc float32
		for j, v := range b {
			acc += v * u[j]
		}
		y[o] += acc
	}
}

func dot32(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}

func axpy32(y []float32, a float32, x []float32) {
	x = x[:len(y)]
	for i := range y {
		y[i] += a * x[i]
	}
}

// dims de cada alvo: entrada e saida
func (m *Decoder) targetDims(t int) (in, out int) {
	nq, kv := m.nHead*m.hd, m.nKV*m.hd
	switch t {
	case tQ:
		return m.nEmbd, nq
	case tK, tV:
		return m.nEmbd, kv
	case tO:
		return nq, m.nEmbd
	case tGate, tUp:
		return m.nEmbd, m.nFF
	default:
		return m.nFF, m.nEmbd
	}
}

// Trainable diz se da para treinar (e usar LoRA) nesta IA.
func (m *Decoder) Trainable() error {
	for i := range m.layers {
		L := &m.layers[i]
		if L.wqkv != nil || L.wgate == nil {
			return fmt.Errorf("o treino ainda nao funciona com a arquitetura %q", m.arch)
		}
	}
	return nil
}

// Layers e quantas camadas a IA tem.
func (m *Decoder) Layers() int { return m.nLayer }

// NewLora cria pecinhas zeradas (a IA continua igual) nas ultimas camadas.
func NewLora(m *Decoder, rank int, alpha float32, layers int, seed int64) (*Lora, error) {
	if err := m.Trainable(); err != nil {
		return nil, err
	}
	if rank < 1 || rank > 256 {
		return nil, fmt.Errorf("posto %d fora de 1..256", rank)
	}
	layers = min(max(layers, 1), m.nLayer)
	r := rand.New(rand.NewSource(seed))
	l := &Lora{Rank: rank, Alpha: alpha, From: m.nLayer - layers, Layers: make([][nTargets]*loraMat, layers)}
	for i := range l.Layers {
		for t := 0; t < nTargets; t++ {
			in, out := m.targetDims(t)
			lm := &loraMat{In: in, Out: out, A: make([]float32, rank*in), B: make([]float32, out*rank)}
			// como no LoRA original: A pequeno e aleatorio, B zerado
			lim := float32(1 / math.Sqrt(float64(in)))
			for k := range lm.A {
				lm.A[k] = (2*r.Float32() - 1) * lim
			}
			l.Layers[i][t] = lm
		}
	}
	return l, nil
}

// SetLora liga (ou desliga, com nil) as pecinhas nas respostas.
func (m *Decoder) SetLora(l *Lora) error {
	if l == nil {
		m.lora = nil
		return nil
	}
	if err := m.Trainable(); err != nil {
		return err
	}
	if l.From < 0 || l.From+len(l.Layers) != m.nLayer {
		return errors.New("o LoRA e de outra IA (numero de camadas diferente)")
	}
	for _, ly := range l.Layers {
		for t, lm := range ly {
			in, out := m.targetDims(t)
			if lm == nil || lm.In != in || lm.Out != out {
				return errors.New("o LoRA e de outra IA (tamanhos diferentes)")
			}
		}
	}
	m.lora = l
	m.lu = make([]float32, l.Rank)
	return nil
}

func (m *Decoder) addLora(li, t int, x, y []float32) {
	if lm := m.lora.mat(li, t); lm != nil {
		lm.apply(x, y, m.lora.Scale(), m.lu)
	}
}

type loraHeader struct {
	Rank   int     `json:"posto"`
	Alpha  float32 `json:"alfa"`
	From   int     `json:"de"`
	Layers int     `json:"camadas"`
	Embd   int     `json:"embd"`
	FF     int     `json:"ff"`
	Q      int     `json:"q"`
	KV     int     `json:"kv"`
}

const loraMagic = "OPEN-LLMS-LORA 1\n"

// Save grava as pecinhas num arquivo (cabecalho JSON + numeros float32).
func (l *Lora) Save(path string) error {
	if len(l.Layers) == 0 {
		return errors.New("LoRA vazio")
	}
	f0 := l.Layers[0]
	h := loraHeader{Rank: l.Rank, Alpha: l.Alpha, From: l.From, Layers: len(l.Layers),
		Embd: f0[tQ].In, FF: f0[tDown].In, Q: f0[tQ].Out, KV: f0[tK].Out}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	hb, _ := json.Marshal(h)
	w.WriteString(loraMagic)
	w.Write(hb)
	w.WriteByte('\n')
	for _, ly := range l.Layers {
		for _, lm := range ly {
			binary.Write(w, binary.LittleEndian, lm.A)
			binary.Write(w, binary.LittleEndian, lm.B)
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// LoadLora le um arquivo gravado por Save.
func LoadLora(path string) (*Lora, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	magic := make([]byte, len(loraMagic))
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != loraMagic {
		return nil, errors.New("nao e um arquivo de LoRA do Open-LLMs")
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var h loraHeader
	if err := json.Unmarshal(line, &h); err != nil {
		return nil, err
	}
	if h.Rank < 1 || h.Layers < 1 || h.Layers > 1024 || h.Embd < 1 || h.FF < 1 {
		return nil, errors.New("cabecalho do LoRA invalido")
	}
	l := &Lora{Rank: h.Rank, Alpha: h.Alpha, From: h.From, Layers: make([][nTargets]*loraMat, h.Layers)}
	dims := [nTargets][2]int{{h.Embd, h.Q}, {h.Embd, h.KV}, {h.Embd, h.KV}, {h.Q, h.Embd}, {h.Embd, h.FF}, {h.Embd, h.FF}, {h.FF, h.Embd}}
	for i := range l.Layers {
		for t := 0; t < nTargets; t++ {
			in, out := dims[t][0], dims[t][1]
			lm := &loraMat{In: in, Out: out, A: make([]float32, h.Rank*in), B: make([]float32, out*h.Rank)}
			if err := binary.Read(r, binary.LittleEndian, lm.A); err != nil {
				return nil, err
			}
			if err := binary.Read(r, binary.LittleEndian, lm.B); err != nil {
				return nil, err
			}
			l.Layers[i][t] = lm
		}
	}
	return l, nil
}
