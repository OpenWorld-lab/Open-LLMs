package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/backend"
	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/memory"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

// fake pensa, responde e guarda o que recebeu.
type fake struct {
	t      *tester
	motor  bool
	closed bool
}

func (f *fake) Send(ctx context.Context, h []backend.Msg, d backend.Delta) (backend.Stats, error) {
	f.t.got = append(f.t.got, h)
	d("hmm", true)
	d("Olá", false)
	d(", tudo bem?", false)
	if strings.Contains(h[len(h)-1].Content, "sem fim") { // uma IA que nao para de escrever
		for ctx.Err() == nil {
			d(" bla", false)
		}
		return backend.Stats{}, ctx.Err()
	}
	if strings.Contains(h[len(h)-1].Content, "devagar") {
		<-ctx.Done()
		return backend.Stats{}, ctx.Err()
	}
	return backend.Stats{TokS: 10, Tokens: 3, Ctx: 50}, nil
}
func (f *fake) Reset()         { f.t.resets++ }
func (f *fake) Close()         { f.closed = true; f.t.closes++ }
func (f *fake) Engine() string { return "fake" }
func (f *fake) URL() string    { return "" }
func (f *fake) CtxMax() int    { return 4096 }

type tester struct {
	s      *Server
	srv    *httptest.Server
	got    [][]backend.Msg
	opens  []string
	resets int
	closes int
}

