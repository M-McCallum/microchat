// Package config loads microchat's TOML config and resolves paths and the
// Hugging Face API token.
package config

import (
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type Params struct {
	Temperature  float64 `toml:"temperature"`
	MaxTokens    int     `toml:"max_tokens"`
	SystemPrompt string  `toml:"system_prompt"`
}

type Tools struct {
	Enabled    bool   `toml:"enabled"`
	TavilyKey  string `toml:"tavily_key"` // switches web_search from DuckDuckGo to Tavily
	MaxRounds  int    `toml:"max_rounds"` // tool-call rounds per user message
	Filesystem bool   `toml:"filesystem"` // expose read_file/list_dir/write_file (permission-prompted)
}

type Config struct {
	Theme           string `toml:"theme"`
	DefaultModel    string `toml:"default_model"`
	DefaultProvider string `toml:"default_provider"`
	Token           string `toml:"token"`

	Params Params `toml:"params"`
	Tools  Tools  `toml:"tools"`

	// Keys maps action names to key strings, overriding the default keymap.
	Keys map[string]string `toml:"keys"`

	// Themes holds user-defined themes: name → role → color. Unspecified
	// roles inherit from the built-in dark theme.
	Themes map[string]map[string]string `toml:"themes"`
}

func Default() *Config {
	return &Config{
		Theme:           "dark",
		DefaultModel:    "openai/gpt-oss-120b",
		DefaultProvider: "cheapest",
		Params: Params{
			Temperature: 0.7,
			MaxTokens:   4096,
		},
		Tools: Tools{
			Enabled:    true,
			MaxRounds:  5,
			Filesystem: true,
		},
	}
}

// Dir returns the config directory: $XDG_CONFIG_HOME/microchat, defaulting to
// ~/.config/microchat on both macOS and Linux.
func Dir() string {
	return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "microchat")
}

// DataDir is where sessions live: ~/.local/share/microchat (or XDG override).
func DataDir() string {
	return filepath.Join(xdgDir("XDG_DATA_HOME", filepath.Join(".local", "share")), "microchat")
}

// CacheDir is for the trending-model cache: ~/.cache/microchat (or XDG override).
func CacheDir() string {
	return filepath.Join(xdgDir("XDG_CACHE_HOME", ".cache"), "microchat")
}

func xdgDir(envVar, fallback string) string {
	if v := os.Getenv(envVar); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, fallback)
}

// Load reads Dir()/config.toml, overlaying it on defaults. A missing file is
// not an error; a malformed one is.
func Load() (*Config, error) {
	return loadFrom(filepath.Join(Dir(), "config.toml"))
}

func loadFrom(path string) (*Config, error) {
	cfg := Default()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}
	if err := toml.Unmarshal(raw, cfg); err != nil {
		return nil, err
	}
	if cfg.Theme == "" {
		cfg.Theme = "dark"
	}
	if cfg.DefaultProvider == "" {
		cfg.DefaultProvider = "cheapest"
	}
	if cfg.Tools.MaxRounds <= 0 {
		cfg.Tools.MaxRounds = 5
	}
	return cfg, nil
}
