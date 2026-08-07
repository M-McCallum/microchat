package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/mitchcrum/microchat/internal/api"
	"github.com/mitchcrum/microchat/internal/config"
	"github.com/mitchcrum/microchat/internal/session"
	"github.com/mitchcrum/microchat/internal/theme"
)

const maxUndo = 50

type chatModel struct {
	ta   textarea.Model
	vp   viewport.Model
	spin spinner.Model

	km     config.Keymap
	st     *theme.Styles
	client *api.Client
	store  *session.Store
	sess   *session.Session
	md     *mdCache

	// streaming state; gen invalidates events from interrupted requests
	gen         int
	streaming   bool
	streamCh    <-chan api.StreamEvent
	cancel      context.CancelFunc
	pending     strings.Builder
	streamStart time.Time

	undo      []string
	recalling bool
	histIdx   int

	notice    string
	noticeErr bool

	width, height int
	ready         bool
}

func newChatModel(km config.Keymap, st *theme.Styles, client *api.Client,
	store *session.Store, sess *session.Session) chatModel {

	ta := textarea.New()
	ta.Placeholder = "Send a message (enter to send · alt+enter newline · / commands)"
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetHeight(3)
	ta.Prompt = "┃ "
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Prompt = st.Accent
	ta.BlurredStyle.Prompt = st.Dim
	ta.KeyMap.InsertNewline = km.Newline
	ta.Focus()

	sp := spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(st.Spinner))

	return chatModel{
		ta: ta, spin: sp, km: km, st: st,
		client: client, store: store, sess: sess,
		md: newMDCache(st.Theme.GlamourStyle),
	}
}

func (m chatModel) Init() tea.Cmd { return textarea.Blink }

// setSession swaps in a different session (resume, new, /clear).
func (m *chatModel) setSession(s *session.Session) {
	m.interrupt(false)
	m.sess = s
	m.md.invalidateAll()
	m.undo = nil
	m.recalling = false
	m.notice = ""
	m.refreshViewport(true)
}

func (m *chatModel) setSize(w, h int) {
	m.width, m.height = w, h
	m.ready = true
	inputH := m.ta.Height() + 2 // rounded border
	vpH := h - 1 - inputH       // 1 status bar line
	if vpH < 1 {
		vpH = 1
	}
	if m.vp.Width == 0 {
		m.vp = viewport.New(w, vpH)
	} else {
		m.vp.Width, m.vp.Height = w, vpH
	}
	m.ta.SetWidth(w - 4)
	m.md.setWidth(w - 2)
	m.refreshViewport(true)
}

func (m chatModel) Update(msg tea.Msg) (chatModel, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd

	case spinner.TickMsg:
		if !m.streaming {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case streamStartedMsg:
		if msg.gen != m.gen {
			msg.cancel() // stale stream from an interrupted send
			return m, nil
		}
		m.streamCh = msg.ch
		m.cancel = msg.cancel
		return m, pumpCmd(msg.ch, msg.gen)

	case streamDeltaMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		m.pending.WriteString(msg.text)
		m.refreshViewport(false)
		return m, pumpCmd(m.streamCh, m.gen)

	case streamDoneMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m.finishStream(msg)

	case clipboardResultMsg:
		if msg.err != nil {
			m.setNotice("copy failed: "+msg.err.Error(), true)
		} else {
			m.setNotice("copied to clipboard", false)
		}
		return m, nil

	case exportedMsg:
		if msg.err != nil {
			m.setNotice("export failed: "+msg.err.Error(), true)
		} else {
			m.setNotice("exported to "+msg.path, false)
		}
		return m, nil

	case sessionSavedMsg:
		if msg.err != nil {
			m.setNotice("save failed: "+msg.err.Error(), true)
		}
		return m, nil
	}
	return m, nil
}

