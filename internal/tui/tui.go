// Package tui e a interface do Open-LLMs no terminal: lista de IAs na lateral,
// conversa no meio, caixa de texto embaixo e barra de status.
package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

type phase int

const (
	idle phase = iota
	downloading
	loading
	ready
	generating
)

type message struct {
	user     bool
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
		err error
	}
)

var prog *tea.Program

type Model struct {
	r    runner.Runner
	info sys.Info

	w, h      int
	focusSide bool
	cursor    int
	active    int // modelo carregado, -1 = nenhum
	motor     bool
	be        backend.Backend
	ph        phase
	pLabel    string
	pDone     int64
	pTotal    int64
	loadStart time.Time
	msgs      []message
	cancel    context.CancelFunc
	confirm   string // pergunta pendente na barra de status
	notice    string
	genStart  time.Time
	genChars  int

	vp   viewport.Model
	ta   textarea.Model
	sp   spinner.Model
	bar  progress.Model
	md   *glamour.TermRenderer
	mdW  int
	side int
}

func mkWidgets() (textarea.Model, spinner.Model, viewport.Model, progress.Model) {
	ta := textarea.New()
	ta.Placeholder = "Escolha uma IA na lateral e aperte Enter…"
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.CharLimit = 0
	ta.SetHeight(inputH)
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Placeholder = sDim
	ta.BlurredStyle.Placeholder = sDim
	ta.FocusedStyle.Text = sText
	ta.BlurredStyle.Text = sText2
	ta.KeyMap.InsertNewline.SetKeys("ctrl+j", "alt+enter")
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(sAccent))
	vp := viewport.New(80, 20)
	vp.KeyMap = viewport.KeyMap{} // rolagem so por PgUp/PgDn (tratado em key)
	bar := progress.New(progress.WithGradient("#38c8ff", "#1d4ed8"), progress.WithoutPercentage())
	return ta, sp, vp, bar
}

func Run(r runner.Runner, info sys.Info) error {
	m := &Model{r: r, info: info, focusSide: true, active: -1}
	m.ta, m.sp, m.vp, m.bar = mkWidgets()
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

func (m *Model) Init() tea.Cmd { return tea.Batch(m.sp.Tick, textarea.Blink) }

func (m *Model) sel() catalog.Model { return catalog.Models[m.cursor] }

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
	case progressMsg:
		m.ph, m.pLabel, m.pDone, m.pTotal = downloading, msg.label, msg.done, msg.total
		if msg.label == "" {
			m.ph, m.loadStart = loading, time.Now()
		}
	case loadedMsg:
		if msg.err != nil {
			m.ph, m.active = idle, -1
			m.notice = sErr.Render("Não deu certo: " + msg.err.Error())
			break
		}
		m.be, m.ph = msg.be, ready
		m.msgs = nil
		m.notice = ""
		m.focusSide = false
		m.ta.Placeholder = "Escreva sua mensagem… (Enter envia, Ctrl+J pula linha)"
		cmds = append(cmds, m.ta.Focus())
		m.refresh()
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
		if msg.st.TokS > 0 {
			last.stats = fmt.Sprintf("%s tok/s · %d tokens", strings.Replace(fmt.Sprintf("%.1f", msg.st.TokS), ".", ",", 1), msg.st.Tokens)
		}
		last.rendered = m.markdown(last.text)
		m.ph, m.cancel = ready, nil
		m.refresh()
	case tea.KeyMsg:
		if c, done := m.key(msg); done {
			return m, c
		} else if c != nil {
			cmds = append(cmds, c)
		}
	}
	return m, tea.Batch(cmds...)
}

