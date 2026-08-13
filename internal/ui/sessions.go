package ui

import (
	"fmt"
	"io"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/theme"
)

type sessionItem struct{ s *session.Session }

func (i sessionItem) FilterValue() string { return i.s.Title }

type sessionDelegate struct{ st *theme.Styles }

func (d sessionDelegate) Height() int                         { return 2 }
func (d sessionDelegate) Spacing() int                        { return 1 }
func (d sessionDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d sessionDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(sessionItem)
	if !ok {
		return
	}
	s := it.s
	title := s.Title
	if title == "" {
		title = "(empty session)"
	}
	info := fmt.Sprintf("%s · %s · %s",
		shortModel(s.Model),
		session.FormatCost(s.Totals.CostUSD, s.Totals.Estimated, s.IsFree),
		relTime(s.UpdatedAt))

	if index == m.Index() {
		fmt.Fprintf(w, "%s\n%s",
			d.st.Accent.Render("▸ ")+d.st.Accent.Bold(true).Render(title),
			"    "+d.st.Text.Render(info))
	} else {
		fmt.Fprintf(w, "%s\n%s",
			"  "+d.st.Text.Render(title),
			"    "+d.st.Dim.Render(info))
	}
}

type sessionsModel struct {
	st   *theme.Styles
	list list.Model
}

func newSessionsModel(st *theme.Styles) sessionsModel {
	l := list.New(nil, sessionDelegate{st}, 0, 0)
	l.Title = "Resume a session"
	l.SetShowStatusBar(false)
	l.SetShowHelp(true)
	l.SetFilteringEnabled(true)
	l.Styles.Title = st.Title
	return sessionsModel{st: st, list: l}
}

func (m *sessionsModel) setSize(w, h int) { m.list.SetSize(w, h) }

func (m *sessionsModel) setSessions(sessions []*session.Session) {
	items := make([]list.Item, 0, len(sessions))
	for _, s := range sessions {
		items = append(items, sessionItem{s})
	}
	m.list.ResetFilter()
	m.list.SetItems(items)
	m.list.Select(0)
}

func (m sessionsModel) Update(msg tea.Msg) (sessionsModel, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && m.list.FilterState() != list.Filtering {
		switch key.String() {
		case "enter":
			if it, ok := m.list.SelectedItem().(sessionItem); ok {
				return m, func() tea.Msg { return sessionPickedMsg{sess: it.s} }
			}
			return m, nil
		case "esc":
			if m.list.FilterState() == list.Unfiltered {
				return m, func() tea.Msg { return closeOverlayMsg{} }
			}
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m sessionsModel) View() string {
	if len(m.list.Items()) == 0 {
		return "\n  " + m.st.Dim.Render("no saved sessions yet — esc to go back")
	}
	return m.list.View() + "\n  " +
		m.st.Dim.Render("enter: resume · /: filter · esc: back")
}

func relTime(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}
