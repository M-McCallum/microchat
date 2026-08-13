package ui

import (
	"context"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/config"
	"github.com/M-McCallum/microchat/internal/theme"
)

// tokenModel is the in-app Hugging Face token setup screen. It validates the
// pasted token against the Hub and saves it to config.TokenFilePath().
type tokenModel struct {
	st            *theme.Styles
	input         textinput.Model
	validating    bool
	err           string
	firstRun      bool // true when the app has no token at all: esc quits
	width, height int
}

func newTokenModel(st *theme.Styles) tokenModel {
	in := textinput.New()
	in.Placeholder = "hf_..."
	in.Prompt = "token: "
	in.PromptStyle = st.Accent
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '•'
	in.CharLimit = 0
	in.Width = 46
	return tokenModel{st: st, input: in}
}

func (m *tokenModel) setSize(w, h int) { m.width, m.height = w, h }

func (m *tokenModel) open(firstRun bool) {
	m.firstRun = firstRun
	m.validating = false
	m.err = ""
	m.input.Reset()
	m.input.Focus()
}

func validateTokenCmd(token string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		user, err := api.ValidateToken(ctx, token)
		return tokenValidatedMsg{token: token, user: user, err: err}
	}
}

func (m tokenModel) Update(msg tea.Msg) (tokenModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tokenValidatedMsg:
		m.validating = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		if err := config.SaveToken(msg.token); err != nil {
			m.err = "validated, but could not save token: " + err.Error()
			return m, nil
		}
		return m, func() tea.Msg { return tokenAcceptedMsg{token: msg.token, user: msg.user} }

	case tea.KeyMsg:
		if m.validating {
			return m, nil
		}
		switch msg.String() {
		case "enter":
			token := strings.TrimSpace(m.input.Value())
			if token == "" {
				m.err = "paste a token first"
				return m, nil
			}
			m.validating = true
			m.err = ""
			return m, validateTokenCmd(token)
		case "esc":
			if m.firstRun {
				return m, tea.Quit // nothing works without a token
			}
			return m, func() tea.Msg { return closeOverlayMsg{} }
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m tokenModel) View() string {
	var b strings.Builder
	b.WriteString(m.st.Title.Render("Connect microchat to Hugging Face") + "\n\n")
	b.WriteString(m.st.Text.Render("Create a fine-grained token with the") + "\n")
	b.WriteString(m.st.Accent.Render(`"Make calls to Inference Providers"`) + m.st.Text.Render(" permission at") + "\n")
	b.WriteString(m.st.Text.Render("https://huggingface.co/settings/tokens") + "\n\n")
	b.WriteString(m.st.Dim.Render("It is validated once, then stored in "+config.TokenFilePath()) + "\n\n")
	b.WriteString(m.input.View() + "\n\n")
	switch {
	case m.validating:
		b.WriteString(m.st.Dim.Render("validating…"))
	case m.err != "":
		b.WriteString(m.st.Error.Render(m.err))
	default:
		esc := "esc: quit"
		if !m.firstRun {
			esc = "esc: back"
		}
		b.WriteString(m.st.Dim.Render("enter: validate & save · " + esc))
	}
	box := m.st.InputBorder.Padding(1, 3).Render(b.String())
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}
