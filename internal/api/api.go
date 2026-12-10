// Package api e o servidor local do Open-LLMs no formato da API de chat que
// os apps de IA ja entendem (/v1/models e /v1/chat/completions, com
// streaming). Qualquer IA do catalogo funciona: se ainda nao estiver
// baixada, baixa; se outra estiver carregada, troca. Roda no motor proprio
// ou no llama.cpp, separa o raciocinio da resposta e usa a memoria do
// usuario.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/backend"
	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/chat"
	"github.com/OpenWorld-lab/Open-LLMs/internal/memory"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
	"github.com/OpenWorld-lab/Open-LLMs/model"
)

// Opener abre uma IA (baixando o que faltar). prog recebe o que esta
// acontecendo e o andamento em bytes.
type Opener func(ctx context.Context, r runner.Runner, m catalog.Model, ramGB float64, motor bool, prog func(label string, done, total int64)) (backend.Backend, error)

type Server struct {
	R       runner.Runner
	Info    sys.Info
	Version string
	Open    Opener

	gen sync.Mutex // uma resposta por vez: a IA e uma so

	mu     sync.Mutex
	be     backend.Backend
	active string // id da IA carregada
	motor  bool
	cached []backend.Msg // conversa que o motor tem no cache
	status string        // o que esta fazendo agora (para /v1/status)
	steers map[string]*steer

	train     *TrainState            // o treino atual (ou o ultimo)
	loraCache map[string]*model.Lora // LoRAs ja lidos do disco
	loraOn    string                 // o LoRA ligado na IA carregada ("" nenhum)
}

// steer e um ajuste de comportamento medido numa IA: a diferenca entre o
// pensamento medio dos exemplos do jeito A e do jeito B, na camada escolhida.
type steer struct {
	layer int
	vec   []float32
}

func New(r runner.Runner, info sys.Info, version string) *Server {
	return &Server{R: r, Info: info, Version: version, Open: OpenBackend}
}