func (m chatModel) handleKey(msg tea.KeyMsg) (chatModel, tea.Cmd) {
	m.notice = ""

	switch {
	case key.Matches(msg, m.km.Send):
		return m, m.send()

	case key.Matches(msg, m.km.Interrupt):
		switch {
		case m.streaming:
			m.interrupt(true)
			return m, saveCmd(m.store, m.sess)
		case m.ta.Value() != "":
			m.pushUndo()
			m.ta.Reset()
			m.recalling = false
		}
		return m, nil

	case key.Matches(msg, m.km.Undo):
		if n := len(m.undo); n > 0 {
			m.ta.SetValue(m.undo[n-1])
			m.ta.CursorEnd()
			m.undo = m.undo[:n-1]
		}
		return m, nil

	case key.Matches(msg, m.km.CopyResponse):
		if last := m.sess.LastAssistant(); last != "" {
			return m, copyCmd(last)
		}
		m.setNotice("nothing to copy", true)
		return m, nil

	case key.Matches(msg, m.km.Export):
		if len(m.sess.Messages) == 0 {
			m.setNotice("nothing to export", true)
			return m, nil
		}
		return m, exportCmd(m.sess)
	}

	switch msg.String() {
	case "pgup", "pgdown", "home", "end":
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd

	case "up":
		if m.ta.Value() == "" || m.recalling {
			m.recallHistory(-1)
			return m, nil
		}
	case "down":
		if m.recalling {
			m.recallHistory(1)
			return m, nil
		}
	}

	// Everything else goes to the textarea; snapshot for undo on change.
	before := m.ta.Value()
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	if m.ta.Value() != before {
		m.recalling = false
		m.pushUndoValue(before)
	}
	return m, cmd
}

// recallHistory walks prior user messages into the input (up = older).
func (m *chatModel) recallHistory(dir int) {
	var hist []string
	for _, msg := range m.sess.Messages {
		if msg.Role == "user" {
			hist = append(hist, msg.Content)
		}
	}
	if len(hist) == 0 {
		return
	}
	if !m.recalling {
		if dir > 0 {
			return
		}
		m.recalling = true
		m.histIdx = len(hist)
	}
	m.histIdx += dir
	if m.histIdx < 0 {
		m.histIdx = 0
	}
	if m.histIdx >= len(hist) {
		m.recalling = false
		m.ta.Reset()
		return
	}
	m.pushUndo()
	m.ta.SetValue(hist[m.histIdx])
	m.ta.CursorEnd()
}

func (m *chatModel) pushUndo() { m.pushUndoValue(m.ta.Value()) }

func (m *chatModel) pushUndoValue(v string) {
	if n := len(m.undo); n > 0 && m.undo[n-1] == v {
		return
	}
	m.undo = append(m.undo, v)
	if len(m.undo) > maxUndo {
		m.undo = m.undo[1:]
	}
}

func (m *chatModel) send() tea.Cmd {
	v := strings.TrimSpace(m.ta.Value())
	if v == "" {
		return nil
	}
	if strings.HasPrefix(v, "/") {
		return m.slashCommand(v)
	}
	if m.streaming {
		m.setNotice("still streaming — esc to interrupt first", true)
		return nil
	}

	// Trailing backslash = continue on next line (Claude Code behavior).
	if strings.HasSuffix(v, "\\") {
		m.ta.SetValue(strings.TrimSuffix(m.ta.Value(), "\\") + "\n")
		m.ta.CursorEnd()
		return nil
	}

	m.pushUndo()
	m.ta.Reset()
	m.recalling = false
	m.sess.AddUserMessage(v)

	m.gen++
	m.streaming = true
	m.pending.Reset()
	m.streamStart = time.Now()
	m.refreshViewport(true)

	req := api.ChatRequest{
		Model:       m.sess.ModelRef(),
		Messages:    m.sess.ChatMessages(),
		Temperature: m.sess.Params.Temperature,
		MaxTokens:   m.sess.Params.MaxTokens,
	}
	return tea.Batch(
		m.spin.Tick,
		startStreamCmd(m.client, req, m.gen),
		saveCmd(m.store, m.sess),
	)
}

