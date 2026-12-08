// Package chat e o chat no terminal usando o motor proprio do Open-LLMs.
package chat

import (
	"bufio"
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

type Options struct {
	Ctx, Threads int
	Thinking     bool
	Out          io.Writer
	Accent, Dim  func(string) string
}

// Run abre o modelo e conversa ate o usuario digitar /sair.
func Run(path string, o Options) error {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Accent == nil {
		o.Accent = func(s string) string { return s }
	}
	if o.Dim == nil {
		o.Dim = o.Accent
	}
	w := o.Out
	g, err := gguf.Open(path)
	if err != nil {
		return err
	}
	defer g.Close()
	tk, err := tokenizer.New(g)
	if err != nil {
		return err
	}
	m, err := model.Load(g, o.Ctx, o.Threads)
	if err != nil {
		return err
	}
	endTurn, _ := tk.ID("<turn|>")
	temp := float32(g.Float("general.sampling.temp", 1))
	topK := int(g.Int("general.sampling.top_k", 64))
	topP := float32(g.Float("general.sampling.top_p", 0.95))
	samp := model.NewSampler(temp, topK, topP, uint64(time.Now().UnixNano()))

	fmt.Fprintln(w, o.Dim("Motor Open-LLMs (experimental). Digite sua mensagem; /sair para voltar, /limpar para comecar de novo."))
	in := bufio.NewReader(os.Stdin)
	first := true
	for {
		fmt.Fprint(w, "\n"+o.Accent("> "))
		line, err := in.ReadString('\n')
		if err != nil {
			return nil
		}
		line = strings.TrimSpace(line)
		switch line {
		case "":
			continue
		case "/sair", "/exit", "/bye":
			return nil
		case "/limpar", "/clear":
			m.Reset()
			first = true
			fmt.Fprintln(w, o.Dim("Conversa apagada."))
			continue
		}
		var prompt string
		if first {
			if o.Thinking {
				prompt = "<|turn>system\n<|think|>\n<turn|>\n"
			}
		} else {
			prompt = "\n"
		}
		prompt += "<|turn>user\n" + line + "<turn|>\n<|turn>model\n"
		if !o.Thinking {
			prompt += "<|channel>thought\n<channel|>"
		}
		ids := tk.Encode(prompt, first, true)
		first = false
		if m.Pos()+len(ids)+64 >= m.Ctx() {
			fmt.Fprintln(w, o.Dim("A conversa encheu a memoria do modelo; comecando de novo."))
			m.Reset()
			ids = tk.Encode(strings.TrimPrefix(prompt, "\n"), true, true)
		}
		fmt.Fprint(w, o.Dim("lendo..."))
		t0 := time.Now()
		var logits []float32
		for i, id := range ids {
			if logits, err = m.Forward(id, i == len(ids)-1); err != nil {
				return err
			}
		}
		tp := time.Since(t0)
		fmt.Fprint(w, "\r          \r")
		var pend []byte
		n := 0
		t1 := time.Now()
		for m.Pos() < m.Ctx() {
			id := samp.Sample(logits)
			if id == endTurn || id == tk.EOS {
				// guarda o fim do turno no cache para a proxima mensagem
				if _, err = m.Forward(endTurn, false); err != nil {
					return err
				}
				break
			}
			n++
			if !tk.IsControl(id) {
				pend = append(pend, tk.Piece(id)...)
				for len(pend) > 0 {
					r, size := utf8.DecodeRune(pend)
					if r == utf8.RuneError && size <= 1 && !utf8.FullRune(pend) {
						break // espera o resto do caractere
					}
					w.Write(pend[:size])
					pend = pend[size:]
				}
			}
			if logits, err = m.Forward(id, true); err != nil {
				return err
			}
		}
		td := time.Since(t1)
		fmt.Fprintf(w, "\n%s\n", o.Dim(fmt.Sprintf("[ leitura: %.1f tok/s | geracao: %.1f tok/s ]",
			float64(len(ids))/tp.Seconds(), float64(n)/td.Seconds())))
	}
}
