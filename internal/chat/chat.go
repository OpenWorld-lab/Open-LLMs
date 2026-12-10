// Package chat conversa com as IAs usando o motor proprio do Open-LLMs.
package chat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
	"github.com/OpenWorld-lab/Open-LLMs/model"
	"github.com/OpenWorld-lab/Open-LLMs/tokenizer"
)

// Stats resume a ultima resposta.
type Stats struct {
	PromptTokS, GenTokS float64
	Tokens              int
	Cut                 bool // parou no MaxTokens, nao sozinha
}

// Session guarda o modelo carregado e a memoria da conversa.
type Session struct {
	g        *gguf.File
	tk       *tokenizer.Tokenizer
	m        model.LM
	samp     *model.Sampler
	arch     string
	endTurn  int32
	stop     map[int32]bool
	first    bool
	Thinking bool
	// MaxTokens, se maior que zero, e o maximo de tokens de uma resposta.
	MaxTokens int
	// Trace, quando ligado, recebe o que a IA fez por dentro a cada palavra
	// que gera (so as IAs do motor proprio que deixam ver).
	Trace func(Step)
	ids   []int32 // tokens da conversa, na ordem do cache
}

// Step e o que a IA fez por dentro para gerar uma palavra (dados reais do motor).
type Step struct {
	Text    string    `json:"texto"`
	Kinds   string    `json:"tipos"`   // por bloco: a atencao, f rede, m memoria
	Force   []float32 `json:"forca"`   // por bloco
	Regions []float32 `json:"regioes"` // por bloco, model.Regions faixas
	Focus   []Look    `json:"olhou"`   // as palavras anteriores que mais pesaram
}

// Look e uma palavra anterior e o peso medio que a atencao deu a ela.
type Look struct {
	Text   string  `json:"texto"`
	Weight float32 `json:"peso"`
}

func round3(v []float32) []float32 {
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(math.Round(float64(x)*1000) / 1000)
	}
	return out
}

// Measure passa cada texto pela IA e devolve, por camada, o pensamento medio
// (a media de todos os tokens de todos os textos). Apaga a conversa.
func (s *Session) Measure(ctx context.Context, texts []string) ([][]float32, error) {
	pm, ok := s.m.(model.Probed)
	if !ok {
		return nil, errors.New("esta IA ainda nao deixa medir o cerebro")
	}
	p := pm.Probe()
	var sum [][]float32
	n := 0
	p.Capture = func(layer int, x []float32) {
		for len(sum) <= layer {
			sum = append(sum, make([]float32, len(x)))
		}
		for i, v := range x {
			sum[layer][i] += v
		}
	}
	defer func() { p.Capture = nil; s.Reset() }()
	for _, t := range texts {
		if strings.TrimSpace(t) == "" {
			continue
		}
		s.Reset()
		ids := s.tk.Encode(t, true, false)
		if len(ids) > s.m.Ctx()-8 {
			ids = ids[:s.m.Ctx()-8]
		}
		for i, id := range ids {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if i == 0 { // o primeiro token (o comeco do texto) e igual em todos: nao conta
				save := p.Capture
				p.Capture = nil
				_, err := s.m.Forward(id, false)
				p.Capture = save
				if err != nil {
					return nil, err
				}
				continue
			}
			if _, err := s.m.Forward(id, false); err != nil {
				return nil, err
			}
			n++
		}
	}
	if n == 0 {
		return nil, errors.New("os exemplos estao vazios")
	}
	inv := 1 / float32(n)
	for _, l := range sum {
		for i := range l {
			l[i] *= inv
		}
	}
	return sum, nil
}

// SetSteer liga o ajuste de comportamento (um vetor por camada; nil desliga).
func (s *Session) SetSteer(v [][]float32) {
	if pm, ok := s.m.(model.Probed); ok {
		pm.Probe().Steer = v
	}
}

