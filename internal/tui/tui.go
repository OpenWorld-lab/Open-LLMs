// Package tui e a interface do Open-LLMs no terminal.
//
// Duas telas: a inicial (logo, caixa de texto e dica) e a da conversa
// (mensagens a esquerda, painel com contexto e maquina a direita).
// Ctrl+P abre o seletor de IA e Ctrl+K a lista de comandos, por cima da tela.
package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"github.com/OpenWorld-lab/Open-LLMs/internal/backend"
	"github.com/OpenWorld-lab/Open-LLMs/internal/catalog"
	"github.com/OpenWorld-lab/Open-LLMs/internal/history"
	"github.com/OpenWorld-lab/Open-LLMs/internal/memory"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
	"github.com/OpenWorld-lab/Open-LLMs/internal/update"
)

type phase int

const (
	idle phase = iota
	downloading
	loading
	ready
	generating
)

type overlay int

const (
	ovNone overlay = iota
	ovModels
	ovCommands
	ovHistory
	ovMemory
)

type message struct {
	user     bool
	model    string
	text     string
	think    string
	stats    string
	err      string
	rendered string // markdown ja renderizado (so depois de terminar)
}

// mensagens que chegam das goroutines
type (
	progressMsg struct {
		label       string
		done, total int64
	}
	loadedMsg struct {
		be  backend.Backend
		err error
	}
	deltaMsg struct {
		text  string
		think bool
	}
	doneMsg struct {
		st  backend.Stats
		dur time.Duration
		err error
	}
)

var prog *tea.Program

type Model struct {
	r       runner.Runner
	info    sys.Info
	version string

	w, h      int
	cur       int // IA escolhida (pode ainda nao estar carregada)
	active    int // IA carregada, -1 = nenhuma
	motor     bool
	be        backend.Backend
	ph        phase
	pLabel    string
	pDone     int64
	pTotal    int64
	loadStart time.Time
	msgs      []message
	cancel    context.CancelFunc
	pending   string // mensagem que sai assim que a IA carregar
	confirm   int    // IA a apagar, -1 = nenhuma
	notice    string
	upd, updV string // estado da atualizacao (veja updOK...) e versao nova
	genStart  time.Time
	genChars  int
	lastTokS  float64
	ctxUsed   int
	tip       string
	homeShown string // pasta mostrada no rodape (so para os prints)

	ov    overlay
	q     string
	ovCur int

	conv     *history.Conv  // conversa atual no disco (nil = ainda nao salva)
	convs    []history.Conv // lista do historico aberta no Ctrl+R
	mem      []string       // fatos da memoria (na tela da memoria)
	keepMsgs bool           // ao carregar a IA, manter a conversa (veio do historico)

	vp  viewport.Model
	ta  textarea.Model
	sp  spinner.Model
	bar progress.Model
	md  *glamour.TermRenderer
	mdW int
}

var tips = []string{
	"Ctrl+P troca de IA a qualquer momento.",
	"Esc para a resposta no meio.",
	"Ctrl+J pula linha sem enviar a mensagem.",
	"Bolinha verde no seletor = a IA cabe na sua RAM.",
	"Com a IA carregada, a API compatível com OpenAI fica em http://127.0.0.1:8080.",
	"Nas IAs marcadas com motor próprio, Ctrl+E troca para o motor do Open-LLMs.",
	"Ctrl+N começa uma conversa nova e libera a memória da conversa.",
	"Ctrl+R abre o histórico: suas conversas ficam salvas no PC.",
	"Escreva \"lembra que…\" e todas as IAs vão saber disso nas próximas conversas (Ctrl+L mostra a memória).",
	"Na primeira vez a IA é baixada; depois abre na hora, mesmo sem internet.",
}

func mkWidgets() (textarea.Model, spinner.Model, viewport.Model, progress.Model) {
	ta := textarea.New()
	ta.Placeholder = "Pergunte qualquer coisa…"
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.CharLimit = 0
	ta.SetHeight(3)
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Placeholder = sDim
	ta.BlurredStyle.Placeholder = sDim
	ta.FocusedStyle.Text = sText
	ta.BlurredStyle.Text = sText2
	ta.KeyMap.InsertNewline.SetKeys("ctrl+j", "alt+enter")
	ta.Focus()
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(sAccent))
	vp := viewport.New(80, 20)
	vp.KeyMap = viewport.KeyMap{} // rolagem por PgUp/PgDn (tratado em key)
	bar := progress.New(progress.WithGradient("#38c8ff", "#1d4ed8"), progress.WithoutPercentage())
	return ta, sp, vp, bar
}

