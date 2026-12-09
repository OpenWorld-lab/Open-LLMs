// Package catalog lista as IAs que o Open-LLMs sabe baixar e rodar.
package catalog

import "math"

type Model struct {
	ID       string  // usado em "open-llms run <id>"
	Family   string  // nome da familia, como aparece no menu
	Label    string  // nome do modelo
	Repo     string  // repositorio no Hugging Face
	File     string  // arquivo GGUF
	SizeGB   float64 // tamanho do download
	Strong   string  // ponto forte, uma frase
	OwnMotor bool    // roda tambem no motor proprio do Open-LLMs
	Home     string  // repositorio Open-* da familia
	Local    bool    // convertida pelo usuario (nao baixa de lugar nenhum)
}

// MinRAM e a RAM total recomendada para rodar com folga (modelo + sistema + contexto).
func (m Model) MinRAM() int { return int(math.Ceil(m.SizeGB*1.4 + 4)) }

var Models = []Model{
	{ID: "gemma4-12b", Family: "Gemma 4", Label: "Gemma 4 12B", Repo: "google/gemma-4-12B-it-qat-q4_0-gguf", File: "gemma-4-12b-it-qat-q4_0.gguf", SizeGB: 7.0, Strong: "A mais esperta da lista: escreve, explica e raciocina muito bem.", OwnMotor: true, Home: "Open-Gemma4"},
	{ID: "gemma4-12b-q3", Family: "Gemma 4", Label: "Gemma 4 12B (Q3, mais leve)", Repo: "unsloth/gemma-4-12b-it-GGUF", File: "gemma-4-12b-it-Q3_K_M.gguf", SizeGB: 5.7, Strong: "O mesmo 12B, comprimido para caber em 12 GB de RAM.", Home: "Open-Gemma4"},
	{ID: "gemma4-e4b", Family: "Gemma 4", Label: "Gemma 4 E4B", Repo: "google/gemma-4-E4B-it-qat-q4_0-gguf", File: "gemma-4-E4B_q4_0-it.gguf", SizeGB: 5.2, Strong: "Versão média do Gemma 4; segue instruções muito bem.", OwnMotor: true, Home: "Open-Gemma4"},
	{ID: "gemma4-e2b", Family: "Gemma 4", Label: "Gemma 4 E2B", Repo: "google/gemma-4-E2B-it-qat-q4_0-gguf", File: "gemma-4-E2B_q4_0-it.gguf", SizeGB: 3.4, Strong: "O Gemma 4 pequeno: roda em PC com pouca RAM.", OwnMotor: true, Home: "Open-Gemma4"},

	{ID: "qwen3-8b", Family: "Qwen3", Label: "Qwen3 8B", Repo: "Qwen/Qwen3-8B-GGUF", File: "Qwen3-8B-Q4_K_M.gguf", SizeGB: 5.03, Strong: "Melhor qualidade geral da faixa; bom em código e raciocínio.", OwnMotor: true, Home: "Open-Qwen3"},
	{ID: "qwen3-4b", Family: "Qwen3", Label: "Qwen3 4B", Repo: "Qwen/Qwen3-4B-GGUF", File: "Qwen3-4B-Q4_K_M.gguf", SizeGB: 2.5, Strong: "Equilíbrio entre qualidade e velocidade.", OwnMotor: true, Home: "Open-Qwen3"},
	{ID: "qwen3-1.7b", Family: "Qwen3", Label: "Qwen3 1.7B", Repo: "Qwen/Qwen3-1.7B-GGUF", File: "Qwen3-1.7B-Q8_0.gguf", SizeGB: 1.83, Strong: "Leve e rápido; bom para chat simples.", OwnMotor: true, Home: "Open-Qwen3"},
	{ID: "qwen3-0.6b", Family: "Qwen3", Label: "Qwen3 0.6B", Repo: "Qwen/Qwen3-0.6B-GGUF", File: "Qwen3-0.6B-Q8_0.gguf", SizeGB: 0.64, Strong: "Ultraleve; roda até em PC bem fraco.", OwnMotor: true, Home: "Open-Qwen3"},

	{ID: "llama3.1-8b", Family: "Llama", Label: "Llama 3.1 8B", Repo: "bartowski/Meta-Llama-3.1-8B-Instruct-GGUF", File: "Meta-Llama-3.1-8B-Instruct-Q4_K_M.gguf", SizeGB: 4.92, Strong: "Padrão confiável para chat geral e tarefas do dia a dia.", OwnMotor: true, Home: "Open-Llama"},
	{ID: "llama3.2-3b", Family: "Llama", Label: "Llama 3.2 3B", Repo: "bartowski/Llama-3.2-3B-Instruct-GGUF", File: "Llama-3.2-3B-Instruct-Q4_K_M.gguf", SizeGB: 2.02, Strong: "Bom equilíbrio para chat e resumo em notebook simples.", OwnMotor: true, Home: "Open-Llama"},
	{ID: "llama3.2-1b", Family: "Llama", Label: "Llama 3.2 1B", Repo: "bartowski/Llama-3.2-1B-Instruct-GGUF", File: "Llama-3.2-1B-Instruct-Q4_K_M.gguf", SizeGB: 0.81, Strong: "Muito leve; respostas rápidas.", OwnMotor: true, Home: "Open-Llama"},

	{ID: "phi4-mini", Family: "Phi-4", Label: "Phi-4 mini", Repo: "unsloth/Phi-4-mini-instruct-GGUF", File: "Phi-4-mini-instruct-Q4_K_M.gguf", SizeGB: 2.49, Strong: "Forte em raciocínio, matemática e código para o tamanho.", OwnMotor: true, Home: "Open-Phi4"},
	{ID: "phi4-mini-q6", Family: "Phi-4", Label: "Phi-4 mini (Q6, mais fiel)", Repo: "unsloth/Phi-4-mini-instruct-GGUF", File: "Phi-4-mini-instruct-Q6_K.gguf", SizeGB: 3.16, Strong: "Quase a qualidade original do Phi-4 mini.", OwnMotor: true, Home: "Open-Phi4"},

	{ID: "nemotron3.5-bolt-e4b", Family: "Nemotron", Label: "Nemotron 3.5 Bolt E4B", Repo: "nvidia/NVIDIA-Nemotron-3.5-Bolt-E4B-4GB", File: "Nemotron-3.5-Bolt-E4B-Q4_K_M.gguf", SizeGB: 6.18, Strong: "A mais nova da NVIDIA (feita sobre o Gemma 4): esperta e rápida para o tamanho.", OwnMotor: true},
	{ID: "nemotron3-nano-4b", Family: "Nemotron", Label: "Nemotron 3 Nano 4B", Repo: "nvidia/NVIDIA-Nemotron-3-Nano-4B-GGUF", File: "NVIDIA-Nemotron3-Nano-4B-Q4_K_M.gguf", SizeGB: 2.84, Strong: "Da NVIDIA: híbrida Mamba + atenção, pensa antes de responder e aguenta conversa longa.", OwnMotor: true},
}

func ByID(id string) (Model, bool) {
	for _, m := range Models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// Fit diz se o modelo cabe numa maquina com ramGB de RAM:
// 0 = cabe, 1 = apertado, 2 = nao cabe.
func (m Model) Fit(ramGB float64) int {
	switch {
	case ramGB >= float64(m.MinRAM())-0.5:
		return 0
	case ramGB >= m.SizeGB+2:
		return 1
	}
	return 2
}