// OpenBackend instala o que faltar e abre a IA no motor escolhido.
func OpenBackend(ctx context.Context, r runner.Runner, mo catalog.Model, ram float64, motor bool, prog func(string, int64, int64)) (backend.Backend, error) {
	step := func(label string) func(int64, int64) { return func(d, t int64) { prog(label, d, t) } }
	if !motor && !r.HasEngine() {
		if err := r.InstallEngineCtx(ctx, step("Instalando o llama.cpp")); err != nil {
			return nil, err
		}
	}
	if !r.HasModel(mo) {
		if err := r.InstallModelCtx(ctx, mo, step("Baixando "+mo.Label)); err != nil {
			return nil, err
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	prog("Carregando "+mo.Label, 0, 0)
	if motor {
		return backend.OpenMotor(r.ModelPath(mo), ram)
	}
	return backend.StartLlama(r, mo, ram)
}

// Listen atende em 127.0.0.1:port (0 = porta livre) e devolve a porta.
func (s *Server) Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
}

// Close fecha a IA carregada.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.be != nil {
		s.be.Close()
		s.be = nil
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("GET /v1/status", s.state)
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("POST /v1/ajuste", s.measure)
	mux.HandleFunc("DELETE /v1/ajuste", s.dropSteer)
	mux.HandleFunc("POST /v1/treino", s.startTrain)
	mux.HandleFunc("GET /v1/treino", s.trainState)
	mux.HandleFunc("DELETE /v1/treino", s.stopTrain)
	mux.HandleFunc("GET /v1/lora", s.loras)
	mux.HandleFunc("DELETE /v1/lora", s.dropLora)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// so quem esta neste PC: um site aberto no navegador nao chega aqui
		// trocando o nome do endereco (DNS rebinding)
		h := r.Host
		if i := strings.LastIndexByte(h, ':'); i >= 0 {
			h = h[:i]
		}
		if h != "127.0.0.1" && h != "localhost" && h != "[::1]" {
			fail(w, 403, "acesso so por 127.0.0.1")
			return
		}
		if r.Header.Get("Origin") != "" {
			fail(w, 403, "acesso pelo navegador nao e permitido")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// ---------- /v1/models ----------

type modelInfo struct {
	ID      string    `json:"id"`
	Object  string    `json:"object"`
	Created int64     `json:"created"`
	OwnedBy string    `json:"owned_by"`
	Info    extraInfo `json:"open_llms"`
}

type extraInfo struct {
	Nome       string  `json:"nome"`
	Familia    string  `json:"familia"`
	Forte      string  `json:"forte"`
	TamanhoGB  float64 `json:"tamanho_gb"`
	RAMMin     int     `json:"ram_min_gb"`
	Cabe       int     `json:"cabe"` // 0 cabe, 1 apertado, 2 nao cabe
	Baixada    bool    `json:"baixada"`
	MotorProp  bool    `json:"motor_proprio"`
	Convertida bool    `json:"convertida"`
	Carregada  bool    `json:"carregada"`
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	active := s.active
	s.mu.Unlock()
	data := []modelInfo{}
	for _, m := range catalog.Models {
		data = append(data, modelInfo{m.ID, "model", 0, "open-llms", extraInfo{
			m.Label, m.Family, m.Strong, m.SizeGB, m.MinRAM(), m.Fit(s.Info.RAMGB),
			s.R.HasModel(m), m.OwnMotor, m.Local, m.ID == active}})
	}
	// as IAs treinadas aparecem como IAs novas: "base+nome"
	for _, li := range s.savedLoras() {
		m, ok := catalog.ByID(li.Modelo)
		if !ok {
			continue
		}
		data = append(data, modelInfo{m.ID + "+" + li.Nome, "model", li.Data.Unix(), "open-llms", extraInfo{
			m.Label + " + " + li.Nome, m.Family, fmt.Sprintf("Treinada com %d exemplos.", li.Exemplos), m.SizeGB, m.MinRAM(),
			m.Fit(s.Info.RAMGB), s.R.HasModel(m), true, m.Local, false}})
	}
	writeJSON(w, map[string]any{"object": "list", "data": data})
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := map[string]any{
		"versao": s.Version, "ativa": s.active, "motor_proprio": s.motor, "fazendo": s.status,
		"memoria": len(memory.Load(s.R.Home)), "pasta": s.R.Home,
		"pc": map[string]any{"cpu": sys.ShortCPU(s.Info.CPU), "threads": s.Info.Threads, "ram_gb": s.Info.RAMGB},
	}
	if s.be != nil {
		st["contexto_max"] = s.be.CtxMax()
	}
	writeJSON(w, st)
}

// ---------- /v1/chat/completions ----------

type chatReq struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
	// limite de palavras (tokens) da resposta; o max_completion_tokens e o
	// nome novo do mesmo campo
	MaxTokens     int `json:"max_tokens"`
	MaxCompletion int `json:"max_completion_tokens"`
	Messages      []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Extra struct {
		Motor string `json:"motor"` // "proprio" ou "llama.cpp"; vazio: o proprio quando der
		// Cerebro manda, a cada palavra, o que a IA fez por dentro
		Cerebro bool `json:"cerebro"`
		// Ajuste usa o ajuste de comportamento medido nesta IA, com esta
		// forca (positiva puxa para o jeito A, negativa para o B)
		Ajuste *float64 `json:"ajuste"`
		// Lora usa uma versao treinada da IA (o nome do treino)
		Lora string `json:"lora"`
		// SemMemoria nao poe a memoria do usuario (provas do treino)
		SemMemoria bool `json:"sem_memoria"`
		// MemoriaAuto false: nao guarda sozinha o que a pessoa contou de si
		MemoriaAuto *bool `json:"memoria_auto"`
	} `json:"open_llms"`
}

// text aceita conteudo em texto ou na forma de partes [{type:text,text:...}].
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, p := range parts {
		if p.Text != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	var req chatReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, 400, "pedido invalido: "+err.Error())
		return
	}
	base, trained, _ := strings.Cut(strings.TrimPrefix(req.Model, "open-llms/"), "+")
	mo, ok := catalog.ByID(base)
	if !ok {
		fail(w, 404, fmt.Sprintf("a IA %q nao existe no catalogo do Open-LLMs", req.Model))
		return
	}
	if req.Extra.Lora == "" {
		req.Extra.Lora = trained
	}
	req.Extra.Lora = LoraName(req.Extra.Lora)
	motor := mo.OwnMotor && (req.Extra.Motor != "llama.cpp" || req.Extra.Lora != "")

	var system []string
	var hist []backend.Msg
	for _, m := range req.Messages {
		t := text(m.Content)
		switch m.Role {
		case "system", "developer":
			if strings.TrimSpace(t) != "" {
				system = append(system, t)
			}
		case "assistant":
			hist = append(hist, backend.Msg{Role: "assistant", Content: t})
		default: // user, tool
			if n := len(hist); n > 0 && hist[n-1].Role == "user" {
				hist[n-1].Content += "\n\n" + t
			} else {
				hist = append(hist, backend.Msg{Role: "user", Content: t})
			}
		}
	}
	if len(hist) == 0 || hist[len(hist)-1].Role != "user" {
		fail(w, 400, "a conversa precisa terminar com uma mensagem do usuario")
		return
	}
	// "lembra que..." vai para a memoria, em qualquer app que use a API
	// memoria automatica: so para mensagens que a pessoa escreveu (nao
	// resultados de ferramenta) e quando ela nao pediu "lembra que..."
	autoMem := ""
	if !req.Extra.SemMemoria {
		last := hist[len(hist)-1].Content
		if fact, ok := memory.Detect(last); ok {
			memory.Add(s.R.Home, fact)
		} else if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" &&
			(req.Extra.MemoriaAuto == nil || *req.Extra.MemoriaAuto) && memory.Worth(last) {
			autoMem = last
		}
		if p := memory.Prompt(memory.Load(s.R.Home)); p != "" {
			system = append(system, p)
		}
	}

	out := newOut(w, req.Stream, mo.ID)
	s.gen.Lock()
	defer s.gen.Unlock()

	be, err := s.ensure(r.Context(), mo, motor, out.status)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		out.fail(err)
		return
	}
	if motor {
		// o motor nao tem lugar para instrucoes de sistema: vao na frente
		// da primeira mensagem
		if len(system) > 0 {
			h := append([]backend.Msg(nil), hist...)
			h[0].Content = strings.Join(system, "\n\n") + "\n\n" + h[0].Content
			hist = h
		}
	} else if len(system) > 0 {
		hist = append([]backend.Msg{{Role: "system", Content: strings.Join(system, "\n\n")}}, hist...)
	}

	if err := s.useLora(mo.ID, be, req.Extra.Lora); err != nil {
		out.fail(err)
		return
	}
	s.mu.Lock()
	// o motor guarda a conversa no cache; se o app mandou outra conversa,
	// comeca do zero (senao uma conversa vazaria para a outra)
	if !same(s.cached, hist[:len(hist)-1]) {
		be.Reset()
	}
	s.status = "Respondendo"
	s.mu.Unlock()

	if sb, ok := be.(backend.Steerer); ok && req.Extra.Ajuste != nil {
		s.mu.Lock()
		st := s.steers[mo.ID]
		s.mu.Unlock()
		if st == nil {
			out.fail(errors.New("esta IA ainda nao tem um ajuste medido: meca o ajuste de novo"))
			return
		}
		v := make([][]float32, st.layer+1)
		v[st.layer] = make([]float32, len(st.vec))
		for i, x := range st.vec {
			v[st.layer][i] = x * float32(*req.Extra.Ajuste)
		}
		sb.SetSteer(v)
		defer sb.SetSteer(nil)
		be.Reset() // a resposta nova nao pode usar o cache feito sem o ajuste
		s.mu.Lock()
		s.cached = nil
		s.mu.Unlock()
	}
	if t, ok := be.(backend.Tracer); ok && req.Extra.Cerebro && req.Stream {
		t.SetTrace(func(st chat.Step) {
			out.chunk(map[string]any{}, nil, map[string]any{"open_llms": map[string]any{"cerebro": st}})
		})
		defer t.SetTrace(nil)
	}
	limit := req.MaxTokens
	if req.MaxCompletion > 0 {
		limit = req.MaxCompletion
	}
	lim, exact := be.(backend.Limiter)
	if exact {
		lim.SetMaxTokens(limit) // o motor conta os tokens de verdade
		defer lim.SetMaxTokens(0)
	}
	gctx, stopGen := context.WithCancel(r.Context())
	defer stopGen()
	var answer strings.Builder
	n, cut := 0, false
	st, err := be.Send(gctx, hist, func(t string, thinking bool) {
		if cut {
			return
		}
		if !thinking {
			answer.WriteString(t)
		}
		out.delta(t, thinking)
		if n++; !exact && limit > 0 && n >= limit {
			cut = true
			stopGen() // chegou no max_tokens: para de escrever
		}
	})
	if exact && st.Cut && err == nil {
		out.finish = "length"
	}
	if cut && r.Context().Err() == nil {
		err = nil
		out.finish = "length"
	}
	s.mu.Lock()
	s.status = ""
	if err == nil && !cut {
		s.cached = append(append([]backend.Msg(nil), hist...), backend.Msg{Role: "assistant", Content: answer.String()})
	} else {
		s.cached = nil // erro ou resposta cortada: a proxima comeca do zero
	}
	s.mu.Unlock()
	if err != nil && r.Context().Err() == nil {
		out.fail(err)
		return
	}
	out.done(st)
	if err == nil && autoMem != "" {
		s.remember(be, autoMem)
	}
}