func newModel(r runner.Runner, info sys.Info, version string) *Model {
	m := &Model{r: r, info: info, version: version, active: -1, confirm: -1}
	m.ta, m.sp, m.vp, m.bar = mkWidgets()
	m.cur = m.defaultModel()
	m.tip = tips[time.Now().Unix()%int64(len(tips))]
	return m
}

func Run(r runner.Runner, info sys.Info, version string) error {
	m := newModel(r, info, version)
	prog = tea.NewProgram(m, tea.WithAltScreen())
	_, err := prog.Run()
	if m.cancel != nil {
		m.cancel()
	}
	if m.be != nil {
		m.be.Close()
	}
	return err
}

func (m *Model) lastFile() string { return filepath.Join(m.r.Home, "ultima-ia.txt") }

// defaultModel: a ultima usada; senao a maior ja baixada que cabe; senao a maior que cabe.
func (m *Model) defaultModel() int {
	if b, err := os.ReadFile(m.lastFile()); err == nil {
		id := strings.TrimSpace(string(b))
		for i, mo := range catalog.Models {
			if mo.ID == id {
				return i
			}
		}
	}
	best, bestHave := -1, -1
	for i, mo := range catalog.Models {
		if mo.Fit(m.info.RAMGB) != 0 {
			continue
		}
		if m.r.HasModel(mo) && (bestHave < 0 || mo.SizeGB > catalog.Models[bestHave].SizeGB) {
			bestHave = i
		}
		if best < 0 || mo.SizeGB > catalog.Models[best].SizeGB {
			best = i
		}
	}
	switch {
	case bestHave >= 0:
		return bestHave
	case best >= 0:
		return best
	}
	return len(catalog.Models) - 1
}

// updMsg muda o estado da atualizacao mostrado no topo.
type updMsg struct{ state, v string }

// estados da atualizacao
const (
	updOK       = "ok"       // em dia
	updOffline  = "offline"  // nao deu para conferir
	updDownload = "baixando" // versao nova sendo baixada
	updReady    = "pronta"   // baixada: vale ao abrir de novo
	updFailed   = "falhou"   // nao conseguiu trocar
)

// updEvery e de quanto em quanto tempo o app aberto confere se saiu versao nova.
var updEvery = 5 * time.Minute

type updTickMsg struct{}

func checkUpdate(current string) tea.Cmd {
	return func() tea.Msg {
		latest, err := update.Latest()
		if err != nil {
			return updMsg{updOffline, ""}
		}
		if !update.Newer(latest, current) {
			return updMsg{updOK, ""}
		}
		return updMsg{updDownload, latest}
	}
}

func installUpdate(v string) tea.Cmd {
	return func() tea.Msg {
		exe, err := update.Exe()
		if err == nil {
			err = update.Install(v, exe, nil)
		}
		if err != nil {
			return updMsg{updFailed, v}
		}
		return updMsg{updReady, v}
	}
}

func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.sp.Tick, textarea.Blink}
	if _, err := update.Parse(m.version); err == nil && !update.Disabled() {
		cmds = append(cmds, checkUpdate(m.version))
	}
	return tea.Batch(cmds...)
}

