// Package tools implements the local tools microchat exposes to models via
// OpenAI-style function calling: web_search and fetch_url.
package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/M-McCallum/microchat/internal/api"
)

// Tool is one callable function exposed to the model.
type Tool interface {
	Spec() api.ToolSpec
	Execute(ctx context.Context, args json.RawMessage) (string, error)
}

// Options configures the default toolset.
type Options struct {
	// TavilyKey switches web_search from DuckDuckGo to Tavily when set.
	TavilyKey string
	// Filesystem adds read_file, list_dir, and write_file (each call is
	// gated by a user permission prompt).
	Filesystem bool
}

type Registry struct {
	list   []Tool
	byName map[string]Tool
}

func NewRegistry(ts ...Tool) *Registry {
	r := &Registry{byName: make(map[string]Tool)}
	for _, t := range ts {
		r.list = append(r.list, t)
		r.byName[t.Spec().Function.Name] = t
	}
	return r
}

// Default builds the standard toolset: web_search (Tavily if a key is
// configured, DuckDuckGo otherwise), fetch_url, and — when enabled — the
// permission-gated filesystem tools.
func Default(opts Options) *Registry {
	var backend searchBackend = duckduckgo{}
	if opts.TavilyKey != "" {
		backend = tavily{key: opts.TavilyKey}
	}
	ts := []Tool{
		&searchTool{backend: backend},
		&fetchTool{},
	}
	if opts.Filesystem {
		ts = append(ts, &readFileTool{}, &listDirTool{}, &writeFileTool{})
	}
	return NewRegistry(ts...)
}

func (r *Registry) Specs() []api.ToolSpec {
	specs := make([]api.ToolSpec, 0, len(r.list))
	for _, t := range r.list {
		specs = append(specs, t.Spec())
	}
	return specs
}

// Lookup returns a registered tool by name.
func (r *Registry) Lookup(name string) (Tool, bool) {
	t, ok := r.byName[name]
	return t, ok
}

// Execute runs a named tool. Errors are returned as values so callers can
// feed them back to the model as tool output rather than aborting the turn.
func (r *Registry) Execute(ctx context.Context, name string, args json.RawMessage) (string, error) {
	t, ok := r.byName[name]
	if !ok {
		return "", fmt.Errorf("unknown tool %q", name)
	}
	return t.Execute(ctx, args)
}