func (m *chatModel) slashCommand(v string) tea.Cmd {
	cmd := strings.Fields(v)[0]
	clear := func() { m.pushUndo(); m.ta.Reset() }
	switch cmd {
	case "/help":
		clear()
		return func() tea.Msg { return toggleHelpMsg{} }
	case "/model":
		clear()
		return func() tea.Msg { return openPickerMsg{} }
	case "/resume":
		clear()
		return func() tea.Msg { return openSessionsMsg{} }
	case "/settings":
		clear()
		return func() tea.Msg { return openSettingsMsg{} }
	case "/clear", "/new":
		clear()
		return func() tea.Msg { return newSessionMsg{} }
	case "/token":
		clear()
		return func() tea.Msg { return openTokenMsg{} }
	case "/quit", "/exit":
		return tea.Quit
	case "/copy":
		clear()
		if last := m.sess.LastAssistant(); last != "" {
			return copyCmd(last)
		}
		m.setNotice("nothing to copy", true)
		return nil
	case "/export":
		clear()
		if len(m.sess.Messages) == 0 {
			m.setNotice("nothing to export", true)
			return nil
		}
		return exportCmd(m.sess)
	default:
		m.setNotice("unknown command "+cmd+" — try /help", true)
		return nil
	}
}

// interrupt cancels an in-flight stream. Partial output is kept in the
// transcript marked interrupted (when keepPartial and there is any).
func (m *chatModel) interrupt(keepPartial bool) {
	if !m.streaming {
		return
	}
	if m.cancel != nil {
		m.cancel()
	}
	m.gen++
	m.streaming = false
	if keepPartial && m.pending.Len() > 0 {
		m.sess.AddAssistantMessage(m.pending.String(), nil, true)
	}
	m.pending.Reset()
	m.refreshViewport(false)
}

func (m chatModel) finishStream(msg streamDoneMsg) (chatModel, tea.Cmd) {
	m.streaming = false
	content := m.pending.String()
	m.pending.Reset()

	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		if content != "" {
			m.sess.AddAssistantMessage(content, msg.usage, true)
		}
		m.setNotice("error: "+msg.err.Error(), true)
		m.refreshViewport(false)
		if content != "" {
			return m, saveCmd(m.store, m.sess)
		}
		return m, nil
	}

	if content != "" {
		m.sess.AddAssistantMessage(content, msg.usage, false)
	}
	m.refreshViewport(false)
	return m, saveCmd(m.store, m.sess)
}

func (m *chatModel) setNotice(s string, isErr bool) {
	m.notice = s
	m.noticeErr = isErr
}

func (m *chatModel) refreshViewport(force bool) {
	if !m.ready {
		return
	}
	atBottom := m.vp.AtBottom()
	m.vp.SetContent(m.renderTranscript())
	if atBottom || force {
		m.vp.GotoBottom()
	}
}

func (m *chatModel) renderTranscript() string {
	w := m.width - 2
	if w < 10 {
		w = 10
	}
	wrap := lipgloss.NewStyle().Width(w)
	var b strings.Builder

	if len(m.sess.Messages) == 0 && !m.streaming {
		b.WriteString("\n" + m.st.Title.Render("  microchat") + "\n\n")
		b.WriteString(m.st.Dim.Render("  chat with open models via Hugging Face Inference Providers\n"))
		b.WriteString(m.st.Dim.Render("  ctrl+p models · ctrl+r sessions · ? help") + "\n")
		return b.String()
	}

	assistantLabel := m.st.AssistantLabel.Render("● " + shortModel(m.sess.Model))
	for i, msg := range m.sess.Messages {
		if i > 0 {
			b.WriteString("\n")
		}
		if msg.Role == "user" {
			b.WriteString(m.st.UserLabel.Render("● You") + "\n")
			b.WriteString(wrap.Inherit(m.st.Text).Render(msg.Content) + "\n")
			continue
		}
		b.WriteString(assistantLabel + "\n")
		b.WriteString(m.md.render(i, msg.Content) + "\n")
		if msg.Interrupted {
			b.WriteString(m.st.Dim.Render("  (interrupted)") + "\n")
		}
	}

	if m.streaming {
		b.WriteString("\n" + assistantLabel + "\n")
		if m.pending.Len() > 0 {
			b.WriteString(wrap.Inherit(m.st.Text).Render(m.pending.String()) + "\n")
		}
	}
	return b.String()
}

func (m chatModel) View() string {
	if !m.ready {
		return "loading…"
	}
	status := renderStatusBar(m.st, m.width, m.sess,
		m.streaming, m.spin.View(), m.streamStart, m.notice, m.noticeErr)
	input := m.st.InputBorder.Width(m.width - 2).Render(m.ta.View())
	return m.vp.View() + "\n" + status + "\n" + input
}
