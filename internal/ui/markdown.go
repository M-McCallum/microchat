package ui

import (
	"strings"

	"github.com/charmbracelet/glamour"
)

// mdCache renders completed assistant messages with glamour, cached per
// message index. A width change (terminal resize) invalidates everything.
// In-flight streaming text is deliberately NOT glamour-rendered — the caller
// shows it as plain wrapped text until the stream completes.
type mdCache struct {
	style string // glamour standard style: "dark" | "light"
	width int
	r     *glamour.TermRenderer
	cache map[int]string
}

func newMDCache(style string) *mdCache {
	return &mdCache{style: style, cache: make(map[int]string)}
}

func (c *mdCache) setWidth(w int) {
	if w == c.width {
		return
	}
	c.width = w
	c.r = nil
	c.cache = make(map[int]string)
}

// invalidateFrom drops cached renders at or after idx (used when the session
// is replaced or truncated).
func (c *mdCache) invalidateAll() {
	c.cache = make(map[int]string)
}

func (c *mdCache) render(idx int, content string) string {
	if s, ok := c.cache[idx]; ok {
		return s
	}
	if c.r == nil {
		w := c.width
		if w < 10 {
			w = 10
		}
		r, err := glamour.NewTermRenderer(
			glamour.WithStandardStyle(c.style),
			glamour.WithWordWrap(w),
		)
		if err != nil {
			return content
		}
		c.r = r
	}
	out, err := c.r.Render(content)
	if err != nil {
		out = content
	}
	out = strings.Trim(out, "\n")
	c.cache[idx] = out
	return out
}
