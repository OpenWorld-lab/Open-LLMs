package model

import (
	"math"
	"math/rand/v2"
	"sort"
)

type Sampler struct {
	Temp float32
	TopK int
	TopP float32
	rng  *rand.Rand
	idx  []int32
}

func NewSampler(temp float32, topK int, topP float32, seed uint64) *Sampler {
	return &Sampler{Temp: temp, TopK: topK, TopP: topP, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func argmax(l []float32) int32 {
	best := 0
	for i, v := range l {
		if v > l[best] {
			best = i
		}
	}
	return int32(best)
}

func (s *Sampler) Sample(logits []float32) int32 {
	if s.Temp <= 0 {
		return argmax(logits)
	}
	k := s.TopK
	if k <= 0 || k > len(logits) {
		k = len(logits)
	}
	if cap(s.idx) < len(logits) {
		s.idx = make([]int32, len(logits))
	}
	idx := s.idx[:len(logits)]
	for i := range idx {
		idx[i] = int32(i)
	}
	if k < len(logits) {
		// selecao parcial: k maiores
		sort.Slice(idx, func(a, b int) bool { return logits[idx[a]] > logits[idx[b]] })
	}
	idx = idx[:k]
	maxv := logits[idx[0]]
	probs := make([]float64, k)
	var sum float64
	for i, id := range idx {
		p := math.Exp(float64((logits[id] - maxv) / s.Temp))
		probs[i] = p
		sum += p
	}
	cut := k
	if s.TopP > 0 && s.TopP < 1 {
		var acc float64
		for i := range probs {
			acc += probs[i] / sum
			if acc >= float64(s.TopP) {
				cut = i + 1
				break
			}
		}
	}
	var total float64
	for i := 0; i < cut; i++ {
		total += probs[i]
	}
	r := s.rng.Float64() * total
	for i := 0; i < cut; i++ {
		r -= probs[i]
		if r <= 0 {
			return idx[i]
		}
	}
	return idx[cut-1]
}