// fwd roda um token e guarda qual foi (para dizer para onde a IA olhou).
func (s *Session) fwd(id int32, want bool) ([]float32, error) {
	l, err := s.m.Forward(id, want)
	if err == nil {
		s.ids = append(s.ids, id)
	}
	return l, err
}

// fwdMany le varias palavras de uma vez (em bloco quando a IA sabe).
func (s *Session) fwdMany(ids []int32, want bool) ([]float32, error) {
	l, err := model.ForwardMany(s.m, ids, want)
	if err == nil {
		s.ids = append(s.ids, ids...)
	}
	return l, err
}

// step monta o Step do token id a partir do que o motor acabou de medir.
func (s *Session) step(p *model.Probe, id int32) Step {
	st := Step{Text: strings.ToValidUTF8(string(s.tk.Piece(id)), ""), Kinds: string(p.Kinds),
		Force: round3(p.Force), Regions: round3(p.Regions)}
	type pw struct {
		i int
		w float32
	}
	var all []pw
	for i, w := range p.Focus {
		if i < len(s.ids) && !s.tk.IsControl(s.ids[i]) && strings.TrimSpace(string(s.tk.Piece(s.ids[i]))) != "" {
			all = append(all, pw{i, w})
		}
	}
	sort.Slice(all, func(a, b int) bool { return all[a].w > all[b].w })
	for _, x := range all[:min(5, len(all))] {
		st.Focus = append(st.Focus, Look{strings.ToValidUTF8(string(s.tk.Piece(s.ids[x.i])), ""), float32(math.Round(float64(x.w)*1000) / 1000)})
	}
	return st
}

// formato de conversa de cada familia
type format struct {
	endTurn  string // token que fecha a vez de cada um
	stops    []string
	temp     float64
	topK     int64
	topP     float64
	user     func(msg string, first, thinking bool) string
	afterEnd string // texto depois do fim da resposta (antes da proxima vez)
	gen      string // texto que abre a resposta nova (nao entra nas antigas)
}

var formats = map[string]format{
	"gemma4": {endTurn: "<turn|>", temp: 1, topK: 64, topP: 0.95, afterEnd: "\n",
		user: func(msg string, first, thinking bool) string {
			p := ""
			if first && thinking {
				p = "<|turn>system\n<|think|>\n<turn|>\n"
			}
			p += "<|turn>user\n" + msg + "<turn|>\n<|turn>model\n"
			if !thinking {
				p += "<|channel>thought\n<channel|>"
			}
			return p
		}},
	// E2B/E4B: o modelo de conversa oficial nao abre um pensamento vazio
	"gemma4e": {endTurn: "<turn|>", temp: 1, topK: 64, topP: 0.95, afterEnd: "\n",
		user: func(msg string, first, thinking bool) string {
			p := ""
			if first && thinking {
				p = "<|turn>system\n<|think|>\n<turn|>\n"
			}
			return p + "<|turn>user\n" + msg + "<turn|>\n<|turn>model\n"
		}},
	"llama": {endTurn: "<|eot_id|>", stops: []string{"<|eom_id|>", "<|end_of_text|>"}, temp: 0.6, topK: 40, topP: 0.9,
		user: func(msg string, first, thinking bool) string {
			return "<|start_header_id|>user<|end_header_id|>\n\n" + msg + "<|eot_id|><|start_header_id|>assistant<|end_header_id|>\n\n"
		}},
	"qwen3": {endTurn: "<|im_end|>", stops: []string{"<|endoftext|>"}, temp: 0.7, topK: 20, topP: 0.8, afterEnd: "\n",
		user: func(msg string, first, thinking bool) string {
			p := "<|im_start|>user\n" + msg + "<|im_end|>\n<|im_start|>assistant\n"
			if !thinking {
				p += "<think>\n\n</think>\n\n"
			}
			return p
		}},
	"qwen2": {endTurn: "<|im_end|>", stops: []string{"<|endoftext|>"}, temp: 0.7, topK: 20, topP: 0.8, afterEnd: "\n",
		user: func(msg string, first, thinking bool) string {
			p := ""
			if first { // instrucao padrao do modelo de conversa oficial do Qwen2.5
				p = "<|im_start|>system\nYou are Qwen, created by Alibaba Cloud. You are a helpful assistant.<|im_end|>\n"
			}
			return p + "<|im_start|>user\n" + msg + "<|im_end|>\n<|im_start|>assistant\n"
		}},
	// DeepSeek-R1 Distill (Qwen2 por dentro): sempre pensa antes de responder
	// (o modelo oficial abre a resposta ja dentro do <think>)
	"deepseek-r1": {endTurn: "<｜end▁of▁sentence｜>", temp: 0.6, topK: 40, topP: 0.95, gen: "<think>\n",
		user: func(msg string, first, thinking bool) string {
			return "<｜User｜>" + msg + "<｜Assistant｜>"
		}},
	// Nemotron-H (NVIDIA): pensa dentro de <think>; sem pensar, abre um vazio
	"nemotron_h": {endTurn: "<|im_end|>", temp: 0.6, topK: 20, topP: 0.95, afterEnd: "\n",
		user: func(msg string, first, thinking bool) string {
			p := ""
			if first { // o modelo oficial sempre abre com uma instrucao de sistema (vazia)
				p = "<|im_start|>system\n<|im_end|>\n"
			}
			p += "<|im_start|>user\n" + msg + "<|im_end|>\n<|im_start|>assistant\n"
			if thinking {
				return p + "<think>\n"
			}
			return p + "<think></think>"
		}},
	"phi3": {endTurn: "<|end|>", stops: []string{"<|endoftext|>"}, temp: 0.7, topK: 40, topP: 0.9,
		user: func(msg string, first, thinking bool) string {
			return "<|user|>" + msg + "<|end|><|assistant|>"
		}},
}

