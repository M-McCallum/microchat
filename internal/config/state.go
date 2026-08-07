package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// State is small mutable app state that isn't user configuration: currently
// the last model/provider the user picked, restored as the default on the
// next launch.
type State struct {
	LastModel    string `json:"last_model,omitempty"`
	LastProvider string `json:"last_provider,omitempty"`
}

func StatePath() string { return filepath.Join(DataDir(), "state.json") }

// LoadState reads the saved state; a missing or unreadable file is an empty
// state, never an error.
func LoadState() State {
	var st State
	raw, err := os.ReadFile(StatePath())
	if err != nil {
		return st
	}
	_ = json.Unmarshal(raw, &st)
	return st
}

func SaveState(st State) error {
	if err := os.MkdirAll(DataDir(), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(StatePath(), raw, 0o644)
}
