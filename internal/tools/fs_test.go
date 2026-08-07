package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFileTool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	os.WriteFile(path, []byte("hello file"), 0o644)

	tool := &readFileTool{}
	out, err := tool.Execute(context.Background(), argJSON(t, map[string]any{"path": path}))
	if err != nil {
		t.Fatal(err)
	}
	if out != "hello file" {
		t.Errorf("read = %q", out)
	}

	// Binary content is not dumped raw.
	bin := filepath.Join(dir, "blob.bin")
	os.WriteFile(bin, []byte{1, 0, 2, 0}, 0o644)
	out, err = tool.Execute(context.Background(), argJSON(t, map[string]any{"path": bin}))
	if err != nil || !strings.Contains(out, "binary file") {
		t.Errorf("binary read = %q, %v", out, err)
	}

	// Directories are rejected with a pointer to list_dir.
	if _, err := tool.Execute(context.Background(), argJSON(t, map[string]any{"path": dir})); err == nil {
		t.Error("expected error reading a directory")
	}

	// Permission reports read access on the normalized path.
	access, p, err := tool.Permission(argJSON(t, map[string]any{"path": path}))
	if err != nil || access != AccessRead {
		t.Fatalf("permission = %v %v", access, err)
	}
	if want, _ := NormalizePath(path); p != want {
		t.Errorf("permission path = %q, want %q", p, want)
	}
}

func TestListDirTool(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("x"), 0o644)
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)

	tool := &listDirTool{}
	out, err := tool.Execute(context.Background(), argJSON(t, map[string]any{"path": dir}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "b.txt (1 bytes)") || !strings.Contains(out, "sub/") {
		t.Errorf("listing = %q", out)
	}
}

func TestWriteFileTool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.txt")

	tool := &writeFileTool{}
	out, err := tool.Execute(context.Background(), argJSON(t, map[string]any{"path": path, "content": "written"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "wrote 7 bytes") {
		t.Errorf("result = %q", out)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "written" {
		t.Errorf("file content = %q", got)
	}

	if access, _, _ := tool.Permission(argJSON(t, map[string]any{"path": path, "content": ""})); access != AccessWrite {
		t.Errorf("access = %v, want write", access)
	}
}

func TestPermStore(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o755)
	file := filepath.Join(sub, "f.txt")

	s := NewPermStore()
	if s.Allowed(AccessRead, file) {
		t.Fatal("empty store allowed access")
	}

	// Exact path grant covers only that path and access kind.
	s.GrantPath(AccessRead, file)
	if !s.Allowed(AccessRead, file) {
		t.Error("path grant not honored")
	}
	if s.Allowed(AccessWrite, file) {
		t.Error("read grant leaked into write access")
	}
	if s.Allowed(AccessRead, filepath.Join(sub, "other.txt")) {
		t.Error("path grant leaked to sibling")
	}

	// Directory grant covers the subtree, not siblings of the dir.
	s2 := NewPermStore()
	s2.GrantDirTree(AccessRead, sub)
	if !s2.Allowed(AccessRead, file) || !s2.Allowed(AccessRead, sub) {
		t.Error("dir grant not honored for subtree")
	}
	if s2.Allowed(AccessRead, filepath.Join(dir, "outside.txt")) {
		t.Error("dir grant leaked outside the tree")
	}
	// Prefix trickery: /tmp/x/subEvil must not match a grant for /tmp/x/sub.
	if s2.Allowed(AccessRead, sub+"evil/f.txt") {
		t.Error("dir grant matched a sibling with the same name prefix")
	}
}

func TestNormalizePathSymlinks(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.Mkdir(real, 0o755)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	os.WriteFile(filepath.Join(real, "f.txt"), []byte("x"), 0o644)

	got, err := NormalizePath(filepath.Join(link, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := NormalizePath(filepath.Join(real, "f.txt"))
	if got != want {
		t.Errorf("symlink not resolved: %q vs %q", got, want)
	}

	// A not-yet-existing file resolves through its (linked) parent.
	got, err = NormalizePath(filepath.Join(link, "new.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got) != want[:len(want)-len("/f.txt")] {
		t.Errorf("new-file parent not resolved: %q", got)
	}
}

func TestDefaultRegistryFilesystem(t *testing.T) {
	r := Default(Options{Filesystem: true})
	var names []string
	for _, s := range r.Specs() {
		names = append(names, s.Function.Name)
	}
	want := "web_search fetch_url read_file list_dir write_file"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("specs = %q, want %q", got, want)
	}
	// Filesystem tools all require permission; web tools do not.
	for _, name := range []string{"read_file", "list_dir", "write_file"} {
		tool, _ := r.Lookup(name)
		if _, ok := tool.(PermissionedTool); !ok {
			t.Errorf("%s is not permission-gated", name)
		}
	}
	web, _ := r.Lookup("web_search")
	if _, ok := web.(PermissionedTool); ok {
		t.Error("web_search should not need permission")
	}
}

func argJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