// remember pede para a IA (ja carregada, ainda com a vez) anotar o que a
// pessoa contou de si, e guarda na memoria. Roda depois da resposta ir para
// o app, entao a pessoa nao espera por isso.
func (s *Server) remember(be backend.Backend, msg string) {
	known := memory.Load(s.R.Home)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	s.mu.Lock()
	s.status, s.cached = "Anotando na memória", nil
	s.mu.Unlock()
	if lim, ok := be.(backend.Limiter); ok {
		lim.SetMaxTokens(150) // uns fatos curtos cabem nisso
		defer lim.SetMaxTokens(0)
	}
	be.Reset() // a conversa do cache nao serve para este pedido
	var out strings.Builder
	_, err := be.Send(ctx, []backend.Msg{{Role: "user", Content: memory.ExtractPrompt(msg, known)}}, func(t string, thinking bool) {
		if thinking {
			return
		}
		out.WriteString(t)
		if out.Len() > 600 { // ja passou do que uns fatos curtos precisam
			cancel()
		}
	})
	be.Reset()
	s.mu.Lock()
	s.status = ""
	s.mu.Unlock()
	if err != nil && ctx.Err() == nil {
		return
	}
	for _, f := range memory.ParseFacts(out.String(), msg, known) {
		memory.Add(s.R.Home, f)
	}
}

