package ui

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/theme"
)

const (
	fieldTemperature = iota
	fieldMaxTokens
	fieldSystemPrompt
	fieldCount
)

var fieldLabels = [fieldCount]string{"Temperature (0–2)", "Max tokens", "System prompt"}

type settingsModel struct {
	st            *theme.Styles
	inputs        [fieldCount]textinput.Model
	focus         int
	err           string
	width, height int
}

func newSettingsModel(st *theme.Styles) settingsModel {
	m := settingsModel{st: st}
	for i := range m.inputs {
		in := textinput.New()
		in.Prompt = ""
		in.CharLimit = 0
		m.inputs[i] = in
	}
	m.inputs[fieldSystemPrompt].Placeholder = "(none)"
	return m
}

func (m *settingsModel) setSize(w, h int) {
	m.width, m.height = w, h
	for i := range m.inputs {
		m.inputs[i].Width = min(60, w-10)
	}
}

func (m *settingsModel) open(p session.GenParams) {
	m.inputs[fieldTemperature].SetValue(strconv.FormatFloat(p.Temperature, 'f', -1, 64))
	m.inputs[fieldMaxTokens].SetValue(strconv.Itoa(p.MaxTokens))
	m.inputs[fieldSystemPrompt].SetValue(p.SystemPrompt)
	m.err = ""
	m.setFocus(0)
}

func (m *settingsModel) setFocus(i int) {
	m.focus = i
	for j := range m.inputs {
		if j == i {
			m.inputs[j].Focus()
		} else {
			m.inputs[j].Blur()
		}
	}
}

func (m *settingsModel) apply() tea.Cmd {
	temp, err := strconv.ParseFloat(strings.TrimSpace(m.inputs[fieldTemperature].Value()), 64)
	if err != nil || temp < 0 || temp > 2 {
		m.err = "temperature must be a number between 0 and 2"
		return nil
	}
	maxTok, err := strconv.Atoi(strings.TrimSpace(m.inputs[fieldMaxTokens].Value()))
	if err != nil || maxTok < 1 {
		m.err = "max tokens must be a positive integer"
		return nil
	}
	params := session.GenParams{
		Temperature:  temp,
		MaxTokens:    maxTok,
		SystemPrompt: strings.TrimSpace(m.inputs[fieldSystemPrompt].Value()),
	}
	return func() tea.Msg { return settingsAppliedMsg{params: params} }
}

func (m settingsModel) Update(msg tea.Msg) (settingsModel, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "esc":
			return m, func() tea.Msg { return closeOverlayMsg{} }
		case "enter":
			return m, m.apply()
		case "tab", "down":
			m.setFocus((m.focus + 1) % fieldCount)
			return m, nil
		case "shift+tab", "up":
			m.setFocus((m.focus + fieldCount - 1) % fieldCount)
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
	return m, cmd
}

func (m settingsModel) View() string {
	var b strings.Builder
	b.WriteString(m.st.Title.Render("Session settings") + "\n\n")
	for i := range m.inputs {
		label := fieldLabels[i]
		if i == m.focus {
			b.WriteString(m.st.Accent.Render("▸ "+label) + "\n")
		} else {
			b.WriteString(m.st.Dim.Render("  "+label) + "\n")
		}
		b.WriteString("  " + m.inputs[i].View() + "\n\n")
	}
	if m.err != "" {
		b.WriteString(m.st.Error.Render(m.err) + "\n\n")
	}
	b.WriteString(m.st.Dim.Render("enter: apply · tab/↑↓: field · esc: cancel"))

	box := m.st.InputBorder.Padding(1, 2).Render(b.String())
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
