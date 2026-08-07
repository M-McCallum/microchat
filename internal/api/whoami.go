package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// WhoamiURL is a package var so tests can point it at a fixture server.
var WhoamiURL = "https://huggingface.co/api/whoami-v2"

// ValidateToken checks a token against the Hub and returns the account name.
func ValidateToken(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, WhoamiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var who struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&who); err != nil {
			return "", err
		}
		return who.Name, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", fmt.Errorf("token was rejected by Hugging Face — check it and try again")
	default:
		return "", fmt.Errorf("could not validate token: %s", resp.Status)
	}
}
