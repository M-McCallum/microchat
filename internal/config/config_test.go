package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsWhenMissing(t *testing.T) {
	cfg, err := loadFrom(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "dark" || cfg.DefaultProvider != "cheapest" || cfg.Params.Temperature != 0.7 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadOverlay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(`
theme = "hf"
default_model = "meta-llama/Llama-3.3-70B-Instruct"

[params]
temperature = 0.2
max_tokens = 1024
system_prompt = "be terse"

[keys]
copy_response = "ctrl+b"

[themes.solar]
accent = "#b58900"
`), 0o644)

	cfg, err := loadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "hf" || cfg.Params.Temperature != 0.2 || cfg.Params.SystemPrompt != "be terse" {
		t.Errorf("overlay failed: %+v", cfg)
	}
	if cfg.Themes["solar"]["accent"] != "#b58900" {
		t.Errorf("user theme not parsed: %+v", cfg.Themes)
	}

	km := KeymapFromConfig(cfg.Keys)
	if got := km.CopyResponse.Keys(); len(got) != 1 || got[0] != "ctrl+b" {
		t.Errorf("keymap override = %v, want [ctrl+b]", got)
	}
	if got := km.Send.Keys(); len(got) != 1 || got[0] != "enter" {
		t.Errorf("untouched binding changed: %v", got)
	}
}

func TestLoadMalformed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(`theme = [broken`), 0o644)
	if _, err := loadFrom(path); err == nil {
		t.Error("expected error for malformed TOML")
	}
}

func TestResolveTokenOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HF_HOME", "")
	t.Setenv("HF_TOKEN", "")
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "")

	if got := ResolveToken(""); got != "" {
		t.Errorf("empty environment: got %q", got)
	}

	// hf CLI file is the last resort
	os.MkdirAll(filepath.Join(home, ".cache", "huggingface"), 0o755)
	os.WriteFile(filepath.Join(home, ".cache", "huggingface", "token"), []byte("hf_file\n"), 0o644)
	if got := ResolveToken(""); got != "hf_file" {
		t.Errorf("file token: got %q", got)
	}

	// config beats file
	if got := ResolveToken("hf_config"); got != "hf_config" {
		t.Errorf("config token: got %q", got)
	}

	// env beats config
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "hf_hub_env")
	if got := ResolveToken("hf_config"); got != "hf_hub_env" {
		t.Errorf("hub env token: got %q", got)
	}
	t.Setenv("HF_TOKEN", "hf_env")
	if got := ResolveToken("hf_config"); got != "hf_env" {
		t.Errorf("HF_TOKEN precedence: got %q", got)
	}
}

func TestStateRoundTrip(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if st := LoadState(); st.LastModel != "" {
		t.Fatalf("fresh state not empty: %+v", st)
	}
	if err := SaveState(State{LastModel: "org/m", LastProvider: "prov"}); err != nil {
		t.Fatal(err)
	}
	st := LoadState()
	if st.LastModel != "org/m" || st.LastProvider != "prov" {
		t.Errorf("state = %+v", st)
	}
}
