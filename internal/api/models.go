package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
)

// Pricing is USD per 1M tokens.
type Pricing struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
}

type Provider struct {
	Name                string   `json:"provider"`
	Status              string   `json:"status"`
	ContextLength       int      `json:"context_length"`
	Pricing             *Pricing `json:"pricing"`
	IsFree              bool     `json:"is_free"`
	SupportsTools       bool     `json:"supports_tools"`
	FirstTokenLatencyMS float64  `json:"first_token_latency_ms"`
	Throughput          float64  `json:"throughput"`
}

func (p Provider) Live() bool { return p.Status == "live" }

// totalPrice is the cheapness metric: input + output price per 1M tokens.
func (p Provider) totalPrice() float64 {
	if p.Pricing == nil {
		return 0
	}
	return p.Pricing.Input + p.Pricing.Output
}

type Architecture struct {
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
}

type Model struct {
	ID           string       `json:"id"`
	OwnedBy      string       `json:"owned_by"`
	Created      int64        `json:"created"`
	Architecture Architecture `json:"architecture"`
	Providers    []Provider   `json:"providers"`
}

// LiveProviders returns the model's live providers sorted cheapest-first:
// free providers first, then by input+output price ascending, providers
// without pricing data last (tie-broken by first-token latency).
func (m Model) LiveProviders() []Provider {
	var out []Provider
	for _, p := range m.Providers {
		if p.Live() {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.IsFree != b.IsFree {
			return a.IsFree
		}
		if (a.Pricing == nil) != (b.Pricing == nil) {
			return a.Pricing != nil
		}
		if a.Pricing != nil && a.totalPrice() != b.totalPrice() {
			return a.totalPrice() < b.totalPrice()
		}
		return a.FirstTokenLatencyMS < b.FirstTokenLatencyMS
	})
	return out
}

// CheapestProvider returns the cheapest live provider, or nil if none.
func (m Model) CheapestProvider() *Provider {
	ps := m.LiveProviders()
	if len(ps) == 0 {
		return nil
	}
	return &ps[0]
}

// AcceptsImages reports whether the model takes image input (vision models).
func (m Model) AcceptsImages() bool {
	for _, mod := range m.Architecture.InputModalities {
		if mod == "image" {
			return true
		}
	}
	return false
}

func (m Model) TextOutput() bool {
	for _, mod := range m.Architecture.OutputModalities {
		if mod == "text" {
			return true
		}
	}
	return false
}

type modelList struct {
	Data []Model `json:"data"`
}

// ListModels fetches /v1/models (no auth required) and returns models that
// output text and have at least one live provider.
func (c *Client) ListModels(ctx context.Context) ([]Model, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model list: unexpected status %s", resp.Status)
	}
	var list modelList
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, fmt.Errorf("model list: %w", err)
	}
	var out []Model
	for _, m := range list.Data {
		if m.TextOutput() && len(m.LiveProviders()) > 0 {
			out = append(out, m)
		}
	}
	return out, nil
}
