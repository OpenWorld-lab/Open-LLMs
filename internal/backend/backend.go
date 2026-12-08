// Package backend da uma interface unica para conversar com um modelo,
// seja pelo servidor do llama.cpp, seja pelo motor proprio.
package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/chat"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
)

type Msg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Stats struct {
	TokS   float64
	Tokens int
	Ctx    int // tokens que a conversa ocupa agora
}

// Delta recebe cada pedaco da resposta; thinking=true para o raciocinio.
type Delta func(text string, thinking bool)

type Backend interface {
	Send(ctx context.Context, hist []Msg, d Delta) (Stats, error)
	Reset()
	Close()
	Engine() string
	URL() string // interface web e API, ou "" se nao houver
	CtxMax() int // tamanho maximo da conversa, em tokens
}

// ---------- llama.cpp ----------

type Llama struct {
	cmd    *exec.Cmd
	port   int
	ctxMax int
	done   chan struct{}
}

func freePort() int {
	if l, err := net.Listen("tcp", "127.0.0.1:8080"); err == nil {
		l.Close()
		return 8080
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 8081
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// StartLlama sobe o llama-server em segundo plano e espera o modelo carregar.
func StartLlama(r runner.Runner, m catalog.Model, ramGB float64) (*Llama, error) {
	port := freePort()
	cmd := r.ServerCommand(m, ramGB, port)
	os.MkdirAll(filepath.Join(r.Home, "logs"), 0o755)
	logPath := filepath.Join(r.Home, "logs", "llama-server.log")
	if f, err := os.Create(logPath); err == nil {
		cmd.Stdout, cmd.Stderr = f, f
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	l := &Llama{cmd: cmd, port: port, ctxMax: runner.CtxFor(ramGB), done: make(chan struct{})}
	go func() { cmd.Wait(); close(l.done) }()
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-l.done:
			return nil, fmt.Errorf("o llama.cpp fechou ao carregar o modelo (detalhes em %s)", logPath)
		case <-time.After(300 * time.Millisecond):
		}
		resp, err := http.Get(l.URL() + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return l, nil
			}
		}
	}
	l.Close()
	return nil, errors.New("o modelo demorou demais para carregar")
}

func (l *Llama) URL() string    { return fmt.Sprintf("http://127.0.0.1:%d", l.port) }
func (l *Llama) Engine() string { return "llama.cpp " + runner.LlamaTag }
func (l *Llama) Reset()         {}
func (l *Llama) CtxMax() int    { return l.ctxMax }

func (l *Llama) Close() {
	if l.cmd.Process != nil {
		l.cmd.Process.Kill()
		select {
		case <-l.done:
		case <-time.After(3 * time.Second):
		}
	}
}

func (l *Llama) Send(ctx context.Context, hist []Msg, d Delta) (Stats, error) {
	body, _ := json.Marshal(map[string]any{"messages": hist, "stream": true})
	req, err := http.NewRequestWithContext(ctx, "POST", l.URL()+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Stats{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Stats{}, nil
		}
		return Stats{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Stats{}, fmt.Errorf("llama.cpp respondeu %s", resp.Status)
	}
	var st Stats
	t0 := time.Time{}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			break
		}
		var ch struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning_content"`
				} `json:"delta"`
			} `json:"choices"`
			Timings *struct {
				N      int     `json:"predicted_n"`
				TokS   float64 `json:"predicted_per_second"`
				Prompt int     `json:"prompt_n"`
				Cache  int     `json:"cache_n"`
			} `json:"timings"`
		}
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		if ch.Timings != nil {
			st.Tokens, st.TokS = ch.Timings.N, ch.Timings.TokS
			st.Ctx = ch.Timings.Cache + ch.Timings.Prompt + ch.Timings.N
		}
		for _, c := range ch.Choices {
			if c.Delta.Reasoning == "" && c.Delta.Content == "" {
				continue
			}
			if t0.IsZero() {
				t0 = time.Now()
			}
			if c.Delta.Reasoning != "" {
				d(c.Delta.Reasoning, true)
			}
			if c.Delta.Content != "" {
				d(c.Delta.Content, false)
			}
		}
	}
	if ctx.Err() != nil {
		return st, nil
	}
	return st, sc.Err()
}

// ---------- motor proprio ----------

type Motor struct{ s *chat.Session }

func OpenMotor(path string) (*Motor, error) {
	s, err := chat.Open(path, 4096, 0)
	if err != nil {
		return nil, err
	}
	return &Motor{s: s}, nil
}

func (m *Motor) Engine() string { return "motor Open-LLMs" }
func (m *Motor) URL() string    { return "" }
func (m *Motor) Reset()         { m.s.Reset() }
func (m *Motor) CtxMax() int    { return m.s.Ctx() }
func (m *Motor) Close()         { m.s.Close() }

// Send usa so a ultima mensagem: o motor guarda o resto da conversa no cache.
func (m *Motor) Send(ctx context.Context, hist []Msg, d Delta) (Stats, error) {
	if len(hist) == 0 {
		return Stats{}, nil
	}
	st, err := m.s.Send(ctx, hist[len(hist)-1].Content, func(t string) { d(t, false) })
	return Stats{TokS: st.GenTokS, Tokens: st.Tokens, Ctx: m.s.Pos()}, err
}
