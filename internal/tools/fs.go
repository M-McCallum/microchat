package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/M-McCallum/microchat/internal/api"
)

const (
	maxFileReadBytes = 2 << 20 // raw read cap
	maxFileChars     = 12000   // text returned to the model
	maxDirEntries    = 200
)

// Access is the kind of filesystem permission a tool call needs.
type Access string

const (
	AccessRead  Access = "read"
	AccessWrite Access = "write"
)

// PermissionedTool is implemented by tools whose calls need explicit user
// approval before executing. Permission inspects the call arguments and
// returns the access kind and the normalized absolute path involved.
type PermissionedTool interface {
	Tool
	Permission(args json.RawMessage) (Access, string, error)
}

// NormalizePath expands ~, makes the path absolute, and resolves symlinks
// (of the parent directory for not-yet-existing files) so permission grants
// can't be bypassed via links or relative tricks.
func NormalizePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("empty path")
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	dir, base := filepath.Split(abs)
	if rdir, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
		return filepath.Join(rdir, base), nil
	}
	return abs, nil
}

// GrantDir is the directory an "allow directory" grant covers for a path:
// the path itself when it is a directory, its parent otherwise.
func GrantDir(path string) string {
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		return path
	}
	return filepath.Dir(path)
}

// PermStore holds session-scoped filesystem grants: exact paths and whole
// directory subtrees, tracked separately per access kind.
type PermStore struct {
	paths map[string]bool
	dirs  map[Access][]string
}

func NewPermStore() *PermStore {
	return &PermStore{paths: make(map[string]bool), dirs: make(map[Access][]string)}
}

func permKey(a Access, path string) string { return string(a) + "\x00" + path }

func (s *PermStore) GrantPath(a Access, path string) { s.paths[permKey(a, path)] = true }

func (s *PermStore) GrantDirTree(a Access, dir string) { s.dirs[a] = append(s.dirs[a], dir) }

func (s *PermStore) Allowed(a Access, path string) bool {
	if s.paths[permKey(a, path)] {
		return true
	}
	for _, dir := range s.dirs[a] {
		if underDir(path, dir) {
			return true
		}
	}
	return false
}

func underDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// --- read_file ---

type readFileTool struct{}

func (t *readFileTool) Spec() api.ToolSpec {
	return api.ToolSpec{
		Type: "function",
		Function: api.ToolFunction{
			Name:        "read_file",
			Description: "Read a text file from the user's filesystem. Use absolute paths (~ is allowed). The user is asked for permission.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute path of the file to read",
					},
				},
				"required": []string{"path"},
			},
		},
	}
}

func (t *readFileTool) Permission(args json.RawMessage) (Access, string, error) {
	path, err := pathArg(args, "read_file")
	return AccessRead, path, err
}

func (t *readFileTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	path, err := pathArg(args, "read_file")
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "", fmt.Errorf("%s is a directory — use list_dir", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileReadBytes))
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return fmt.Sprintf("(binary file, %d bytes — cannot display as text)", fi.Size()), nil
	}
	text := string(raw)
	if len(text) > maxFileChars {
		text = text[:maxFileChars] + fmt.Sprintf("\n\n[truncated — file is %d bytes]", fi.Size())
	}
	return text, nil
}

// --- list_dir ---

type listDirTool struct{}

func (t *listDirTool) Spec() api.ToolSpec {
	return api.ToolSpec{
		Type: "function",
		Function: api.ToolFunction{
			Name:        "list_dir",
			Description: "List the entries of a directory on the user's filesystem (directories end with /). The user is asked for permission.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute path of the directory to list",
					},
				},
				"required": []string{"path"},
			},
		},
	}
}

func (t *listDirTool) Permission(args json.RawMessage) (Access, string, error) {
	path, err := pathArg(args, "list_dir")
	return AccessRead, path, err
}

func (t *listDirTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	path, err := pathArg(args, "list_dir")
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%d entries)\n", path, len(entries))
	for i, e := range entries {
		if i >= maxDirEntries {
			fmt.Fprintf(&b, "… and %d more\n", len(entries)-maxDirEntries)
			break
		}
		if e.IsDir() {
			fmt.Fprintf(&b, "%s/\n", e.Name())
			continue
		}
		if info, err := e.Info(); err == nil {
			fmt.Fprintf(&b, "%s (%d bytes)\n", e.Name(), info.Size())
		} else {
			fmt.Fprintf(&b, "%s\n", e.Name())
		}
	}
	return b.String(), nil
}

// --- write_file ---

type writeFileTool struct{}

func (t *writeFileTool) Spec() api.ToolSpec {
	return api.ToolSpec{
		Type: "function",
		Function: api.ToolFunction{
			Name:        "write_file",
			Description: "Write text content to a file on the user's filesystem, replacing it if it exists. The directory must already exist. The user is asked for permission.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute path of the file to write",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "The full content to write",
					},
				},
				"required": []string{"path", "content"},
			},
		},
	}
}

func (t *writeFileTool) Permission(args json.RawMessage) (Access, string, error) {
	path, _, err := writeArgs(args)
	return AccessWrite, path, err
}

func (t *writeFileTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	path, content, err := writeArgs(args)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		return "", fmt.Errorf("%s is a directory", path)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(content), path), nil
}

// --- arg helpers ---

func pathArg(args json.RawMessage, tool string) (string, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.Path) == "" {
		return "", fmt.Errorf("%s needs a non-empty \"path\" argument", tool)
	}
	return NormalizePath(in.Path)
}

func writeArgs(args json.RawMessage) (path, content string, err error) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.Path) == "" {
		return "", "", fmt.Errorf("write_file needs \"path\" and \"content\" arguments")
	}
	p, err := NormalizePath(in.Path)
	return p, in.Content, err
}
