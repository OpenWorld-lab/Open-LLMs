package model

import "math"

// Regions e em quantas faixas o que cada bloco escreve e dividido no mapa.
const Regions = 16

// Probe guarda o que cada parte da IA fez no ultimo token. Sao os numeros
// de verdade do motor (nada inventado): quanto cada bloco mudou o
// "pensamento" que passa de camada em camada e para quais palavras anteriores
// a atencao olhou. Desligada, nao custa nada.
type Probe struct {
	On bool
	// por bloco, na ordem em que rodam: 'a' atencao, 'f' rede de neuronios
	// (MLP), 'm' memoria (Mamba)
	Kinds []byte
	// por bloco: o tamanho do que o bloco escreveu dividido pelo tamanho do
	// pensamento que chegou nele
	Force []float32
	// por bloco, Regions valores: a mesma conta em cada faixa
	Regions []float32
	// por posicao da conversa: o peso medio que a atencao deu (todas as
	// cabecas de todas as camadas de atencao)
	Focus []float32
	nAtt  int

	// Capture, se ligado, recebe o pensamento depois de cada camada.
	Capture func(layer int, x []float32)
	// Steer: por camada, um vetor somado ao pensamento depois dela (o ajuste
	// de comportamento). nil ou vazio: nada.
	Steer [][]float32
}

// layerDone e chamado pelas IAs no fim de cada camada, com o pensamento.
func (p *Probe) layerDone(layer int, x []float32) {
	if layer < len(p.Steer) && p.Steer[layer] != nil {
		for i, v := range p.Steer[layer] {
			x[i] += v
		}
	}
	if p.Capture != nil {
		p.Capture(layer, x)
	}
}

// Probed e implementado pelas IAs que deixam ver o que fazem por dentro.
type Probed interface{ Probe() *Probe }

func (p *Probe) begin(pos int) {
	if !p.On {
		return
	}
	p.Kinds, p.Force, p.Regions = p.Kinds[:0], p.Force[:0], p.Regions[:0]
	if cap(p.Focus) < pos+1 {
		p.Focus = make([]float32, pos+1, 2*(pos+1))
	}
	p.Focus = p.Focus[:pos+1]
	clear(p.Focus)
	p.nAtt = 0
}

// block anota o que um bloco escreveu (o) no pensamento que chegou nele (x).
func (p *Probe) block(kind byte, o, x []float32) {
	if !p.On || len(o) == 0 {
		return
	}
	var sx float64
	for _, v := range x {
		sx += float64(v) * float64(v)
	}
	rms := math.Sqrt(sx/float64(len(x))) + 1e-6
	var so float64
	per := (len(o) + Regions - 1) / Regions
	for r := 0; r < Regions; r++ {
		lo, hi := r*per, min((r+1)*per, len(o))
		var s float64
		for _, v := range o[lo:hi] {
			s += float64(v) * float64(v)
		}
		so += s
		if hi > lo {
			p.Regions = append(p.Regions, float32(math.Sqrt(s/float64(hi-lo))/rms))
		} else {
			p.Regions = append(p.Regions, 0)
		}
	}
	p.Kinds = append(p.Kinds, kind)
	p.Force = append(p.Force, float32(math.Sqrt(so/float64(len(o)))/rms))
}

// attend soma os pesos da atencao (ja normalizados) de cada cabeca. scores
// guarda nPos pesos por cabeca (de ctx em ctx), que valem para as posicoes
// first, first+1...
func (p *Probe) attend(scores []float32, ctx, nHead, nPos, first int) {
	if !p.On {
		return
	}
	for h := 0; h < nHead; h++ {
		sc := scores[h*ctx : h*ctx+nPos]
		for t, w := range sc {
			if i := first + t; i < len(p.Focus) {
				p.Focus[i] += w
			}
		}
	}
	p.nAtt += nHead
}

func (p *Probe) end() {
	if !p.On || p.nAtt == 0 {
		return
	}
	inv := 1 / float32(p.nAtt)
	for i := range p.Focus {
		p.Focus[i] *= inv
	}
}
