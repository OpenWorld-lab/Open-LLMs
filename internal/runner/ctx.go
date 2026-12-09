package runner

import (
	"os"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

// Tamanhos de contexto que tentamos, do maior para o menor.
var ctxSizes = []int{32768, 16384, 8192, 4096}

// MinCtx e o contexto usado quando nao da para calcular.
const MinCtx = 4096

// ContextSize escolhe o maior contexto que cabe na RAM para o modelo em path.
// A memoria da conversa (cache KV) ocupa, por token, 2 x camadas x cabecas KV
// x tamanho da cabeca x bytesPerVal; usamos ate metade da RAM que sobra
// depois do modelo e de uns 3,5 GB para o sistema.
func ContextSize(path string, ramGB float64, bytesPerVal int) int {
	st, err := os.Stat(path)
	if err != nil {
		return MinCtx
	}
	g, err := gguf.Open(path)
	if err != nil {
		return MinCtx
	}
	defer g.Close()
	a := g.String("general.architecture")
	k := func(s string) string { return a + "." + s }
	nLayer := int(g.Int(k("block_count"), 0))
	nHead := int(g.Int(k("attention.head_count"), 0))
	nKV := int(g.Int(k("attention.head_count_kv"), 0))
	if nKV <= 0 { // pode ser uma lista por camada (veja abaixo)
		nKV = nHead
	}
	hd := int(g.Int(k("attention.key_length"), 0))
	if hd <= 0 && nHead > 0 {
		hd = int(g.Int(k("embedding_length"), 0)) / nHead
	}
	trained := int(g.Int(k("context_length"), 0))
	if nLayer <= 0 || nKV <= 0 || hd <= 0 {
		return MinCtx
	}
	// quantas cabecas guardam memoria por token, somando todas as camadas;
	// nos hibridos (Nemotron-H) a lista por camada tem 0 nas camadas Mamba
	kvAll := nLayer * nKV
	if per := g.Ints(k("attention.head_count_kv")); len(per) == nLayer {
		kvAll = 0
		for _, v := range per {
			kvAll += int(v)
		}
		if kvAll == 0 {
			kvAll = nLayer * nKV
		}
	}
	perTok := float64(2 * kvAll * hd * bytesPerVal)
	budget := (ramGB*(1<<30) - float64(st.Size()) - 3.5*(1<<30)) / 2
	for _, c := range ctxSizes {
		if trained > 0 && c > trained {
			continue
		}
		if perTok*float64(c) <= budget {
			return c
		}
	}
	if trained > 0 && trained < MinCtx {
		return trained
	}
	return MinCtx
}

// CtxFor e o contexto do llama.cpp (cache KV em F16) para o modelo m.
func (r Runner) CtxFor(m catalog.Model, ramGB float64) int {
	return ContextSize(r.ModelPath(m), ramGB, 2)
}