func newTester(t *testing.T) *tester {
	tt := &tester{}
	tt.s = New(runner.Runner{Home: t.TempDir()}, sys.Info{CPU: "Teste", RAMGB: 16, Threads: 4}, "v9.9.9")
	tt.s.Open = func(ctx context.Context, r runner.Runner, m catalog.Model, ram float64, motor bool, prog func(string, int64, int64)) (backend.Backend, error) {
		if m.ID == "qwen3-8b" {
			return nil, errors.New("arquivo corrompido")
		}
		if m.ID == "llama3.2-1b" { // download que so acaba se desistirem
			prog("Baixando "+m.Label, 1, 100)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		prog("Baixando "+m.Label, 100, 100)
		eng := "llama"
		if motor {
			eng = "motor"
		}
		tt.opens = append(tt.opens, m.ID+"/"+eng)
		return &fake{t: tt, motor: motor}, nil
	}
	tt.srv = httptest.NewServer(tt.s.Handler())
	t.Cleanup(tt.srv.Close)
	return tt
}

func (tt *tester) post(t *testing.T, body string) (int, string) {
	resp, err := http.Post(tt.srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(b)
}

// sse junta o que veio no streaming.
func sse(body string) (status, think, text string, final map[string]any, errMsg string, done bool) {
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		l := strings.TrimPrefix(sc.Text(), "data: ")
		if l == "[DONE]" {
			done = true
			continue
		}
		var c map[string]any
		if json.Unmarshal([]byte(l), &c) != nil {
			continue
		}
		if e, ok := c["error"].(map[string]any); ok {
			errMsg = e["message"].(string)
			continue
		}
		if x, ok := c["open_llms"].(map[string]any); ok && x["status"] != nil {
			status = x["status"].(string)
		}
		ch := c["choices"].([]any)[0].(map[string]any)
		d := ch["delta"].(map[string]any)
		if v, ok := d["reasoning_content"].(string); ok {
			think += v
		}
		if v, ok := d["content"].(string); ok {
			text += v
		}
		if ch["finish_reason"] == "stop" {
			final = c
		}
	}
	return
}

func TestConversaPelaAPI(t *testing.T) {
	tt := newTester(t)
	memory.Add(tt.s.R.Home, "Moro em Recife")

	code, body := tt.post(t, `{"model":"qwen3-4b","stream":true,"messages":[
		{"role":"system","content":"Seja breve."},
		{"role":"user","content":"lembra que meu nome é Davi"}]}`)
	status, think, text, final, e, done := sse(body)
	if code != 200 || status != "Baixando Qwen3 4B" || think != "hmm" || text != "Olá, tudo bem?" || final == nil || !done || e != "" {
		t.Fatalf("streaming: %d %q", code, body)
	}
	if final["usage"].(map[string]any)["completion_tokens"] != 3.0 {
		t.Errorf("usage: %v", final["usage"])
	}
	// motor proprio: instrucoes e memoria vao na primeira mensagem
	h := tt.got[0]
	if len(h) != 1 || !strings.HasPrefix(h[0].Content, "Seja breve.") || !strings.Contains(h[0].Content, "Moro em Recife") ||
		!strings.Contains(h[0].Content, "Meu nome é Davi") || !strings.HasSuffix(h[0].Content, "lembra que meu nome é Davi") {
		t.Errorf("mensagem para o motor: %q", h[0].Content)
	}
	if tt.opens[0] != "qwen3-4b/motor" {
		t.Errorf("abriu %v", tt.opens)
	}

	// mesma conversa continuando: nao limpa o cache nem recarrega
	resets := tt.resets
	tt.post(t, `{"model":"qwen3-4b","stream":true,"messages":[
		{"role":"system","content":"Seja breve."},
		{"role":"user","content":"lembra que meu nome é Davi"},
		{"role":"assistant","content":"Olá, tudo bem?"},
		{"role":"user","content":[{"type":"text","text":"e agora?"}]}]}`)
	if tt.resets != resets || len(tt.opens) != 1 {
		t.Errorf("continuacao resetou (%d->%d) ou recarregou %v", resets, tt.resets, tt.opens)
	}
	if h := tt.got[1]; len(h) != 3 || h[2].Content != "e agora?" {
		t.Errorf("continuacao: %+v", h)
	}
	// outra conversa: limpa o cache
	tt.post(t, `{"model":"qwen3-4b","messages":[{"role":"user","content":"oi"},{"role":"assistant","content":"x"},{"role":"user","content":"y"}]}`)
	if tt.resets != resets+1 {
		t.Errorf("trocou de conversa sem limpar o cache")
	}

	// sem streaming, no llama.cpp: system fica como system; troca de motor recarrega
	code, body = tt.post(t, `{"model":"qwen3-4b","open_llms":{"motor":"llama.cpp"},"messages":[{"role":"system","content":"S"},{"role":"user","content":"oi"}]}`)
	var res struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				Reasoning string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
	}
	json.Unmarshal([]byte(body), &res)
	if code != 200 || res.Choices[0].Message.Content != "Olá, tudo bem?" || res.Choices[0].Message.Reasoning != "hmm" {
		t.Fatalf("sem streaming: %d %s", code, body)
	}
	if h := tt.got[len(tt.got)-1]; h[0].Role != "system" || !strings.HasPrefix(h[0].Content, "S") {
		t.Errorf("llama.cpp sem system: %+v", h)
	}
	if tt.opens[len(tt.opens)-1] != "qwen3-4b/llama" || tt.closes != 1 {
		t.Errorf("troca de motor: %v, fechou %d", tt.opens, tt.closes)
	}

	// /v1/models: todas do catalogo, com a carregada marcada
	resp, _ := http.Get(tt.srv.URL + "/v1/models")
	var ml struct {
		Data []modelInfo `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&ml)
	resp.Body.Close()
	loaded := 0
	for _, m := range ml.Data {
		if m.Info.Carregada {
			loaded++
		}
	}
	if len(ml.Data) != len(catalog.Models) || loaded != 1 {
		t.Errorf("models: %d de %d, %d carregadas", len(ml.Data), len(catalog.Models), loaded)
	}
}

func TestCasosRuins(t *testing.T) {
	tt := newTester(t)
	if code, body := tt.post(t, `{"model":"nao-existe","messages":[{"role":"user","content":"oi"}]}`); code != 404 || !strings.Contains(body, "nao existe") {
		t.Errorf("modelo inexistente: %d %s", code, body)
	}
	if code, _ := tt.post(t, `{"model":"qwen3-4b","messages":[]}`); code != 400 {
		t.Errorf("conversa vazia: %d", code)
	}
	if code, _ := tt.post(t, `{nao e json`); code != 400 {
		t.Errorf("json quebrado: %d", code)
	}
	// falha ao carregar: explica, em streaming e fora dele
	if _, body := tt.post(t, `{"model":"qwen3-8b","stream":true,"messages":[{"role":"user","content":"oi"}]}`); !strings.Contains(body, "arquivo corrompido") {
		t.Errorf("erro ao carregar (stream): %s", body)
	}
	if code, body := tt.post(t, `{"model":"qwen3-8b","messages":[{"role":"user","content":"oi"}]}`); code != 500 || !strings.Contains(body, "arquivo corrompido") {
		t.Errorf("erro ao carregar: %d %s", code, body)
	}
	// so 127.0.0.1, e nada vindo de pagina no navegador
	for _, c := range []struct{ host, origin string }{{"evil.example", ""}, {"", "https://evil.example"}} {
		req, _ := http.NewRequest("GET", tt.srv.URL+"/v1/models", nil)
		if c.host != "" {
			req.Host = c.host
		}
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		resp, _ := http.DefaultClient.Do(req)
		if resp.StatusCode != 403 {
			t.Errorf("host %q origin %q: %d", c.host, c.origin, resp.StatusCode)
		}
	}
}

// Quem desiste no meio (fecha a conexao) para o download e a resposta, e a
// proxima pergunta funciona.
func TestDesistir(t *testing.T) {
	tt := newTester(t)
	for _, body := range []string{
		`{"model":"llama3.2-1b","stream":true,"messages":[{"role":"user","content":"oi"}]}`,
		`{"model":"qwen3-4b","stream":true,"messages":[{"role":"user","content":"devagar"}]}`,
	} {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, "POST", tt.srv.URL+"/v1/chat/completions", strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		bufio.NewReader(resp.Body).ReadString('\n') // chegou o primeiro pedaco
		cancel()
		resp.Body.Close()
	}
	finished := make(chan string)
	go func() {
		_, body := tt.post(t, `{"model":"qwen3-4b","stream":true,"messages":[{"role":"user","content":"oi"}]}`)
		finished <- body
	}()
	select {
	case body := <-finished:
		if _, _, text, _, _, _ := sse(body); text != "Olá, tudo bem?" {
			t.Errorf("depois de desistir: %s", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("travou depois de desistir")
	}
}

// TestMaxTokens: uma IA que nao para sozinha tem que parar no max_tokens,
// com finish_reason length, e o motor fica livre para a proxima. O pensamento
// tambem conta no limite, como na API da OpenAI.
func TestMaxTokens(t *testing.T) {
	tt := newTester(t)
	for _, campo := range []string{"max_tokens", "max_completion_tokens"} {
		code, body := tt.post(t, `{"model":"qwen3-4b","`+campo+`":5,"messages":[{"role":"user","content":"sem fim"}]}`)
		var res struct {
			Choices []struct {
				Message      struct{ Content string } `json:"message"`
				FinishReason string                   `json:"finish_reason"`
			} `json:"choices"`
		}
		if code != 200 || json.Unmarshal([]byte(body), &res) != nil || len(res.Choices) != 1 {
			t.Fatalf("%s: %d %s", campo, code, body)
		}
		if c := res.Choices[0]; c.FinishReason != "length" || c.Message.Content != "Olá, tudo bem? bla bla" {
			t.Fatalf("%s: %+v", campo, c)
		}
	}
	_, body := tt.post(t, `{"model":"qwen3-4b","stream":true,"max_tokens":4,"messages":[{"role":"user","content":"sem fim"}]}`)
	if _, _, text, _, errMsg, done := sse(body); text != "Olá, tudo bem? bla" || !done || errMsg != "" {
		t.Fatalf("streaming: %q %v %q", text, done, errMsg)
	}
	if !strings.Contains(body, `"finish_reason":"length"`) {
		t.Fatalf("sem length no streaming: %s", body)
	}
	if _, body := tt.post(t, `{"model":"qwen3-4b","messages":[{"role":"user","content":"oi"}]}`); !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Fatalf("depois do corte: %s", body)
	}
}
