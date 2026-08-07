package config

import (
	"github.com/charmbracelet/bubbles/key"
)

// Keymap holds every user-facing binding. Defaults mirror Claude Code's
// controls; any binding can be overridden from the [keys] table in the
// config file by action name.
type Keymap struct {
	Send         key.Binding
	Newline      key.Binding
	Interrupt    key.Binding // esc: interrupt stream / clear input / back
	Quit         key.Binding // ctrl+d (input must be empty)
	ForceQuit    key.Binding // ctrl+q: quit immediately from anywhere
	Undo         key.Binding // ctrl+z: undo in input
	Picker       key.Binding
	Resume       key.Binding
	Settings     key.Binding
	CopyResponse key.Binding
	Export       key.Binding
	NewSession   key.Binding
	Help         key.Binding
}

func DefaultKeymap() Keymap {
	return Keymap{
		Send:         key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send")),
		Newline:      key.NewBinding(key.WithKeys("alt+enter", "ctrl+j"), key.WithHelp("alt+enter", "newline")),
		Interrupt:    key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "interrupt / clear / back")),
		Quit:         key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "quit (empty input)")),
		ForceQuit:    key.NewBinding(key.WithKeys("ctrl+q"), key.WithHelp("ctrl+q", "quit now")),
		Undo:         key.NewBinding(key.WithKeys("ctrl+z"), key.WithHelp("ctrl+z", "undo input")),
		Picker:       key.NewBinding(key.WithKeys("ctrl+p"), key.WithHelp("ctrl+p", "models")),
		Resume:       key.NewBinding(key.WithKeys("ctrl+r"), key.WithHelp("ctrl+r", "sessions")),
		Settings:     key.NewBinding(key.WithKeys("ctrl+s"), key.WithHelp("ctrl+s", "settings")),
		CopyResponse: key.NewBinding(key.WithKeys("ctrl+y"), key.WithHelp("ctrl+y", "copy response")),
		Export:       key.NewBinding(key.WithKeys("ctrl+e"), key.WithHelp("ctrl+e", "export md")),
		NewSession:   key.NewBinding(key.WithKeys("ctrl+n"), key.WithHelp("ctrl+n", "new session")),
		Help:         key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
	}
}

// KeymapFromConfig applies [keys] overrides onto the defaults. Unknown action
// names are ignored.
func KeymapFromConfig(overrides map[string]string) Keymap {
	km := DefaultKeymap()
	targets := map[string]*key.Binding{
		"send":          &km.Send,
		"newline":       &km.Newline,
		"interrupt":     &km.Interrupt,
		"quit":          &km.Quit,
		"force_quit":    &km.ForceQuit,
		"undo":          &km.Undo,
		"picker":        &km.Picker,
		"resume":        &km.Resume,
		"settings":      &km.Settings,
		"copy_response": &km.CopyResponse,
		"export":        &km.Export,
		"new_session":   &km.NewSession,
		"help":          &km.Help,
	}
	for action, keys := range overrides {
		if b, ok := targets[action]; ok && keys != "" {
			b.SetKeys(keys)
			b.SetHelp(keys, b.Help().Desc)
		}
	}
	return km
}
