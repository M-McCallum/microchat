// Package theme defines microchat's color themes and derived lipgloss styles.
package theme

import (
	"github.com/charmbracelet/lipgloss"
)

// Theme is a set of named color roles (hex or ANSI-256 strings) plus the
// glamour stylesheet to pair with it.
type Theme struct {
	Name           string
	Accent         string
	UserLabel      string
	AssistantLabel string
	Text           string
	Dim            string
	Border         string
	StatusBG       string
	StatusFG       string
	Error          string
	Spinner        string
	GlamourStyle   string // "dark" or "light"
}

var dark = Theme{
	Name:           "dark",
	Accent:         "#7aa2f7",
	UserLabel:      "#7aa2f7",
	AssistantLabel: "#9ece6a",
	Text:           "#c0caf5",
	Dim:            "#565f89",
	Border:         "#3b4261",
	StatusBG:       "#24283b",
	StatusFG:       "#a9b1d6",
	Error:          "#f7768e",
	Spinner:        "#bb9af7",
	GlamourStyle:   "dark",
}

var light = Theme{
	Name:           "light",
	Accent:         "#2e5aac",
	UserLabel:      "#2e5aac",
	AssistantLabel: "#33652a",
	Text:           "#343b58",
	Dim:            "#8990b3",
	Border:         "#c8ccd8",
	StatusBG:       "#e1e2e7",
	StatusFG:       "#4c505e",
	Error:          "#8c4351",
	Spinner:        "#5a4a78",
	GlamourStyle:   "light",
}

var hf = Theme{
	Name:           "hf",
	Accent:         "#FFD21E",
	UserLabel:      "#FFD21E",
	AssistantLabel: "#FF9D00",
	Text:           "#e6e6e6",
	Dim:            "#6b7280",
	Border:         "#4b5563",
	StatusBG:       "#1f2937",
	StatusFG:       "#d1d5db",
	Error:          "#f87171",
	Spinner:        "#FFD21E",
	GlamourStyle:   "dark",
}

var builtins = map[string]Theme{"dark": dark, "light": light, "hf": hf}

// Resolve returns the theme by name: a built-in, or a user theme from config
// overlaid on the dark base. Unknown names fall back to dark.
func Resolve(name string, userThemes map[string]map[string]string) Theme {
	if t, ok := builtins[name]; ok {
		return t
	}
	if roles, ok := userThemes[name]; ok {
		t := dark
		t.Name = name
		set := func(dst *string, key string) {
			if v, ok := roles[key]; ok && v != "" {
				*dst = v
			}
		}
		set(&t.Accent, "accent")
		set(&t.UserLabel, "user")
		set(&t.AssistantLabel, "assistant")
		set(&t.Text, "text")
		set(&t.Dim, "dim")
		set(&t.Border, "border")
		set(&t.StatusBG, "status_bg")
		set(&t.StatusFG, "status_fg")
		set(&t.Error, "error")
		set(&t.Spinner, "spinner")
		set(&t.GlamourStyle, "glamour")
		return t
	}
	return dark
}

// Styles is the pre-built lipgloss style set derived from a Theme.
type Styles struct {
	Theme Theme

	UserLabel      lipgloss.Style
	AssistantLabel lipgloss.Style
	Text           lipgloss.Style
	Dim            lipgloss.Style
	Accent         lipgloss.Style
	Error          lipgloss.Style
	Spinner        lipgloss.Style
	InputBorder    lipgloss.Style
	StatusBar      lipgloss.Style
	StatusAccent   lipgloss.Style
	Title          lipgloss.Style
}

func (t Theme) Styles() *Styles {
	return &Styles{
		Theme:          t,
		UserLabel:      lipgloss.NewStyle().Foreground(lipgloss.Color(t.UserLabel)).Bold(true),
		AssistantLabel: lipgloss.NewStyle().Foreground(lipgloss.Color(t.AssistantLabel)).Bold(true),
		Text:           lipgloss.NewStyle().Foreground(lipgloss.Color(t.Text)),
		Dim:            lipgloss.NewStyle().Foreground(lipgloss.Color(t.Dim)),
		Accent:         lipgloss.NewStyle().Foreground(lipgloss.Color(t.Accent)),
		Error:          lipgloss.NewStyle().Foreground(lipgloss.Color(t.Error)),
		Spinner:        lipgloss.NewStyle().Foreground(lipgloss.Color(t.Spinner)),
		InputBorder: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(t.Border)),
		StatusBar: lipgloss.NewStyle().
			Background(lipgloss.Color(t.StatusBG)).
			Foreground(lipgloss.Color(t.StatusFG)),
		StatusAccent: lipgloss.NewStyle().
			Background(lipgloss.Color(t.StatusBG)).
			Foreground(lipgloss.Color(t.Accent)).Bold(true),
		Title: lipgloss.NewStyle().Foreground(lipgloss.Color(t.Accent)).Bold(true),
	}
}
