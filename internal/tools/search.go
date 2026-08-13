package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/M-McCallum/microchat/internal/api"
)

const maxSearchResults = 5

type searchResult struct {
	Title   string
	URL     string
	Snippet string
}

type searchBackend interface {
	Name() string
	Search(ctx context.Context, query string) ([]searchResult, string, error) // results, optional answer
}

type searchTool struct {
	backend searchBackend
}

func (t *searchTool) Spec() api.ToolSpec {
	return api.ToolSpec{
		Type: "function",
		Function: api.ToolFunction{
			Name:        "web_search",
			Description: "Search the web. Returns the top results with title, URL, and snippet. Use fetch_url to read a promising result in full.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "The search query",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

func (t *searchTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.Query) == "" {
		return "", fmt.Errorf("web_search needs a non-empty \"query\" argument")
	}
	results, answer, err := t.backend.Search(ctx, in.Query)
	if err != nil {
		return "", fmt.Errorf("%s: %w", t.backend.Name(), err)
	}
	if len(results) == 0 && answer == "" {
		return "No results found.", nil
	}
	var b strings.Builder
	if answer != "" {
		fmt.Fprintf(&b, "Answer summary: %s\n\n", answer)
	}
	for i, r := range results {
		fmt.Fprintf(&b, "%d. %s\n   %s\n", i+1, r.Title, r.URL)
		if r.Snippet != "" {
			fmt.Fprintf(&b, "   %s\n", truncate(r.Snippet, 300))
		}
	}
	return b.String(), nil
}

// --- Tavily ---

var tavilyURL = "https://api.tavily.com/search"

type tavily struct {
	key string
}

func (t tavily) Name() string { return "tavily" }

func (t tavily) Search(ctx context.Context, query string) ([]searchResult, string, error) {
	body, _ := json.Marshal(map[string]any{
		"api_key":        t.key,
		"query":          query,
		"max_results":    maxSearchResults,
		"include_answer": true,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tavilyURL, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, "", fmt.Errorf("status %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Answer  string `json:"answer"`
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, "", err
	}
	var results []searchResult
	for _, r := range out.Results {
		results = append(results, searchResult{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	return results, out.Answer, nil
}

// --- DuckDuckGo (no API key; scrapes the lite HTML endpoint) ---

var ddgURL = "https://lite.duckduckgo.com/lite/"

type duckduckgo struct{}

func (duckduckgo) Name() string { return "duckduckgo" }

func (duckduckgo) Search(ctx context.Context, query string) ([]searchResult, string, error) {
	u := ddgURL + "?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("status %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, "", err
	}
	page := string(raw)
	if strings.Contains(page, "anomaly-modal") || strings.Contains(page, "challenge-form") {
		return nil, "", fmt.Errorf("rate-limited (bot check) — retry in a minute, or set tavily_key under [tools] in the config for reliable search")
	}
	return parseDDGLite(page), "", nil
}

var (
	ddgLinkRe    = regexp.MustCompile(`(?s)<a[^>]+rel="nofollow"[^>]+href="([^"]+)"[^>]*>(.*?)</a>`)
	ddgSnippetRe = regexp.MustCompile(`(?s)<td class="result-snippet">(.*?)</td>`)
)

// parseDDGLite extracts results from the DuckDuckGo lite endpoint's simple
// table markup. Links and snippets appear in document order, one per result.
func parseDDGLite(page string) []searchResult {
	links := ddgLinkRe.FindAllStringSubmatch(page, -1)
	snippets := ddgSnippetRe.FindAllStringSubmatch(page, -1)

	var out []searchResult
	for i, l := range links {
		if len(out) >= maxSearchResults {
			break
		}
		r := searchResult{
			URL:   cleanDDGURL(html.UnescapeString(l[1])),
			Title: cleanText(l[2]),
		}
		if r.URL == "" || r.Title == "" {
			continue
		}
		if i < len(snippets) {
			r.Snippet = cleanText(snippets[i][1])
		}
		out = append(out, r)
	}
	return out
}

// cleanDDGURL unwraps DuckDuckGo's redirect links (…/l/?uddg=<real-url>).
func cleanDDGURL(href string) string {
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return href
	}
	if real := u.Query().Get("uddg"); real != "" {
		return real
	}
	return href
}

// --- shared helpers ---

const userAgent = "Mozilla/5.0 (compatible; microchat/1.0)"

func httpClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second}
}

var tagRe = regexp.MustCompile(`(?s)<[^>]*>`)

func unescape(s string) string { return html.UnescapeString(s) }

func cleanText(s string) string {
	s = tagRe.ReplaceAllString(s, "")
	s = unescape(s)
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
