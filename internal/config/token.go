package config

import (
	"os"
	"path/filepath"
	"strings"
)

// TokenFilePath is microchat's own token file, written by the in-app token
// entry screen.
func TokenFilePath() string {
	return filepath.Join(Dir(), "token")
}

// SaveToken persists a token to TokenFilePath with owner-only permissions.
func SaveToken(token string) error {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(TokenFilePath(), []byte(strings.TrimSpace(token)+"\n"), 0o600)
}

// ResolveToken finds the Hugging Face API token, in order: HF_TOKEN env,
// HUGGING_FACE_HUB_TOKEN env, the config file's token key, microchat's own
// token file, then the hf CLI's stored token files ($HF_HOME/token,
// ~/.cache/huggingface/token, ~/.huggingface/token). Returns "" if none is
// found.
func ResolveToken(cfgToken string) string {
	if t := os.Getenv("HF_TOKEN"); strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	if t := os.Getenv("HUGGING_FACE_HUB_TOKEN"); strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	if strings.TrimSpace(cfgToken) != "" {
		return strings.TrimSpace(cfgToken)
	}
	for _, p := range append([]string{TokenFilePath()}, tokenFilePaths()...) {
		if raw, err := os.ReadFile(p); err == nil {
			if t := strings.TrimSpace(string(raw)); t != "" {
				return t
			}
		}
	}
	return ""
}

func tokenFilePaths() []string {
	var paths []string
	if hfHome := os.Getenv("HF_HOME"); hfHome != "" {
		paths = append(paths, filepath.Join(hfHome, "token"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths,
			filepath.Join(home, ".cache", "huggingface", "token"),
			filepath.Join(home, ".huggingface", "token"),
		)
	}
	return paths
}