func (m *Model) busy() bool { return m.ph == downloading || m.ph == loading || m.ph == generating }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.layout()
		m.refresh()
	case spinner.TickMsg:
		var c tea.Cmd
		m.sp, c = m.sp.Update(msg)
		cmds = append(cmds, c)
		if m.ph == generating || m.ph == loading {
			m.refresh()
		}
	case updMsg:
		m.upd, m.updV = msg.state, msg.v
		if msg.state == updDownload {
			cmds = append(cmds, installUpdate(msg.v))
		}
		if msg.state == updOK || msg.state == updOffline {
			// o app pode ficar aberto por horas: confere de novo depois
			cmds = append(cmds, tea.Tick(updEvery, func(time.Time) tea.Msg { return updTickMsg{} }))
		}
		m.refresh()
	case updTickMsg:
		cmds = append(cmds, checkUpdate(m.version))
	case progressMsg:
		if m.active < 0 {
			break // carregamento ja falhou ou foi cancelado
		}
		m.ph, m.pLabel, m.pDone, m.pTotal = downloading, msg.label, msg.done, msg.total
		if msg.label == "" {
			m.ph, m.loadStart = loading, time.Now()
		}
	case loadedMsg:
		if msg.err != nil {
			m.ph, m.active, m.pending = idle, -1, ""
			m.notice = sErr.Render("Não deu certo: " + msg.err.Error())
			break
		}
		m.be, m.ph, m.notice, m.ctxUsed = msg.be, ready, "", 0
		os.WriteFile(m.lastFile(), []byte(catalog.Models[m.active].ID), 0o644)
		if m.pending != "" {
			t := m.pending
			m.pending = ""
			m.send(t)
		}
	case deltaMsg:
		last := &m.msgs[len(m.msgs)-1]
		if msg.think {
			last.think += msg.text
		} else {
			last.text += msg.text
			m.genChars += len(msg.text)
		}
		m.refresh()
	case doneMsg:
		last := &m.msgs[len(m.msgs)-1]
		if msg.err != nil {
			last.err = msg.err.Error()
		}
		var st []string
		if msg.st.TokS > 0 {
			m.lastTokS = msg.st.TokS
			st = append(st, comma(msg.st.TokS)+" tok/s")
		}
		if msg.st.Tokens > 0 {
			st = append(st, fmt.Sprintf("%d tokens", msg.st.Tokens))
		}
		st = append(st, comma(msg.dur.Seconds())+" s")
		last.stats = strings.Join(st, " · ")
		if msg.st.Ctx > 0 {
			m.ctxUsed = msg.st.Ctx
		}
		last.rendered = m.markdown(last.text)
		m.ph, m.cancel = ready, nil
		m.saveConv()
		m.refresh()
	case tea.KeyMsg:
		c, swallow := m.key(msg)
		if swallow {
			return m, c
		}
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

func comma(x float64) string { return strings.Replace(fmt.Sprintf("%.1f", x), ".", ",", 1) }

// key trata o teclado. swallow=true quando a tecla nao vai para a caixa de texto.
func (m *Model) key(k tea.KeyMsg) (tea.Cmd, bool) {
	s := k.String()
	if m.confirm >= 0 {
		mo := catalog.Models[m.confirm]
		if s == "s" || s == "S" {
			if err := os.Remove(m.r.ModelPath(mo)); err != nil {
				m.notice = sErr.Render("Não consegui apagar: " + err.Error())
			} else {
				m.notice = sOK.Render(mo.Label + " apagada do disco.")
			}
		} else {
			m.notice = sDim.Render("Nada foi apagado.")
		}
		m.confirm = -1
		return nil, true
	}
	if s == "ctrl+c" {
		return tea.Quit, true
	}
	if m.ov != ovNone {
		return m.overlayKey(k), true
	}
	switch s {
	case "ctrl+p":
		m.open(ovModels)
	case "ctrl+k":
		m.open(ovCommands)
	case "esc":
		if m.ph == generating && m.cancel != nil {
			m.cancel()
		}
	case "pgup":
		m.vp.HalfViewUp()
	case "pgdown":
		m.vp.HalfViewDown()
	case "ctrl+n":
		m.newChat()
	case "ctrl+r":
		m.openHistory()
	case "ctrl+l":
		m.openMemory()
	case "ctrl+o":
		m.openWeb()
	case "ctrl+e":
		m.toggleMotor()
	case "enter":
		m.submit()
	default:
		var c tea.Cmd
		m.ta, c = m.ta.Update(k)
		return c, false
	}
	return nil, true
}

func (m *Model) open(o overlay) {
	m.ov, m.q, m.ovCur = o, "", 0
	if o == ovModels {
		for i, idx := range m.filtered() {
			if idx == m.cur {
				m.ovCur = i
			}
		}
	}
	m.ta.Blur()
}

func (m *Model) closeOverlay() {
	m.ov = ovNone
	m.ta.Focus()
}

