// Package api is a minimal client for the Hugging Face Inference Providers
// router (https://router.huggingface.co/v1) and the Hub model-listing API.
package api

import (
	"net/http"
	"time"
)

const DefaultBaseURL = "https://router.huggingface.co/v1"

type Client struct {
	baseURL string
	token   string
	// http has an overall timeout and is used for plain JSON requests.
	http *http.Client
	// stream has no overall timeout so long generations aren't cut off;
	// cancellation is via request context.
	stream *http.Client
}

func NewClient(token string) *Client {
	return &Client{
		baseURL: DefaultBaseURL,
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
		stream:  &http.Client{},
	}
}

// WithBaseURL overrides the router URL (used by tests).
func (c *Client) WithBaseURL(u string) *Client {
	c.baseURL = u
	return c
}

// SetToken swaps the bearer token, e.g. after in-app token entry.
func (c *Client) SetToken(token string) {
	c.token = token
}
