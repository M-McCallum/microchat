package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/M-McCallum/microchat/internal/api"
)

const (
	maxFetchBytes = 3 << 20 // page download cap
	maxFetchChars = 8000    // text returned to the model
)

type fetchTool struct{}

func (t *fetchTool) Spec() api.ToolSpec {
	return api.ToolSpec{
		Type: "function",
		Function: api.ToolFunction{
			Name:        "fetch_url",
			Description: "Fetch a web page and return its readable text content (HTML is stripped, long pages truncated).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "The http(s) URL to fetch",
					},
				},
				"required": []string{"url"},
			},
		},
	}
}

func (t *fetchTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.URL) == "" {
		return "", fmt.Errorf("fetch_url needs a non-empty \"url\" argument")
	}
	u := strings.TrimSpace(in.URL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "", fmt.Errorf("only http(s) URLs are supported")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,application/json;q=0.9,*/*;q=0.5")
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %s", resp.Status)
	}

	ct := resp.Header.Get("Content-Type")
	if ct != "" && !strings.Contains(ct, "text/") &&
		!strings.Contains(ct, "json") && !strings.Contains(ct, "xml") {
		return "", fmt.Errorf("unsupported content type %q", ct)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes))
	if err != nil {
		return "", err
	}

	text := htmlToText(string(raw))
	if len(text) > maxFetchChars {
		text = text[:maxFetchChars] + "\n\n[truncated]"
	}
	if strings.TrimSpace(text) == "" {
		return "(page contained no readable text)", nil
	}
	return text, nil
}

var (
	dropBlockRes = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`),
		regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`),
		regexp.MustCompile(`(?is)<noscript[^>]*>.*?</noscript>`),
		regexp.MustCompile(`(?is)<head[^>]*>.*?</head>`),
		regexp.MustCompile(`(?is)<!--.*?-->`),
	}
	blockBreakRe = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6]|section|article|blockquote|pre)[^>]*>`)
	multiBlankRe = regexp.MustCompile(`\n{3,}`)
)

// htmlToText is a deliberately simple readability pass: drop non-content
// blocks, keep block boundaries as newlines, strip remaining tags.
func htmlToText(page string) string {
	for _, re := range dropBlockRes {
		page = re.ReplaceAllString(page, "")
	}
	page = blockBreakRe.ReplaceAllString(page, "\n")
	page = cleanTextKeepLines(page)
	return strings.TrimSpace(multiBlankRe.ReplaceAllString(page, "\n\n"))
}

func cleanTextKeepLines(s string) string {
	s = tagRe.ReplaceAllString(s, "")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.Join(strings.Fields(unescape(ln)), " ")
	}
	return strings.Join(lines, "\n")
}