func (m *Model) overlayKey(k tea.KeyMsg) tea.Cmd {
	n := 0
	switch m.ov {
	case ovModels:
		n = len(m.filtered())
	case ovHistory:
		n = len(m.filteredConvs())
	case ovMemory:
		n = len(m.mem)
	default:
		n = len(m.commands())
	}
	switch k.String() {
	case "esc", "ctrl+p", "ctrl+k", "ctrl+r", "ctrl+l":
		m.closeOverlay()
	case "up", "ctrl+up":
		if n > 0 {
			m.ovCur = (m.ovCur - 1 + n) % n
		}
	case "down", "ctrl+down", "tab":
		if n > 0 {
			m.ovCur = (m.ovCur + 1) % n
		}
	case "backspace":
		if r := []rune(m.q); len(r) > 0 {
			m.q, m.ovCur = string(r[:len(r)-1]), 0
		}
	case "ctrl+d":
		if m.ov == ovMemory && n > 0 {
			if err := memory.Delete(m.r.Home, m.ovCur); err != nil {
				m.notice = sErr.Render("Não consegui apagar: " + err.Error())
			}
			m.mem = memory.Load(m.r.Home)
			if m.ovCur > 0 && m.ovCur >= len(m.mem) {
				m.ovCur--
			}
		}
		if m.ov == ovHistory && n > 0 {
			c := m.filteredConvs()[m.ovCur]
			if err := history.Delete(m.r.Home, c.ID); err != nil {
				m.notice = sErr.Render("Não consegui apagar: " + err.Error())
			} else {
				if m.conv != nil && m.conv.ID == c.ID {
					m.conv = nil // a conversa aberta continua na tela, mas vira nova
				}
				m.notice = sDim.Render("Conversa apagada: " + c.Title)
				m.convs = history.List(m.r.Home)
				if m.ovCur > 0 && m.ovCur >= len(m.filteredConvs()) {
					m.ovCur--
				}
			}
		}
		if m.ov == ovModels && n > 0 {
			i := m.filtered()[m.ovCur]
			if m.r.HasModel(catalog.Models[i]) && i != m.active {
				m.confirm = i
				m.closeOverlay()
			}
		}
	case "enter":
		if m.ov == ovMemory {
			if strings.TrimSpace(m.q) != "" {
				m.remember(m.q)
				m.q = ""
				m.mem = memory.Load(m.r.Home)
				m.ovCur = max(0, len(m.mem)-1)
			}
			break
		}
		if n == 0 {
			break
		}
		if m.ov == ovModels {
			i := m.filtered()[m.ovCur]
			m.closeOverlay()
			m.choose(i)
		} else if m.ov == ovHistory {
			c := m.filteredConvs()[m.ovCur]
			m.closeOverlay()
			m.openConv(c.ID)
		} else {
			c := m.commands()[m.ovCur]
			m.closeOverlay()
			c.run()
		}
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			m.q += string(k.Runes)
			if k.Type == tea.KeySpace {
				m.q += " "
			}
			if m.ov != ovMemory {
				m.ovCur = 0
			}
		}
	}
	return nil
}

// filtered devolve os indices das IAs que batem com a busca.
func (m *Model) filtered() []int {
	q := strings.ToLower(strings.TrimSpace(m.q))
	var out []int
	for i, mo := range catalog.Models {
		if q == "" || strings.Contains(strings.ToLower(mo.Label+" "+mo.Family+" "+mo.ID), q) {
			out = append(out, i)
		}
	}
	return out
}

type command struct {
	label, key string
	run        func()
}

func (m *Model) commands() []command {
	cs := []command{
		{"Trocar de IA", "ctrl+p", func() { m.open(ovModels) }},
		{"Nova conversa", "ctrl+n", m.newChat},
		{"Histórico de conversas", "ctrl+r", m.openHistory},
		{"Memória: o que as IAs lembram de você", "ctrl+l", m.openMemory},
	}
	if m.ph == generating {
		cs = append(cs, command{"Parar a resposta", "esc", func() {
			if m.cancel != nil {
				m.cancel()
			}
		}})
	}
	if m.be != nil && m.be.URL() != "" {
		cs = append(cs, command{"Abrir a interface web no navegador", "ctrl+o", m.openWeb})
	}
	if m.active >= 0 && catalog.Models[m.active].OwnMotor {
		to := "motor Open-LLMs (experimental)"
		if m.motor {
			to = "llama.cpp"
		}
		cs = append(cs, command{"Trocar para o " + to, "ctrl+e", m.toggleMotor})
	}
	if m.r.HasModel(catalog.Models[m.cur]) && m.cur != m.active {
		cs = append(cs, command{"Apagar " + catalog.Models[m.cur].Label + " do disco", "", func() { m.confirm = m.cur }})
	}
	cs = append(cs, command{"Sair", "ctrl+c", func() { prog.Quit() }})
	q := strings.ToLower(strings.TrimSpace(m.q))
	if q == "" {
		return cs
	}
	var out []command
	for _, c := range cs {
		if strings.Contains(strings.ToLower(c.label), q) {
			out = append(out, c)
		}
	}
	return out
}

