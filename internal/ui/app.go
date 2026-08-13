// Package ui implements microchat's Bubble Tea interface.
package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/config"
	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/theme"
	"github.com/M-McCallum/microchat/internal/tools"
)

type mode int

const (
	modeChat mode = iota
	modePicker
	modeSessions
	modeSettings
	modeToken
	modePerm
)

type App struct {
	mode     mode
	chat     chatModel
	picker   pickerModel
	sessions sessionsModel
	settings settingsModel
	token    tokenModel
	perm     permModel
	showHelp bool

	cfg      *config.Config
	km       config.Keymap
	st       *theme.Styles
	client   *api.Client
	store    *session.Store
	cacheDir string

	width, height int
	ctrlCArmed    bool
}

// NewApp wires the whole UI. openSessions starts on the resume picker (-r);
// needsToken starts on the token setup screen instead of chat.
func NewApp(cfg *config.Config, client *api.Client, store *session.Store,
	cacheDir string, sess *session.Session, openSessions, needsToken bool) *App {

	st := theme.Resolve(cfg.Theme, cfg.Themes).Styles()
	km := config.KeymapFromConfig(cfg.Keys)

	reg := tools.Default(tools.Options{
		TavilyKey:  cfg.Tools.TavilyKey,
		Filesystem: cfg.Tools.Filesystem,
	})
	a := &App{
		cfg: cfg, km: km, st: st,
		client: client, store: store, cacheDir: cacheDir,
		chat:     newChatModel(km, st, client, store, sess, reg, cfg.Tools),
		picker:   newPickerModel(st),
		sessions: newSessionsModel(st),
		settings: newSettingsModel(st),
		token:    newTokenModel(st),
		perm:     newPermModel(st),
	}
	switch {
	case needsToken:
		a.mode = modeToken
		a.token.open(true)
	case openSessions:
		a.mode = modeSessions
		if all, err := store.List(); err == nil {
			a.sessions.setSessions(all)
		}
	}
	return a
}

func (a *App) Init() tea.Cmd {
	return tea.Batch(
		a.chat.Init(),
		loadModelsCmd(a.client),
		loadTrendingCmd(a.cacheDir),
	)
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		a.chat.setSize(msg.Width, msg.Height)
		a.picker.setSize(msg.Width, msg.Height-1)
		a.sessions.setSize(msg.Width, msg.Height-1)
		a.settings.setSize(msg.Width, msg.Height)
		a.token.setSize(msg.Width, msg.Height)
		a.perm.setSize(msg.Width, msg.Height)
		return a, nil

	case tea.KeyMsg:
		if handled, model, cmd := a.handleGlobalKey(msg); handled {
			return model, cmd
		}

	case ctrlCTimeoutMsg:
		a.ctrlCArmed = false
		return a, nil

	// Model list results feed the picker; also resolve the default session's
	// concrete cheapest provider once real pricing data is available.
	case modelsLoadedMsg:
		var cmd tea.Cmd
		a.picker, cmd = a.picker.Update(msg)
		if extra := a.resolveSessionProvider(msg.models); extra != nil {
			cmd = tea.Batch(cmd, extra)
		}
		return a, cmd
	case trendingLoadedMsg, modelsErrMsg:
		var cmd tea.Cmd
		a.picker, cmd = a.picker.Update(msg)
		return a, cmd

	// Streaming and other chat-owned async messages always go to chat, even
	// when an overlay is open.
	case streamStartedMsg, streamDeltaMsg, streamDoneMsg, toolResultsMsg,
		clipboardResultMsg, exportedMsg, sessionSavedMsg:
		var cmd tea.Cmd
		a.chat, cmd = a.chat.Update(msg)
		return a, cmd

	// Filesystem permission flow: chat parks the tool calls and asks; the
	// overlay's decision goes back to chat, which resumes the tool loop.
	case permPromptMsg:
		a.perm.open(msg.gen, msg.requests, a.chat.perms)
		a.mode = modePerm
		return a, nil
	case permDecidedMsg:
		a.mode = modeChat
		var cmd tea.Cmd
		a.chat, cmd = a.chat.Update(msg)
		return a, cmd

	case tokenValidatedMsg:
		var cmd tea.Cmd
		a.token, cmd = a.token.Update(msg)
		return a, cmd
	case tokenAcceptedMsg:
		a.client.SetToken(msg.token)
		a.mode = modeChat
		a.chat.setNotice("connected as "+msg.user, false)
		return a, nil

	// Overlay control emitted by submodels or slash commands.
	case openPickerMsg:
		a.mode = modePicker
		return a, nil
	case openTokenMsg:
		a.mode = modeToken
		a.token.open(false)
		return a, nil
	case openSessionsMsg:
		return a, a.openSessions()
	case openSettingsMsg:
		a.mode = modeSettings
		a.settings.open(a.chat.sess.Params)
		return a, nil
	case toggleHelpMsg:
		a.showHelp = !a.showHelp
		return a, nil
	case closeOverlayMsg:
		a.mode = modeChat
		return a, nil
	case newSessionMsg:
		return a, a.newSession()

	case modelPickedMsg:
		s := a.chat.sess
		s.Model, s.Provider = msg.model, msg.provider
		s.Pricing, s.CtxLen, s.IsFree = msg.pricing, msg.ctxLen, msg.isFree
		s.SupportsTools = msg.supportsTools
		s.AcceptsImages = msg.acceptsImages
		a.chat.setNotice(fmt.Sprintf("using %s via %s", shortModel(msg.model), msg.provider), false)
		a.chat.refreshViewport(false)
		a.mode = modeChat
		cmds := []tea.Cmd{saveStateCmd(msg.model, msg.provider)}
		if len(s.Messages) > 0 {
			cmds = append(cmds, saveCmd(a.store, s))
		}
		return a, tea.Batch(cmds...)

	case sessionPickedMsg:
		a.chat.setSession(msg.sess)
		a.mode = modeChat
		return a, nil

	case settingsAppliedMsg:
		a.chat.sess.Params = msg.params
		a.mode = modeChat
		a.chat.setNotice("settings applied", false)
		if len(a.chat.sess.Messages) > 0 {
			return a, saveCmd(a.store, a.chat.sess)
		}
		return a, nil
	}

	return a.routeToActive(msg)
}