func Open(path string, ctx, threads int) (*Session, error) {
	g, err := gguf.Open(path)
	if err != nil {
		return nil, err
	}
	tk, err := tokenizer.New(g)
	if err != nil {
		g.Close()
		return nil, err
	}
	arch := g.String("general.architecture")
	if arch == "gemma4" && g.Int("gemma4.embedding_length_per_layer_input", 0) > 0 {
		arch = "gemma4e"
	}
	if g.String("tokenizer.ggml.pre") == "deepseek-r1-qwen" {
		arch = "deepseek-r1"
	}
	f, ok := formats[arch]
	if !ok {
		g.Close()
		return nil, fmt.Errorf("o motor ainda nao conversa com %q", arch)
	}
	m, err := model.Open(g, ctx, threads)
	if err != nil {
		g.Close()
		return nil, err
	}
	endTurn, ok := tk.ID(f.endTurn)
	if !ok {
		g.Close()
		return nil, fmt.Errorf("token %s nao existe neste modelo", f.endTurn)
	}
	stop := map[int32]bool{endTurn: true, tk.EOS: true}
	for _, st := range f.stops {
		if id, ok := tk.ID(st); ok {
			stop[id] = true
		}
	}
	temp := float32(g.Float("general.sampling.temp", f.temp))
	topK := int(g.Int("general.sampling.top_k", f.topK))
	topP := float32(g.Float("general.sampling.top_p", f.topP))
	return &Session{g: g, tk: tk, m: m, arch: arch, endTurn: endTurn, stop: stop, first: true,
		samp: model.NewSampler(temp, topK, topP, uint64(time.Now().UnixNano()))}, nil
}

func (s *Session) Close() { s.g.Close() }

// Pos e quantos tokens a conversa ja ocupa; Ctx e o maximo.
func (s *Session) Pos() int { return s.m.Pos() }
func (s *Session) Ctx() int { return s.m.Ctx() }

// ThinkOpen diz se a resposta comeca ja dentro do raciocinio (sem o <think>).
func (s *Session) ThinkOpen() bool {
	return strings.Contains(formats[s.arch].gen, "<think>") || (s.arch == "nemotron_h" && s.Thinking)
}