// ---------- /v1/ajuste: ajuste de comportamento ----------

type measureReq struct {
	Model string   `json:"model"`
	A     []string `json:"a"`
	B     []string `json:"b"`
}

// measure passa os exemplos dos dois jeitos pela IA, acha a camada em que
// eles mais se separam e guarda a diferenca para usar nas respostas.
func (s *Server) measure(w http.ResponseWriter, r *http.Request) {
	var req measureReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, 400, "pedido invalido: "+err.Error())
		return
	}
	mo, ok := catalog.ByID(strings.TrimPrefix(req.Model, "open-llms/"))
	if !ok {
		fail(w, 404, fmt.Sprintf("a IA %q nao existe no catalogo do Open-LLMs", req.Model))
		return
	}
	if !mo.OwnMotor {
		fail(w, 400, "o ajuste so funciona nas IAs do motor do Open-LLMs")
		return
	}
	if len(nonEmpty(req.A)) == 0 || len(nonEmpty(req.B)) == 0 {
		fail(w, 400, "escreva pelo menos um exemplo de cada jeito")
		return
	}
	s.gen.Lock()
	defer s.gen.Unlock()
	be, err := s.ensure(r.Context(), mo, true, func(string, int64, int64) {})
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	sb, ok := be.(backend.Steerer)
	if !ok {
		fail(w, 400, "esta IA nao aceita ajuste")
		return
	}
	s.mu.Lock()
	s.status, s.cached = "Medindo o ajuste", nil
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.status = ""; s.mu.Unlock() }()
	ma, err := sb.Measure(r.Context(), nonEmpty(req.A))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	mb, err := sb.Measure(r.Context(), nonEmpty(req.B))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	layer, sep := bestLayer(ma, mb)
	vec := make([]float32, len(ma[layer]))
	for i := range vec {
		vec[i] = ma[layer][i] - mb[layer][i]
	}
	s.mu.Lock()
	if s.steers == nil {
		s.steers = map[string]*steer{}
	}
	s.steers[mo.ID] = &steer{layer: layer, vec: vec}
	s.mu.Unlock()
	writeJSON(w, map[string]any{"camada": layer, "camadas": len(ma), "separacao": sep})
}

func (s *Server) dropSteer(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.steers = nil
	s.mu.Unlock()
	writeJSON(w, map[string]any{"ok": true})
}

func nonEmpty(v []string) []string {
	var out []string
	for _, t := range v {
		if strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}

// bestLayer mede, em cada camada, o quanto o pensamento medio dos dois
// jeitos se separa (o tamanho da diferenca dividido pelo tamanho do
// pensamento) e escolhe a camada que mais separa entre o primeiro e o ultimo
// quarto (as do comeco ainda leem palavras soltas; as do fim ja escolhem a
// proxima palavra).
func bestLayer(a, b [][]float32) (int, []float32) {
	n := min(len(a), len(b))
	sep := make([]float32, n)
	for l := 0; l < n; l++ {
		var d, sa, sb float64
		for i := range a[l] {
			x := float64(a[l][i] - b[l][i])
			d += x * x
			sa += float64(a[l][i]) * float64(a[l][i])
			sb += float64(b[l][i]) * float64(b[l][i])
		}
		sep[l] = float32(math.Round(math.Sqrt(d)/((math.Sqrt(sa)+math.Sqrt(sb))/2+1e-6)*1000) / 1000)
	}
	lo, hi := n/4, max(n/4+1, 3*n/4)
	best := lo
	for l := lo; l < hi && l < n; l++ {
		if sep[l] > sep[best] {
			best = l
		}
	}
	return best, sep
}

func same(a, b []backend.Msg) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Role != b[i].Role || strings.TrimSpace(a[i].Content) != strings.TrimSpace(b[i].Content) {
			return false
		}
	}
	return true
}