// choose troca a IA escolhida e ja carrega.
func (m *Model) choose(i int) {
	if m.busy() {
		m.notice = sDim.Render("Espere terminar antes de trocar de IA.")
		return
	}
	m.cur = i
	if i == m.active && m.be != nil {
		return
	}
	m.motor = false
	m.load()
}

func (m *Model) newChat() {
	if m.ph == generating {
		return
	}
	if m.be != nil {
		m.be.Reset()
	}
	m.msgs, m.ctxUsed, m.notice, m.conv = nil, 0, "", nil
	m.layout()
}

func (m *Model) openWeb() {
	if m.be == nil || m.be.URL() == "" {
		return
	}
	u := m.be.URL()
	switch runtime.GOOS {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	case "darwin":
		exec.Command("open", u).Start()
	default:
		exec.Command("xdg-open", u).Start()
	}
	m.notice = sDim.Render("Abri " + u + " no navegador.")
}

func (m *Model) toggleMotor() {
	if m.active < 0 || !catalog.Models[m.active].OwnMotor || m.busy() {
		return
	}
	m.cur = m.active
	m.motor = !m.motor
	m.load()
}

func (m *Model) submit() {
	text := strings.TrimSpace(m.ta.Value())
	if text == "" {
		return
	}
	switch {
	case m.ph == generating:
		m.notice = sDim.Render("Espere a resposta terminar (ou Esc para parar).")
	case m.ph == downloading || m.ph == loading:
		m.notice = sDim.Render("A IA ainda está carregando.")
	case m.be != nil && m.active == m.cur:
		m.ta.Reset()
		m.send(text)
	default:
		// nenhuma IA carregada: carrega a escolhida e envia quando ficar pronta
		m.ta.Reset()
		m.pending = text
		m.load()
	}
}

// load baixa (se precisar) e carrega a IA escolhida.
func (m *Model) load() {
	if m.be != nil {
		m.be.Close()
		m.be = nil
	}
	mo := catalog.Models[m.cur]
	if m.active != m.cur && !m.keepMsgs {
		m.msgs, m.ctxUsed, m.conv = nil, 0, nil
	}
	m.keepMsgs = false
	m.active, m.notice = m.cur, ""
	m.ph, m.pLabel, m.pDone, m.pTotal = loading, "", 0, 0
	m.loadStart = time.Now()
	m.layout()
	go loadFn(m.r, mo, m.info.RAMGB, m.motor)
}

// loadFn baixa e carrega em segundo plano; os testes trocam por uma versao vazia.
var loadFn = func(r runner.Runner, mo catalog.Model, ram float64, motor bool) {
	send := func(label string) func(int64, int64) {
		return func(d, t int64) { prog.Send(progressMsg{label, d, t}) }
	}
	var err error
	if !motor && !r.HasEngine() {
		err = r.InstallEngine(send("Instalando o llama.cpp (só CPU)"))
	}
	if err == nil && !r.HasModel(mo) {
		err = r.InstallModel(mo, send("Baixando "+mo.Label))
	}
	if err != nil {
		prog.Send(loadedMsg{err: err})
		return
	}
	prog.Send(progressMsg{})
	var be backend.Backend
	if motor {
		be, err = backend.OpenMotor(r.ModelPath(mo), ram)
	} else {
		be, err = backend.StartLlama(r, mo, ram)
	}
	prog.Send(loadedMsg{be: be, err: err})
}

