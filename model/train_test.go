package model

import (
	"encoding/binary"
	"math"
	"math/rand"
	"path/filepath"
	"testing"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// IA minuscula com numeros aleatorios, so para testar as contas do treino.
func tinyDecoder(seed int64, qnorm, neox bool) *Decoder {
	r := rand.New(rand.NewSource(seed))
	d, nH, nKV, hd, ff, nL, V := 32, 4, 2, 8, 48, 3, 40
	ten := func(rows, cols int, sc float32) *gguf.Tensor {
		b := make([]byte, 4*rows*cols)
		for i := 0; i < rows*cols; i++ {
			binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits((r.Float32()*2-1)*sc))
		}
		return &gguf.Tensor{Dims: []uint64{uint64(cols), uint64(rows)}, Type: gguf.TypeF32, Data: b}
	}
	vec := func(n int) []float32 {
		v := make([]float32, n)
		for i := range v {
			v[i] = 1 + (r.Float32()-0.5)*0.4
		}
		return v
	}
	m := &Decoder{arch: "llama", Pool: NewPool(4), nEmbd: d, nHead: nH, nKV: nKV, hd: hd, nFF: ff,
		nLayer: nL, nVocab: V, ctx: 64, ropeDim: hd, ropeBase: 10000, neox: neox, eps: 1e-5}
	m.tokEmbd, m.output, m.outNorm = ten(V, d, 1), ten(V, d, 0.5), vec(d)
	m.layers = make([]dlayer, nL)
	for i := range m.layers {
		L := &m.layers[i]
		L.attnNorm, L.ffnNorm = vec(d), vec(d)
		if qnorm {
			L.qNorm, L.kNorm = vec(hd), vec(hd)
		}
		L.wq, L.wk, L.wv = ten(nH*hd, d, 0.4), ten(nKV*hd, d, 0.4), ten(nKV*hd, d, 0.4)
		L.wo = ten(d, nH*hd, 0.3)
		L.wgate, L.wup, L.wdown = ten(ff, d, 0.3), ten(ff, d, 0.3), ten(d, ff, 0.3)
	}
	m.setup()
	return m
}

func tinyExample(r *rand.Rand, T, V, from int) Example {
	ex := Example{IDs: make([]int32, T), Mask: make([]bool, T)}
	for t := range ex.IDs {
		ex.IDs[t] = int32(r.Intn(V))
		ex.Mask[t] = t >= from
	}
	return ex
}

func TestLoraGradiente(t *testing.T) {
	for _, c := range []struct{ qnorm, neox bool }{{false, false}, {true, true}} {
		m := tinyDecoder(1, c.qnorm, c.neox)
		l, err := NewLora(m, 4, 8, 2, 2)
		if err != nil {
			t.Fatal(err)
		}
		r := rand.New(rand.NewSource(3))
		for _, ly := range l.Layers {
			for _, lm := range ly {
				for i := range lm.B {
					lm.B[i] = (r.Float32()*2 - 1) * 0.3
				}
			}
		}
		tr, err := NewTrainer(m, l, 0)
		if err != nil {
			t.Fatal(err)
		}
		ex := tinyExample(r, 12, m.nVocab, 4)
		n, _ := tr.check(ex)
		tr.Prepare(&ex)
		tr.run(ex, 1/float32(n), true)
		loss := func() float64 { s, k := tr.run(ex, 0, false); return s / float64(k) }
		bad := 0
		for k := 0; k < 40; k++ {
			li, tg := r.Intn(len(l.Layers)), r.Intn(nTargets)
			p, g := l.Layers[li][tg].A, tr.grad[li][tg].A
			if k%2 == 1 {
				p, g = l.Layers[li][tg].B, tr.grad[li][tg].B
			}
			i := r.Intn(len(p))
			const eps = 1e-2
			old := p[i]
			p[i] = old + eps
			lp := loss()
			p[i] = old - eps
			lm := loss()
			p[i] = old
			num := (lp - lm) / (2 * eps)
			if math.Abs(num-float64(g[i])) > 2e-3+0.05*math.Max(math.Abs(num), math.Abs(float64(g[i]))) {
				bad++
				t.Logf("qnorm=%v camada %d alvo %d: numerico %.5f, calculado %.5f", c.qnorm, li, tg, num, g[i])
			}
		}
		if bad > 0 {
			t.Fatalf("%d gradientes errados", bad)
		}
	}
}

// O que o treino calcula tem que bater com a conversa normal (token a token).
func TestLoraIgualNaConversa(t *testing.T) {
	m := tinyDecoder(5, true, false)
	l, _ := NewLora(m, 4, 8, 2, 6)
	r := rand.New(rand.NewSource(7))
	for _, ly := range l.Layers {
		for _, lm := range ly {
			for i := range lm.B {
				lm.B[i] = (r.Float32()*2 - 1) * 0.3
			}
		}
	}
	tr, _ := NewTrainer(m, l, 0)
	ex := tinyExample(r, 10, m.nVocab, 1)
	want, _ := tr.Loss(ex)
	m.Reset()
	var sum float64
	for t0 := 0; t0+1 < len(ex.IDs); t0++ {
		lg, err := m.Forward(ex.IDs[t0], true)
		if err != nil {
			t.Fatal(err)
		}
		mx := lg[0]
		for _, v := range lg {
			mx = max(mx, v)
		}
		var s float64
		for _, v := range lg {
			s += math.Exp(float64(v - mx))
		}
		sum += math.Log(s) - float64(lg[ex.IDs[t0+1]]-mx)
	}
	got := sum / float64(len(ex.IDs)-1)
	if math.Abs(got-float64(want)) > 1e-2*math.Abs(got) {
		t.Fatalf("conversa %.5f, treino %.5f", got, want)
	}
}

func TestTreinoAprende(t *testing.T) {
	m := tinyDecoder(9, false, false)
	l, _ := NewLora(m, 8, 16, 2, 1)
	tr, _ := NewTrainer(m, l, 1e-2)
	ex := tinyExample(rand.New(rand.NewSource(4)), 16, m.nVocab, 6)
	first, _ := tr.Step([]Example{ex})
	var last float32
	for i := 0; i < 40; i++ {
		last, _ = tr.Step([]Example{ex})
	}
	if last > first*0.5 {
		t.Fatalf("perda %.3f -> %.3f: nao aprendeu", first, last)
	}
}

func TestLoraArquivo(t *testing.T) {
	m := tinyDecoder(2, false, false)
	l, _ := NewLora(m, 4, 8, 2, 1)
	l.Layers[1][tDown].B[3] = 0.25
	p := filepath.Join(t.TempDir(), "x.lora")
	if err := l.Save(p); err != nil {
		t.Fatal(err)
	}
	l2, err := LoadLora(p)
	if err != nil {
		t.Fatal(err)
	}
	if l2.From != l.From || l2.Layers[1][tDown].B[3] != 0.25 || l2.Layers[0][tQ].A[5] != l.Layers[0][tQ].A[5] {
		t.Fatal("arquivo nao voltou igual")
	}
	if err := m.SetLora(l2); err != nil {
		t.Fatal(err)
	}
}
