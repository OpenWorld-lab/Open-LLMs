// Package chat conversa com o Gemma 4 usando o motor proprio do Open-LLMs.
package chat

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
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
}

// Session guarda o modelo carregado e a memoria da conversa.
type Session struct {
	g        *gguf.File
	tk       *tokenizer.Tokenizer
	m        *model.Gemma4
	samp     *model.Sampler
	endTurn  int32
	first    bool
	Thinking bool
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
	m, err := model.Load(g, ctx, threads)
	if err != nil {
		g.Close()
		return nil, err
	}
	endTurn, _ := tk.ID("<turn|>")
	temp := float32(g.Float("general.sampling.temp", 1))
	topK := int(g.Int("general.sampling.top_k", 64))
	topP := float32(g.Float("general.sampling.top_p", 0.95))
	return &Session{g: g, tk: tk, m: m, endTurn: endTurn, first: true,
		samp: model.NewSampler(temp, topK, topP, uint64(time.Now().UnixNano()))}, nil
}

func (s *Session) Close() { s.g.Close() }

// Pos e quantos tokens a conversa ja ocupa; Ctx e o maximo.
func (s *Session) Pos() int { return s.m.Pos() }
func (s *Session) Ctx() int { return s.m.Ctx() }

// Reset apaga a conversa.
func (s *Session) Reset() { s.m.Reset(); s.first = true }

// Send manda uma mensagem e chama out com cada pedaco da resposta.
// Se ctx for cancelado, para no meio e guarda o que ja saiu.
func (s *Session) Send(ctx context.Context, line string, out func(string)) (Stats, error) {
	var prompt string
	if s.first {
		if s.Thinking {
			prompt = "<|turn>system\n<|think|>\n<turn|>\n"
		}
	} else {
		prompt = "\n"
	}
	prompt += "<|turn>user\n" + line + "<turn|>\n<|turn>model\n"
	if !s.Thinking {
		prompt += "<|channel>thought\n<channel|>"
	}
	ids := s.tk.Encode(prompt, s.first, true)
	s.first = false
	if s.m.Pos()+len(ids)+64 >= s.m.Ctx() {
		s.m.Reset()
		ids = s.tk.Encode(strings.TrimPrefix(prompt, "\n"), true, true)
	}
	var st Stats
	t0 := time.Now()
	var logits []float32
	var err error
	for i, id := range ids {
		if ctx.Err() != nil {
			s.Reset()
			return st, nil
		}
		if logits, err = s.m.Forward(id, i == len(ids)-1); err != nil {
			return st, err
		}
	}
	st.PromptTokS = float64(len(ids)) / time.Since(t0).Seconds()
	var pend []byte
	t1 := time.Now()
	for s.m.Pos() < s.m.Ctx()-1 {
		id := s.samp.Sample(logits)
		if id == s.endTurn || id == s.tk.EOS || ctx.Err() != nil {
			break
		}
		st.Tokens++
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
		if logits, err = s.m.Forward(id, true); err != nil {
			return st, err
		}
	}
	// fecha o turno no cache para a proxima mensagem
	if _, err = s.m.Forward(s.endTurn, false); err != nil {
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