// ensure deixa a IA pedida carregada, no motor pedido.
func (s *Server) ensure(ctx context.Context, mo catalog.Model, motor bool, status func(string, int64, int64)) (backend.Backend, error) {
	s.mu.Lock()
	if s.be != nil && s.active == mo.ID && s.motor == motor {
		be := s.be
		s.mu.Unlock()
		return be, nil
	}
	if j := s.train; j != nil && j.tr != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("treinando %s agora: espere o treino acabar ou pare ele", j.Nome)
	}
	s.loraOn = ""
	if s.be != nil {
		s.be.Close()
		s.be, s.active, s.cached = nil, "", nil
	}
	s.mu.Unlock()

	last := time.Time{}
	be, err := s.Open(ctx, s.R, mo, s.Info.RAMGB, motor, func(label string, done, total int64) {
		s.mu.Lock()
		s.status = label
		s.mu.Unlock()
		if time.Since(last) < 250*time.Millisecond && done < total {
			return
		}
		last = time.Now()
		status(label, done, total)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = ""
	if err == nil && ctx.Err() != nil {
		be.Close()
		err = ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	s.be, s.active, s.motor = be, mo.ID, motor
	return be, nil
}

// ---------- saida: streaming (SSE) ou resposta inteira ----------

type out struct {
	w      http.ResponseWriter
	stream bool
	model  string
	id     string
	start  time.Time
	think  strings.Builder
	text   strings.Builder
	head   bool
	finish string // por que parou: stop, ou length no max_tokens
}

func newOut(w http.ResponseWriter, stream bool, model string) *out {
	return &out{w: w, stream: stream, model: model, id: fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()), start: time.Now(), finish: "stop"}
}

func (o *out) chunk(delta map[string]any, finish any, extra map[string]any) {
	if !o.head {
		o.w.Header().Set("Content-Type", "text/event-stream")
		o.w.Header().Set("Cache-Control", "no-cache")
		o.head = true
	}
	c := map[string]any{"id": o.id, "object": "chat.completion.chunk", "created": o.start.Unix(), "model": o.model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
	for k, v := range extra {
		c[k] = v
	}
	b, _ := json.Marshal(c)
	fmt.Fprintf(o.w, "data: %s\n\n", b)
	if f, ok := o.w.(http.Flusher); ok {
		f.Flush()
	}
}

// status avisa o que esta acontecendo antes da resposta (baixando, carregando).
func (o *out) status(label string, done, total int64) {
	if o.stream {
		o.chunk(map[string]any{}, nil, map[string]any{"open_llms": map[string]any{"status": label, "feito": done, "total": total}})
	}
}

func (o *out) delta(t string, thinking bool) {
	if thinking {
		o.think.WriteString(t)
	} else {
		o.text.WriteString(t)
	}
	if !o.stream {
		return
	}
	if thinking {
		o.chunk(map[string]any{"reasoning_content": t}, nil, nil)
	} else {
		o.chunk(map[string]any{"content": t}, nil, nil)
	}
}

func (o *out) done(st backend.Stats) {
	usage := map[string]any{"completion_tokens": st.Tokens, "total_tokens": st.Ctx}
	extra := map[string]any{"usage": usage, "open_llms": map[string]any{"tok_s": st.TokS, "contexto": st.Ctx, "segundos": time.Since(o.start).Seconds()}}
	if o.stream {
		o.chunk(map[string]any{}, o.finish, extra)
		fmt.Fprint(o.w, "data: [DONE]\n\n")
		return
	}
	msg := map[string]any{"role": "assistant", "content": o.text.String()}
	if o.think.Len() > 0 {
		msg["reasoning_content"] = o.think.String()
	}
	res := map[string]any{"id": o.id, "object": "chat.completion", "created": o.start.Unix(), "model": o.model,
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": o.finish}}}
	for k, v := range extra {
		res[k] = v
	}
	writeJSON(o.w, res)
}

func (o *out) fail(err error) {
	if o.head {
		b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": err.Error(), "type": "open_llms"}})
		fmt.Fprintf(o.w, "data: %s\n\n", b)
		if f, ok := o.w.(http.Flusher); ok {
			f.Flush()
		}
		return
	}
	fail(o.w, 500, err.Error())
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": "open_llms"}})
}