func (m *Model) send(text string) {
	name := catalog.Models[m.active].Label
	m.msgs = append(m.msgs, message{user: true, text: text}, message{model: name})
	var hist []backend.Msg
	for _, mm := range m.msgs[:len(m.msgs)-1] {
		role := "assistant"
		if mm.user {
			role = "user"
		}
		if mm.text != "" {
			hist = append(hist, backend.Msg{Role: role, Content: mm.text})
		}
	}
	// a memoria entre conversas vai no comeco da primeira mensagem
	if p := memory.Prompt(memory.Load(m.r.Home)); p != "" && len(hist) > 0 {
		hist[0].Content = p + "\n" + hist[0].Content
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.ph, m.genStart, m.genChars, m.notice = cancel, generating, time.Now(), 0, ""
	if f, ok := memory.Detect(text); ok {
		m.remember(f) // guarda antes de responder; vale nas proximas conversas
	}
	m.layout()
	m.refresh()
	be, t0 := m.be, time.Now()
	go func() {
		st, err := be.Send(ctx, hist, func(t string, think bool) { prog.Send(deltaMsg{t, think}) })
		prog.Send(doneMsg{st, time.Since(t0), err})
	}()
}

// ---------- historico ----------

// saveConv grava a conversa atual em disco.
func (m *Model) saveConv() {
	if len(m.msgs) == 0 || m.active < 0 {
		return
	}
	if m.conv == nil {
		m.conv = &history.Conv{ID: history.NewID()}
	}
	m.conv.ModelID = catalog.Models[m.active].ID
	m.conv.Msgs = m.conv.Msgs[:0]
	for _, mm := range m.msgs {
		m.conv.Msgs = append(m.conv.Msgs, history.Msg{User: mm.user, Model: mm.model,
			Text: mm.text, Think: mm.think, Stats: mm.stats, Err: mm.err})
	}
	if err := history.Save(m.r.Home, m.conv); err != nil {
		m.notice = sErr.Render("Não consegui salvar a conversa: " + err.Error())
	}
}

// ---------- memoria entre conversas ----------

func (m *Model) openMemory() {
	m.mem = memory.Load(m.r.Home)
	m.open(ovMemory)
}

// remember guarda um fato na memoria e avisa embaixo.
func (m *Model) remember(fact string) {
	added, err := memory.Add(m.r.Home, fact)
	switch {
	case err != nil:
		m.notice = sErr.Render("Não consegui guardar na memória: " + err.Error())
	case added:
		m.notice = sOK.Render("● ") + sDim.Render("Guardei na memória (Ctrl+L para ver).")
	default:
		m.notice = sDim.Render("Isso já estava na memória.")
	}
}

func (m *Model) openHistory() {
	m.convs = history.List(m.r.Home)
	m.open(ovHistory)
}

// filteredConvs devolve as conversas que batem com a busca.
func (m *Model) filteredConvs() []history.Conv {
	q := strings.ToLower(strings.TrimSpace(m.q))
	if q == "" {
		return m.convs
	}
	var out []history.Conv
	for _, c := range m.convs {
		if strings.Contains(strings.ToLower(c.Title+" "+modelLabel(c.ModelID)), q) {
			out = append(out, c)
		}
	}
	return out
}

func modelLabel(id string) string {
	if mo, ok := catalog.ByID(id); ok {
		return mo.Label
	}
	return id
}

// openConv reabre uma conversa salva e carrega a IA dela, se precisar.
func (m *Model) openConv(id string) {
	if m.busy() {
		m.notice = sDim.Render("Espere terminar antes de abrir outra conversa.")
		return
	}
	c, err := history.Load(m.r.Home, id)
	if err != nil {
		m.notice = sErr.Render("Não consegui abrir: " + err.Error())
		return
	}
	m.msgs = nil
	for _, h := range c.Msgs {
		mm := message{user: h.User, model: h.Model, text: h.Text, think: h.Think, stats: h.Stats, err: h.Err}
		if !h.User {
			mm.rendered = m.markdown(h.Text)
		}
		m.msgs = append(m.msgs, mm)
	}
	m.conv, m.ctxUsed, m.notice = c, 0, ""
	i := -1
	for k, mo := range catalog.Models {
		if mo.ID == c.ModelID {
			i = k
		}
	}
	switch {
	case i < 0:
		m.notice = sDim.Render("A IA desta conversa não está mais na lista; continue com outra pelo Ctrl+P.")
	case i == m.active && m.be != nil:
		m.be.Reset() // o motor proprio rele a conversa na proxima mensagem
	default:
		m.cur, m.motor, m.keepMsgs = i, false, true
		m.load()
	}
	m.layout()
	m.refresh()
}
