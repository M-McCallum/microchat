package ui

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/M-McCallum/microchat/internal/session"
)

const maxImageBytes = 10 << 20

var imageMIMEs = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// loadAttachment reads an image file into a data-URI attachment. The path may
// use ~, be quoted, or contain backslash-escaped spaces (terminal drag-drop).
func loadAttachment(path string) (session.Attachment, error) {
	var a session.Attachment
	path = cleanDroppedPath(path)
	if path == "" {
		return a, fmt.Errorf("usage: /attach <image path>")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return a, err
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	mime, ok := imageMIMEs[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return a, fmt.Errorf("unsupported image type %q (png, jpg, gif, webp)", filepath.Ext(path))
	}
	fi, err := os.Stat(path)
	if err != nil {
		return a, err
	}
	if fi.Size() > maxImageBytes {
		return a, fmt.Errorf("image is %.1f MB — max is %d MB", float64(fi.Size())/(1<<20), maxImageBytes>>20)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return a, err
	}
	return session.Attachment{
		Name:    filepath.Base(path),
		DataURI: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw),
	}, nil
}

// cleanDroppedPath strips the quoting/escaping terminals add when a file is
// dragged onto the window.
func cleanDroppedPath(p string) string {
	p = strings.TrimSpace(p)
	for _, q := range []string{`"`, `'`} {
		if strings.HasPrefix(p, q) && strings.HasSuffix(p, q) && len(p) >= 2 {
			p = p[1 : len(p)-1]
		}
	}
	return strings.ReplaceAll(p, `\ `, ` `)
}

func formatBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f kB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// attachmentSize approximates the original file size from the data URI.
func attachmentSize(a session.Attachment) int {
	if i := strings.Index(a.DataURI, ","); i >= 0 {
		return len(a.DataURI[i+1:]) * 3 / 4
	}
	return 0
}