// key trata o teclado. done=true quando a tecla nao deve ir para a caixa de texto.
func (m *Model) key(k tea.KeyMsg) (tea.Cmd, bool) {
	s := k.String()
	if m.confirm != "" {
		if s == "s" || s == "S" || s == "y" {
			mo := m.sel()
			if err := os.Remove(m.r.ModelPath(mo)); err != nil {
				m.notice = sErr.Render("Não consegui apagar: " + err.Error())
			} else {
				m.notice = sOK.Render(mo.Label + " apagado do disco.")
			}
		} else {
			m.notice = sDim.Render("Nada foi apagado.")
		}
		m.confirm = ""
		return nil, true
	}
	switch s {
	case "ctrl+c":
		return tea.Quit, true
	case "tab", "shift+tab":
		m.setFocus(!m.focusSide)
		return nil, true
	case "esc":
		if m.ph == generating && m.cancel != nil {
			m.cancel()
		} else {
			m.setFocus(!m.focusSide)
		}
		return nil, true
	case "pgup":
		m.vp.HalfViewUp()
		return nil, true
	case "pgdown":
		m.vp.HalfViewDown()
		return nil, true
	case "ctrl+n":
		if m.be != nil && m.ph == ready {
			m.be.Reset()
			m.msgs = nil
			m.notice = sDim.Render("Conversa nova.")
			m.refresh()
		}
		return nil, true
	case "ctrl+o":
		if m.be != nil && m.be.URL() != "" {
			openBrowser(m.be.URL())
			m.notice = sDim.Render("Abri " + m.be.URL() + " no navegador.")
		}
		return nil, true
	case "ctrl+e":
		if m.active >= 0 && catalog.Models[m.active].OwnMotor && !m.busy() {
			m.cursor = m.active
			m.motor = !m.motor
			return m.load(), true
		}
		return nil, true
	}
	if m.focusSide {
		switch s {
		case "up", "k":
			m.cursor = (m.cursor - 1 + len(catalog.Models)) % len(catalog.Models)
		case "down", "j":
			m.cursor = (m.cursor + 1) % len(catalog.Models)
		case "enter", "right", "l":
			if m.cursor == m.active && m.be != nil {
				m.setFocus(false)
			} else if !m.busy() {
				m.motor = false
				return m.load(), true
			}
		case "x", "delete":
			mo := m.sel()
			if m.r.HasModel(mo) && m.cursor != m.active && !m.busy() {
				m.confirm = fmt.Sprintf("Apagar %s (%s) do disco? s = sim, outra tecla = não", mo.Label, gb(mo.SizeGB))
			}
		}
		return nil, true
	}
	if s == "enter" {
		return m.send(), true
	}
	var c tea.Cmd
	m.ta, c = m.ta.Update(k)
	return c, false
}

func (m *Model) setFocus(side bool) {
	m.focusSide = side
	if side {
		m.ta.Blur()
	} else {
		m.ta.Focus()
	}
}

// load baixa (se precisar) e carrega o modelo selecionado.
func (m *Model) load() tea.Cmd {
	if m.be != nil {
		m.be.Close()
		m.be = nil
	}
	mo := m.sel()
	m.active, m.msgs, m.notice = m.cursor, nil, ""
	m.ph, m.pLabel, m.pDone, m.pTotal = loading, "", 0, 0
	m.loadStart = time.Now()
	m.refresh()
	r, ram, motor := m.r, m.info.RAMGB, m.motor
	go func() {
		send := func(label string) func(int64, int64) {
			return func(d, t int64) { prog.Send(progressMsg{label, d, t}) }
		}
		var err error
		if !motor {
			if !r.HasEngine() {
				err = r.InstallEngine(send("Instalando o llama.cpp (só CPU)"))
			}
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
			be, err = backend.OpenMotor(r.ModelPath(mo))
		} else {
			be, err = backend.StartLlama(r, mo, ram)
		}
		prog.Send(loadedMsg{be: be, err: err})
	}()
	return nil
}

func (m *Model) send() tea.Cmd {
	text := strings.TrimSpace(m.ta.Value())
	if text == "" || m.ph != ready || m.be == nil {
		return nil
	}
	m.ta.Reset()
	m.msgs = append(m.msgs, message{user: true, text: text}, message{})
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
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.ph, m.genStart, m.genChars = cancel, generating, time.Now(), 0
	m.notice = ""
	m.refresh()
	be := m.be
	go func() {
		st, err := be.Send(ctx, hist, func(t string, think bool) { prog.Send(deltaMsg{t, think}) })
		prog.Send(doneMsg{st, err})
	}()
	return nil
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		exec.Command("open", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}
