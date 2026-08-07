package session

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// ExportMarkdown renders the session as a markdown document with YAML front
// matter. Assistant content is already markdown and passes through untouched.
func ExportMarkdown(s *Session) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %q\n", s.Title)
	fmt.Fprintf(&b, "model: %s\n", s.Model)
	fmt.Fprintf(&b, "provider: %s\n", s.Provider)
	fmt.Fprintf(&b, "created: %s\n", s.CreatedAt.Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "tokens: %d in / %d out\n", s.Totals.PromptTokens, s.Totals.CompletionTokens)
	fmt.Fprintf(&b, "cost: %s\n", FormatCost(s.Totals.CostUSD, s.Totals.Estimated, s.IsFree))
	b.WriteString("---\n")
	if strings.TrimSpace(s.Params.SystemPrompt) != "" {
		b.WriteString("\n## System\n\n")
		b.WriteString(s.Params.SystemPrompt)
		b.WriteString("\n")
	}
	for _, m := range s.Messages {
		switch m.Role {
		case "user":
			b.WriteString("\n## User\n\n")
		default:
			b.WriteString("\n## Assistant\n\n")
		}
		b.WriteString(strings.TrimRight(m.Content, "\n"))
		if m.Interrupted {
			b.WriteString("\n\n*(interrupted)*")
		}
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// ExportToFile writes the markdown export to ./microchat-<slug>-<date>.md in
// dir and returns the path.
func ExportToFile(s *Session, dir string) (string, error) {
	slug := slugRe.ReplaceAllString(strings.ToLower(s.Title), "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > 40 {
		slug = slug[:40]
	}
	if slug == "" {
		slug = "session"
	}
	name := fmt.Sprintf("microchat-%s-%s.md", slug, s.CreatedAt.Format("2006-01-02"))
	path := name
	if dir != "" {
		path = dir + string(os.PathSeparator) + name
	}
	if err := os.WriteFile(path, ExportMarkdown(s), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
