package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/config"
	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/theme"
	"github.com/M-McCallum/microchat/internal/tools"
)

const maxUndo = 50

// slashCmds drives both dispatch help and the predictive completion menu
// shown while typing a command. Aliases (/new, /exit) dispatch but are not
// suggested.
type slashCmd struct{ name, desc string }

var slashCmds = []slashCmd{
	{"/model", "choose model & provider"},
	{"/resume", "resume a saved session"},
	{"/settings", "temperature, max tokens, system prompt"},
	{"/tools", "toggle tools for this session"},
	{"/attach", "attach an image to your next message"},
	{"/clear", "start a new session"},
	{"/copy", "copy last response to clipboard"},
	{"/export", "export conversation to markdown"},
	{"/token", "update Hugging Face token"},
	{"/quit", "exit microchat"},
	{"/help", "show help"},
}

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

	tools         *tools.Registry
	toolsEnabled  bool // config master switch
	maxToolRounds int
	toolRounds    int    // rounds used for the current user message
	runningTool   string // shown in the status bar while tools execute

	// filesystem-permission state: session-scoped grants, plus tool calls
	// parked while the permission overlay asks the user.
	perms        *tools.PermStore
	pendingCalls []api.ToolCall

	// images staged by /attach, sent with the next user message
	attachments []session.Attachment

	// streaming state; gen invalidates events from interrupted requests.
	// pending is []byte, NOT strings.Builder: chatModel is copied by value
	// on every Update, and a copied non-zero Builder panics on write.
	gen         int
	streaming   bool
	streamCh    <-chan api.StreamEvent
	cancel      context.CancelFunc
	pending     []byte
	streamStart time.Time

	undo      []string
	recalling bool
	histIdx   int

	// predictive slash-command menu state
	slashMatches []slashCmd
	slashSel     int

	notice    string
	noticeErr bool

	width, height int
	ready         bool
}

func newChatModel(km config.Keymap, st *theme.Styles, client *api.Client,
	store *session.Store, sess *session.Session,
	reg *tools.Registry, toolsCfg config.Tools) chatModel {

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
		md:    newMDCache(st.Theme.GlamourStyle),
		tools: reg, toolsEnabled: toolsCfg.Enabled, maxToolRounds: toolsCfg.MaxRounds,
		perms: tools.NewPermStore(),
	}
}

// toolsActive reports whether tool specs should be sent with requests.
func (m *chatModel) toolsActive() bool {
	return m.tools != nil && m.toolsEnabled &&
		m.sess.SupportsTools && !m.sess.ToolsDisabled
}

func (m *chatModel) buildRequest() api.ChatRequest {
	req := api.ChatRequest{
		Model:       m.sess.ModelRef(),
		Messages:    m.sess.ChatMessages(),
		Temperature: m.sess.Params.Temperature,
		MaxTokens:   m.sess.Params.MaxTokens,
	}
	if m.toolsActive() {
		req.Tools = m.tools.Specs()
	}
	return req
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
	m.perms = tools.NewPermStore()
	m.attachments = nil
	m.layout()
	m.refreshViewport(true)
}

func (m *chatModel) setSize(w, h int) {
	m.width, m.height = w, h
	m.ready = true
	if m.vp.Width == 0 {
		m.vp = viewport.New(w, 1)
	} else {
		m.vp.Width = w
	}
	m.ta.SetWidth(w - 4)
	m.md.setWidth(w - 2)
	m.layout()
	m.refreshViewport(true)
}

// layout sizes the transcript viewport around the fixed chrome: status bar,
// input box, and (when open) the slash-command menu.
func (m *chatModel) layout() {
	if !m.ready {
		return
	}
	inputH := m.ta.Height() + 2 // rounded border
	extra := len(m.slashMatches)
	if len(m.attachments) > 0 {
		extra++ // staged-attachments line
	}
	vpH := m.height - 1 - inputH - extra
	if vpH < 1 {
		vpH = 1
	}
	m.vp.Height = vpH
}

