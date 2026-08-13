package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/M-McCallum/microchat/internal/theme"
	"github.com/M-McCallum/microchat/internal/tools"
)

// permRequest is one filesystem grant the model's tool calls need: an access
// kind and path, plus the indexes of the tool calls waiting on it.
type permRequest struct {
	access   tools.Access
	path     string
	grantDir string
	calls    []int
}

const (
	permAllowOnce = iota
	permAllowDir
	permDeny
)

// permModel is the full-screen prompt asking the user to approve filesystem
// access, one request at a time (Claude-Code-style).
type permModel struct {
	st    *theme.Styles
	gen   int
	queue []permRequest
	idx   int
	sel   int
	perms *tools.PermStore

	denied        map[int]bool // call index → denied
	width, height int
}

func newPermModel(st *theme.Styles) permModel {
	return permModel{st: st}
}

func (m *permModel) setSize(w, h int) { m.width, m.height = w, h }

func (m *permModel) open(gen int, reqs []permRequest, perms *tools.PermStore) {
	m.gen = gen
	m.queue = reqs
	m.idx = 0
	m.sel = permAllowOnce
	m.perms = perms
	m.denied = make(map[int]bool)
}

func (m permModel) Update(msg tea.Msg) (permModel, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok || m.idx >= len(m.queue) {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		m.sel = (m.sel + 2) % 3
	case "down", "j", "tab":
		m.sel = (m.sel + 1) % 3
	case "y":
		return m.decide(permAllowOnce)
	case "a":
		return m.decide(permAllowDir)
	case "n", "esc":
		return m.decide(permDeny)
	case "enter":
		return m.decide(m.sel)
	}
	return m, nil
}

func (m permModel) decide(choice int) (permModel, tea.Cmd) {
	req := m.queue[m.idx]
	switch choice {
	case permAllowOnce:
		// Nothing recorded; this batch executes, the next request re-asks.
	case permAllowDir:
		m.perms.GrantDirTree(req.access, req.grantDir)
	case permDeny:
		for _, i := range req.calls {
			m.denied[i] = true
		}
	}
	m.idx++
	m.sel = permAllowOnce
	if m.idx < len(m.queue) {
		return m, nil
	}
	gen, denied := m.gen, m.denied
	return m, func() tea.Msg { return permDecidedMsg{gen: gen, denied: denied} }
}

func (m permModel) View() string {
	if m.idx >= len(m.queue) {
		return ""
	}
	req := m.queue[m.idx]

	verb := "read"
	if req.access == tools.AccessWrite {
		verb = "write to"
	}
	var b strings.Builder
	title := "permission request"
	if len(m.queue) > 1 {
		title += fmt.Sprintf(" (%d of %d)", m.idx+1, len(m.queue))
	}
	b.WriteString(m.st.Title.Render("⚠ "+title) + "\n\n")
	b.WriteString(m.st.Text.Render(fmt.Sprintf("The model wants to %s:", verb)) + "\n")
	b.WriteString(m.st.Accent.Render("  "+req.path) + "\n\n")

	opts := []string{
		"allow once",
		fmt.Sprintf("allow %q for this session", req.grantDir),
		"deny",
	}
	for i, o := range opts {
		if i == m.sel {
			b.WriteString(m.st.Accent.Render("▸ "+o) + "\n")
		} else {
			b.WriteString(m.st.Text.Render("  "+o) + "\n")
		}
	}
	b.WriteString("\n" + m.st.Dim.Render("↑/↓ select · enter confirm · y once · a directory · n/esc deny"))

	box := m.st.InputBorder.Padding(1, 3).Render(b.String())
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}