// handleGlobalKey deals with keys that work in (almost) any mode. Returns
// handled=false to let the active submodel process the key.
func (a *App) handleGlobalKey(msg tea.KeyMsg) (bool, tea.Model, tea.Cmd) {
	// Any key dismisses help.
	if a.showHelp {
		a.showHelp = false
		return true, a, nil
	}

	if key.Matches(msg, a.km.ForceQuit) {
		return true, a, tea.Quit
	}

	if msg.String() == "ctrl+c" {
		if a.ctrlCArmed {
			return true, a, tea.Quit
		}
		if a.mode == modeChat {
			if a.chat.streaming {
				a.chat.interrupt(true)
			} else if a.chat.ta.Value() != "" {
				a.chat.pushUndo()
				a.chat.ta.Reset()
			}
		}
		a.ctrlCArmed = true
		a.chat.setNotice("press ctrl+c again to quit", false)
		return true, a, tea.Tick(1500*time.Millisecond, func(time.Time) tea.Msg { return ctrlCTimeoutMsg{} })
	}

	// On the token screen, only quit keys are global — everything else
	// (incl. "?" and ctrl+p, which could be part of a pasted token) goes to
	// the token input. The permission prompt likewise must not be escapable
	// into another overlay mid-decision.
	if a.mode == modeToken || a.mode == modePerm {
		return false, a, nil
	}

	inChatTyping := a.mode == modeChat && a.chat.ta.Value() != ""

	switch {
	case key.Matches(msg, a.km.Quit):
		if a.mode == modeChat && a.chat.ta.Value() == "" && !a.chat.streaming {
			return true, a, tea.Quit
		}
	case key.Matches(msg, a.km.Picker):
		a.mode = modePicker
		return true, a, nil
	case key.Matches(msg, a.km.Resume):
		return true, a, a.openSessions()
	case key.Matches(msg, a.km.Settings):
		a.mode = modeSettings
		a.settings.open(a.chat.sess.Params)
		return true, a, nil
	case key.Matches(msg, a.km.NewSession):
		return true, a, a.newSession()
	case key.Matches(msg, a.km.Help):
		// "?" must still be typeable in the input and in filter fields.
		if a.mode == modeChat && !inChatTyping {
			a.showHelp = true
			return true, a, nil
		}
	}
	return false, a, nil
}