// updateSlashMenu recomputes command completions from the current input.
// The menu is active while the input is a single "/"-prefixed word.
func (m *chatModel) updateSlashMenu() {
	v := m.ta.Value()
	var matches []slashCmd
	if strings.HasPrefix(v, "/") && !strings.ContainsAny(v, " \n") {
		for _, c := range slashCmds {
			if strings.HasPrefix(c.name, v) {
				matches = append(matches, c)
			}
		}
	}
	changed := len(matches) != len(m.slashMatches)
	m.slashMatches = matches
	if changed {
		m.slashSel = 0
		wasBottom := m.vp.AtBottom()
		m.layout()
		if wasBottom {
			m.vp.GotoBottom()
		}
	}
}

func (m chatModel) Update(msg tea.Msg) (chatModel, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.KeyMsg:
		next, cmd := m.handleKey(msg)
		next.updateSlashMenu()
		return next, cmd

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
		m.pending = append(m.pending, msg.text...)
		m.refreshViewport(false)
		return m, pumpCmd(m.streamCh, m.gen)

	case streamDoneMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m.finishStream(msg)

	case toolResultsMsg:
		if msg.gen != m.gen {
			return m, nil
		}
		return m.continueWithToolResults(msg)

	case permDecidedMsg:
		if msg.gen != m.gen || len(m.pendingCalls) == 0 {
			return m, nil
		}
		calls := m.pendingCalls
		m.pendingCalls = nil
		m.runningTool = describeToolCalls(calls)
		return m, execToolsCmd(m.tools, calls, msg.denied, m.gen)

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

	// Slash-command menu navigation takes precedence while it's open.
	if len(m.slashMatches) > 0 {
		switch msg.String() {
		case "up":
			m.slashSel = (m.slashSel + len(m.slashMatches) - 1) % len(m.slashMatches)
			return m, nil
		case "down":
			m.slashSel = (m.slashSel + 1) % len(m.slashMatches)
			return m, nil
		case "tab":
			m.ta.SetValue(m.slashMatches[m.slashSel].name)
			m.ta.CursorEnd()
			return m, nil
		case "enter":
			m.ta.SetValue(m.slashMatches[m.slashSel].name)
			return m, m.send()
		}
	}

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
		case len(m.attachments) > 0:
			m.attachments = nil
			m.layout()
			m.setNotice("attachments cleared", false)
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
	m.sess.AddUserMessage(v, m.attachments...)
	m.attachments = nil
	m.layout()

	m.gen++
	m.toolRounds = 0
	m.streaming = true
	m.pending = nil
	m.streamStart = time.Now()
	m.refreshViewport(true)

	return tea.Batch(
		m.spin.Tick,
		startStreamCmd(m.client, m.buildRequest(), m.gen),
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
	case "/tools":
		clear()
		switch {
		case !m.toolsEnabled:
			m.setNotice("tools are disabled in config ([tools] enabled = false)", true)
		case !m.sess.SupportsTools:
			m.setNotice("provider "+m.sess.Provider+" does not support tools — pick another with ctrl+p", true)
		default:
			m.sess.ToolsDisabled = !m.sess.ToolsDisabled
			if m.sess.ToolsDisabled {
				m.setNotice("tools off for this session", false)
			} else {
				m.setNotice("tools on for this session", false)
			}
		}
		return nil
	case "/attach":
		arg := strings.TrimSpace(strings.TrimPrefix(v, cmd))
		if arg == "" {
			m.setNotice("usage: /attach <image path>", true)
			return nil
		}
		if !m.sess.AcceptsImages {
			m.setNotice(shortModel(m.sess.Model)+" does not take image input — pick a vision model (ctrl+p)", true)
			return nil
		}
		a, err := loadAttachment(arg)
		if err != nil {
			m.setNotice("attach failed: "+err.Error(), true)
			return nil
		}
		clear()
		m.attachments = append(m.attachments, a)
		m.layout()
		m.setNotice(fmt.Sprintf("attached %s — sends with your next message", a.Name), false)
		return nil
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
	m.runningTool = ""
	m.pendingCalls = nil
	if keepPartial && len(m.pending) > 0 {
		m.sess.AddAssistantMessage(string(m.pending), nil, true)
	}
	m.pending = nil
	m.refreshViewport(false)
}

func (m chatModel) finishStream(msg streamDoneMsg) (chatModel, tea.Cmd) {
	// The model wants tools: record the request, execute locally, continue.
	// Calls that touch the filesystem without an existing grant park here
	// while the permission overlay asks the user.
	if msg.err == nil && len(msg.toolCalls) > 0 && m.toolRounds < m.maxToolRounds {
		m.toolRounds++
		content := string(m.pending)
		m.pending = nil
		m.sess.AddAssistantToolCalls(content, msg.toolCalls, msg.usage)
		m.runningTool = describeToolCalls(msg.toolCalls)
		m.refreshViewport(false)
		if reqs := m.permissionRequests(msg.toolCalls); len(reqs) > 0 {
			m.pendingCalls = msg.toolCalls
			gen := m.gen
			return m, tea.Batch(
				func() tea.Msg { return permPromptMsg{gen: gen, requests: reqs} },
				saveCmd(m.store, m.sess),
			)
		}
		return m, tea.Batch(
			execToolsCmd(m.tools, msg.toolCalls, nil, m.gen),
			saveCmd(m.store, m.sess),
		)
	}

	m.streaming = false
	m.runningTool = ""
	content := string(m.pending)
	m.pending = nil

	if msg.err == nil && len(msg.toolCalls) > 0 {
		// Round cap hit: don't execute, surface what we have.
		m.sess.AddAssistantToolCalls(content, nil, msg.usage)
		m.setNotice(fmt.Sprintf("stopped after %d tool rounds", m.maxToolRounds), true)
		m.refreshViewport(false)
		return m, saveCmd(m.store, m.sess)
	}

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

// continueWithToolResults appends the executed tool outputs to the session
// and starts the next completion round.
func (m chatModel) continueWithToolResults(msg toolResultsMsg) (chatModel, tea.Cmd) {
	for _, r := range msg.results {
		m.sess.AddToolResult(r.callID, r.name, r.content)
	}
	m.runningTool = ""
	m.pending = nil
	m.refreshViewport(false)
	return m, tea.Batch(
		startStreamCmd(m.client, m.buildRequest(), m.gen),
		saveCmd(m.store, m.sess),
	)
}

// permissionRequests collects the filesystem grants the given tool calls
// still need, grouped by (access, path) so each is asked about once.
func (m *chatModel) permissionRequests(calls []api.ToolCall) []permRequest {
	var reqs []permRequest
	for i, c := range calls {
		t, ok := m.tools.Lookup(c.Function.Name)
		if !ok {
			continue
		}
		pt, ok := t.(tools.PermissionedTool)
		if !ok {
			continue
		}
		access, path, err := pt.Permission([]byte(c.Function.Arguments))
		if err != nil {
			continue // Execute will surface the bad arguments to the model
		}
		if m.perms.Allowed(access, path) {
			continue
		}
		merged := false
		for j := range reqs {
			if reqs[j].access == access && reqs[j].path == path {
				reqs[j].calls = append(reqs[j].calls, i)
				merged = true
				break
			}
		}
		if !merged {
			reqs = append(reqs, permRequest{
				access: access, path: path,
				grantDir: tools.GrantDir(path), calls: []int{i},
			})
		}
	}
	return reqs
}

// describeToolCalls renders a short status like `web_search("go 1.25")`.
func describeToolCalls(calls []api.ToolCall) string {
	if len(calls) == 0 {
		return ""
	}
	parts := make([]string, 0, len(calls))
	for _, c := range calls {
		parts = append(parts, c.Function.Name+"("+toolArgSummary(c.Function.Arguments)+")")
	}
	return strings.Join(parts, ", ")
}

func toolArgSummary(args string) string {
	var parsed map[string]any
	if json.Unmarshal([]byte(args), &parsed) == nil {
		for _, key := range []string{"query", "url", "path"} {
			if v, ok := parsed[key].(string); ok {
				return "“" + truncateStr(v, 48) + "”"
			}
		}
	}
	return truncateStr(strings.Join(strings.Fields(args), " "), 48)
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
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
		switch msg.Role {
		case "user":
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(m.st.UserLabel.Render("● You") + "\n")
			b.WriteString(wrap.Inherit(m.st.Text).Render(msg.Content) + "\n")
			for _, a := range msg.Images {
				b.WriteString(m.st.Dim.Render("  📎 "+a.Name) + "\n")
			}

		case "tool":
			// One dim line per result; full content went to the model only.
			b.WriteString(m.st.Dim.Render(fmt.Sprintf("  ↳ %s: %s",
				msg.ToolName, truncateStr(firstLine(msg.Content), 80))) + "\n")

		default: // assistant
			if len(msg.ToolCalls) > 0 {
				if msg.Content != "" {
					b.WriteString("\n" + assistantLabel + "\n")
					b.WriteString(m.md.render(i, msg.Content) + "\n")
				}
				b.WriteString(m.st.Dim.Render("  ⚙ "+describeToolCalls(msg.ToolCalls)) + "\n")
				continue
			}
			b.WriteString("\n" + assistantLabel + "\n")
			b.WriteString(m.md.render(i, msg.Content) + "\n")
			if msg.Interrupted {
				b.WriteString(m.st.Dim.Render("  (interrupted)") + "\n")
			}
		}
	}

	if m.streaming {
		if len(m.pending) > 0 {
			b.WriteString("\n" + assistantLabel + "\n")
			b.WriteString(wrap.Inherit(m.st.Text).Render(string(m.pending)) + "\n")
		} else if m.runningTool == "" && m.toolRounds == 0 {
			b.WriteString("\n" + assistantLabel + "\n")
		}
	}
	return b.String()
}

func (m chatModel) View() string {
	if !m.ready {
		return "loading…"
	}
	status := renderStatusBar(m.st, m.width, m.sess,
		m.streaming, m.spin.View(), m.streamStart, m.runningTool,
		m.toolsActive(), m.notice, m.noticeErr)
	input := m.st.InputBorder.Width(m.width - 2).Render(m.ta.View())
	view := m.vp.View() + "\n" + status + "\n"
	if menu := m.renderSlashMenu(); menu != "" {
		view += menu + "\n"
	}
	if chips := m.renderAttachments(); chips != "" {
		view += chips + "\n"
	}
	return view + input
}

// renderAttachments draws the staged-image line above the input.
func (m chatModel) renderAttachments() string {
	if len(m.attachments) == 0 {
		return ""
	}
	parts := make([]string, 0, len(m.attachments))
	for _, a := range m.attachments {
		parts = append(parts, fmt.Sprintf("📎 %s (%s)", a.Name, formatBytes(attachmentSize(a))))
	}
	return m.st.Accent.Render(" "+strings.Join(parts, "  ")) +
		m.st.Dim.Render("  · sends with next message · esc to remove")
}

// renderSlashMenu draws the predictive command menu above the input:
// ↑/↓ select, tab completes, enter runs.
func (m chatModel) renderSlashMenu() string {
	if len(m.slashMatches) == 0 {
		return ""
	}
	lines := make([]string, 0, len(m.slashMatches))
	for i, c := range m.slashMatches {
		name := fmt.Sprintf("%-10s", c.name)
		if i == m.slashSel {
			lines = append(lines,
				m.st.Accent.Render(" ▸ "+name)+m.st.Text.Render(" "+c.desc))
		} else {
			lines = append(lines,
				m.st.Dim.Render("   "+name)+m.st.Dim.Render(" "+c.desc))
		}
	}
	return strings.Join(lines, "\n")
}