// Reset apaga a conversa.
func (s *Session) Reset() { s.m.Reset(); s.first = true; s.ids = s.ids[:0] }

// Count diz quantos tokens um texto ocupa (aproximado: sem as marcas do turno).
func (s *Session) Count(text string) int { return len(s.tk.Encode(text, false, false)) + 8 }

// ErrFull indica que a troca nao cabe mais no contexto.
var ErrFull = errors.New("a conversa nao cabe no contexto")

// Prefill poe no cache uma troca antiga (pergunta e resposta) sem gerar nada.
// Serve para continuar uma conversa salva no motor proprio.
func (s *Session) Prefill(ctx context.Context, user, assistant string) error {
	f := formats[s.arch]
	prompt := ""
	if !s.first {
		prompt = f.afterEnd
	}
	prompt += f.user(user, s.first, false)
	ids := s.tk.Encode(prompt, s.first, true)
	ids = append(ids, s.tk.Encode(assistant, false, false)...)
	ids = append(ids, s.endTurn)
	if s.m.Pos()+len(ids)+64 >= s.m.Ctx() {
		return ErrFull
	}
	s.first = false
	for len(ids) > 0 {
		if ctx.Err() != nil {
			s.Reset()
			return ctx.Err()
		}
		n := min(len(ids), 256)
		if _, err := s.fwdMany(ids[:n], false); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

// Send manda uma mensagem e chama out com cada pedaco da resposta.
// Se ctx for cancelado, para no meio e guarda o que ja saiu.
func (s *Session) Send(ctx context.Context, line string, out func(string)) (Stats, error) {
	f := formats[s.arch]
	var prompt string
	if !s.first {
		prompt = f.afterEnd
	}
	prompt += f.user(line, s.first, s.Thinking) + f.gen
	ids := s.tk.Encode(prompt, s.first, true)
	if s.m.Pos()+len(ids)+64 >= s.m.Ctx() {
		// sem espaco: comeca de novo so com esta mensagem
		s.m.Reset()
		s.ids = s.ids[:0]
		ids = s.tk.Encode(f.user(line, true, s.Thinking)+f.gen, true, true)
	}
	s.first = false
	var probe *model.Probe
	if pm, ok := s.m.(model.Probed); ok && s.Trace != nil {
		probe = pm.Probe()
		probe.On = true
		defer func() { probe.On = false }()
	}
	var st Stats
	t0 := time.Now()
	var logits []float32
	var err error
	read := 0
	for len(ids) > 0 {
		if ctx.Err() != nil {
			s.Reset()
			return st, nil
		}
		n := min(len(ids), 256)
		if logits, err = s.fwdMany(ids[:n], n == len(ids)); err != nil {
			return st, err
		}
		read += n
		ids = ids[n:]
	}
	st.PromptTokS = float64(read) / time.Since(t0).Seconds()
	var pend []byte
	t1 := time.Now()
	// IAs que comecam pensando: se terminarem sem fechar o raciocinio, o
	// motor fecha por elas para sair uma resposta
	closeID, hasClose := s.tk.ID("</think>")
	thinking := hasClose && s.ThinkOpen()
	for s.m.Pos() < s.m.Ctx()-1 {
		id := s.samp.Sample(logits)
		if id == closeID {
			thinking = false
		}
		if s.stop[id] && thinking && ctx.Err() == nil {
			thinking = false
			out("\n</think>\n\n")
			for _, cid := range s.tk.Encode("\n</think>\n\n", false, true) {
				if logits, err = s.fwd(cid, true); err != nil {
					return st, err
				}
			}
			continue
		}
		if s.stop[id] || ctx.Err() != nil {
			break
		}
		if s.MaxTokens > 0 && st.Tokens >= s.MaxTokens {
			st.Cut = true // o token sorteado nao entra: o cache fica certinho
			break
		}
		st.Tokens++
		if probe != nil && !s.tk.IsControl(id) {
			s.Trace(s.step(probe, id))
		}
		if !s.tk.IsControl(id) {
			pend = append(pend, s.tk.Piece(id)...)
			for len(pend) > 0 {
				r, size := utf8.DecodeRune(pend)
				if r == utf8.RuneError && size <= 1 && !utf8.FullRune(pend) {
					break // espera o resto do caractere
				}
				out(string(pend[:size]))
				pend = pend[size:]
			}
		}
		if logits, err = s.fwd(id, true); err != nil {
			return st, err
		}
	}
	// fecha o turno no cache para a proxima mensagem
	if _, err = s.fwd(s.endTurn, false); err != nil {
		return st, err
	}
	if d := time.Since(t1).Seconds(); d > 0 {
		st.GenTokS = float64(st.Tokens) / d
	}
	return st, nil
}

type Options struct {
	Ctx, Threads int
	Thinking     bool
	Out          io.Writer
	Accent, Dim  func(string) string
}

// Run e o chat simples de linha de comando (open-llms motor <id>).
func Run(path string, o Options) error {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	id := func(s string) string { return s }
	if o.Accent == nil {
		o.Accent = id
	}
	if o.Dim == nil {
		o.Dim = id
	}
	w := o.Out
	s, err := Open(path, o.Ctx, o.Threads)
	if err != nil {
		return err
	}
	defer s.Close()
	s.Thinking = o.Thinking
	fmt.Fprintln(w, o.Dim("Motor Open-LLMs (experimental). Digite sua mensagem; /sair para voltar, /limpar para comecar de novo."))
	in := bufio.NewReader(os.Stdin)
	for {
		fmt.Fprint(w, "\n"+o.Accent("> "))
		line, err := in.ReadString('\n')
		if err != nil {
			return nil
		}
		switch line = strings.TrimSpace(line); line {
		case "":
			continue
		case "/sair", "/exit", "/bye":
			return nil
		case "/limpar", "/clear":
			s.Reset()
			fmt.Fprintln(w, o.Dim("Conversa apagada."))
			continue
		}
		st, err := s.Send(context.Background(), line, func(t string) { io.WriteString(w, t) })
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "\n%s\n", o.Dim(fmt.Sprintf("[ leitura: %.1f tok/s | geracao: %.1f tok/s ]", st.PromptTokS, st.GenTokS)))
	}
}

// Decoder devolve a IA por dentro, quando ela pode ser treinada.
func (s *Session) Decoder() (*model.Decoder, error) {
	d, ok := s.m.(*model.Decoder)
	if !ok {
		return nil, fmt.Errorf("o treino ainda nao funciona com a arquitetura %q", s.arch)
	}
	return d, d.Trainable()
}

// Example monta uma troca (pergunta e resposta) no formato da IA, para o
// treino: so as palavras da resposta contam. max corta o que passar.
// ok e false se a pergunta sozinha ja nao cabe.
func (s *Session) Example(user, assistant string, max int) (model.Example, bool) {
	f := formats[s.arch]
	ids := s.tk.Encode(f.user(user, true, false)+f.gen, true, true)
	n := len(ids)
	if n+8 > max {
		return model.Example{}, false
	}
	ids = append(ids, s.tk.Encode(assistant, false, false)...)
	ids = append(ids, s.endTurn)
	if len(ids) > max {
		ids = ids[:max]
	}
	mask := make([]bool, len(ids))
	for t := n; t < len(ids); t++ {
		mask[t] = true
	}
	return model.Example{IDs: ids, Mask: mask}, true
}

// SetLora liga (ou desliga, com nil) um LoRA treinado e apaga a conversa do cache.
func (s *Session) SetLora(l *model.Lora) error {
	d, err := s.Decoder()
	if err != nil {
		return err
	}
	s.Reset()
	return d.SetLora(l)
}