func (a *App) routeToActive(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch a.mode {
	case modeChat:
		a.chat, cmd = a.chat.Update(msg)
	case modePicker:
		a.picker, cmd = a.picker.Update(msg)
	case modeSessions:
		a.sessions, cmd = a.sessions.Update(msg)
	case modeSettings:
		a.settings, cmd = a.settings.Update(msg)
	case modeToken:
		a.token, cmd = a.token.Update(msg)
	case modePerm:
		a.perm, cmd = a.perm.Update(msg)
	}
	return a, cmd
}

func (a *App) openSessions() tea.Cmd {
	all, err := a.store.List()
	if err != nil {
		a.chat.setNotice("cannot list sessions: "+err.Error(), true)
		return nil
	}
	a.sessions.setSessions(all)
	a.mode = modeSessions
	return nil
}

func (a *App) newSession() tea.Cmd {
	old := a.chat.sess
	s := session.New(old.Model, old.Provider, old.Pricing, old.CtxLen, old.IsFree, old.Params)
	s.SupportsTools = old.SupportsTools
	s.AcceptsImages = old.AcceptsImages
	a.chat.setSession(s)
	a.mode = modeChat
	return nil
}

// resolveSessionProvider pins a concrete cheapest provider (and its pricing)
// on a fresh session that still says "cheapest" with no pricing data.
func (a *App) resolveSessionProvider(models []api.Model) tea.Cmd {
	s := a.chat.sess
	if s.Pricing != nil || s.IsFree {
		return nil
	}
	for _, m := range models {
		if m.ID != s.Model {
			continue
		}
		var pick *api.Provider
		if s.Provider == "" || s.Provider == "cheapest" || s.Provider == "fastest" {
			pick = m.CheapestProvider()
		} else {
			for _, p := range m.LiveProviders() {
				if p.Name == s.Provider {
					pick = &p
					break
				}
			}
			// The remembered provider may have dropped off since last run.
			if pick == nil {
				pick = m.CheapestProvider()
			}
		}
		if pick != nil {
			s.Provider = pick.Name
			s.Pricing, s.CtxLen, s.IsFree = pick.Pricing, pick.ContextLength, pick.IsFree
			s.SupportsTools = pick.SupportsTools
			s.AcceptsImages = m.AcceptsImages()
			a.chat.refreshViewport(false)
		}
		return nil
	}
	return nil
}

func (a *App) View() string {
	if a.showHelp {
		return a.helpView()
	}
	switch a.mode {
	case modePicker:
		return a.picker.View()
	case modeSessions:
		return a.sessions.View()
	case modeSettings:
		return a.settings.View()
	case modeToken:
		return a.token.View()
	case modePerm:
		return a.perm.View()
	default:
		return a.chat.View()
	}
}

func (a *App) helpView() string {
	rows := []key.Binding{
		a.km.Send, a.km.Newline, a.km.Interrupt, a.km.Undo,
		a.km.Picker, a.km.Resume, a.km.Settings, a.km.NewSession,
		a.km.CopyResponse, a.km.Export, a.km.ForceQuit, a.km.Quit, a.km.Help,
	}
	var b strings.Builder
	b.WriteString(a.st.Title.Render("microchat — keys") + "\n\n")
	for _, r := range rows {
		h := r.Help()
		b.WriteString(fmt.Sprintf("%s  %s\n",
			a.st.Accent.Render(fmt.Sprintf("%12s", h.Key)),
			a.st.Text.Render(h.Desc)))
	}
	b.WriteString(fmt.Sprintf("%s  %s\n", a.st.Accent.Render(fmt.Sprintf("%12s", "ctrl+c ×2")), a.st.Text.Render("quit")))
	b.WriteString(fmt.Sprintf("%s  %s\n", a.st.Accent.Render(fmt.Sprintf("%12s", "↑ (empty)")), a.st.Text.Render("recall previous messages")))
	b.WriteString("\n" + a.st.Title.Render("slash commands") + "\n\n")
	b.WriteString(a.st.Text.Render("/model  /resume  /settings  /tools  /attach  /clear  /copy  /export  /token  /quit  /help") + "\n\n")
	b.WriteString(a.st.Dim.Render("any key to close"))

	box := a.st.InputBorder.Padding(1, 3).Render(b.String())
	return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, box)
}
