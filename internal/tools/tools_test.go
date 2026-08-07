package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const ddgFixture = `
<html><body><form><table>
<tr><td>1.</td><td><a rel="nofollow" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2F&amp;rut=abc">Go <b>Documentation</b></a></td></tr>
<tr><td></td><td class="result-snippet">The Go programming language &amp; its docs.</td></tr>
<tr><td>2.</td><td><a rel="nofollow" href="https://example.com/direct">Direct Result</a></td></tr>
<tr><td></td><td class="result-snippet">A directly linked page.</td></tr>
</table></form></body></html>`

func TestParseDDGLite(t *testing.T) {
	got := parseDDGLite(ddgFixture)
	if len(got) != 2 {
		t.Fatalf("results = %d, want 2: %+v", len(got), got)
	}
	if got[0].URL != "https://go.dev/doc/" {
		t.Errorf("redirect not unwrapped: %q", got[0].URL)
	}
	if got[0].Title != "Go Documentation" {
		t.Errorf("title = %q", got[0].Title)
	}
	if got[0].Snippet != "The Go programming language & its docs." {
		t.Errorf("snippet = %q", got[0].Snippet)
	}
	if got[1].URL != "https://example.com/direct" {
		t.Errorf("direct url = %q", got[1].URL)
	}
}

func TestTavilySearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		if req["api_key"] != "tv-key" || req["query"] != "golang" {
			t.Errorf("request = %+v", req)
		}
		fmt.Fprint(w, `{"answer":"Go is a language.","results":[{"title":"Go","url":"https://go.dev","content":"Homepage"}]}`)
	}))
	defer srv.Close()
	old := tavilyURL
	tavilyURL = srv.URL
	defer func() { tavilyURL = old }()

	tool := &searchTool{backend: tavily{key: "tv-key"}}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"golang"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Answer summary: Go is a language.", "1. Go", "https://go.dev", "Homepage"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestSearchToolRejectsEmptyQuery(t *testing.T) {
	tool := &searchTool{backend: duckduckgo{}}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Error("expected error for empty query")
	}
}

func TestFetchTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>t</title><style>body{}</style></head>
<body><script>var x=1;</script><h1>Heading</h1><p>First &amp; second.</p><div>Third</div></body></html>`)
	}))
	defer srv.Close()

	tool := &fetchTool{}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"url":"`+srv.URL+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "var x=1") || strings.Contains(out, "body{}") {
		t.Errorf("script/style leaked into output:\n%s", out)
	}
	for _, want := range []string{"Heading", "First & second.", "Third"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"url":"ftp://nope"}`)); err == nil {
		t.Error("expected error for non-http URL")
	}
}

func TestRegistry(t *testing.T) {
	r := Default(Options{})
	specs := r.Specs()
	if len(specs) != 2 || specs[0].Function.Name != "web_search" || specs[1].Function.Name != "fetch_url" {
		t.Errorf("specs = %+v", specs)
	}
	if _, err := r.Execute(context.Background(), "nope", nil); err == nil {
		t.Error("expected error for unknown tool")
	}
	// Tavily key switches the backend.
	rt := Default(Options{TavilyKey: "k"})
	st := rt.byName["web_search"].(*searchTool)
	if st.backend.Name() != "tavily" {
		t.Errorf("backend = %s, want tavily", st.backend.Name())
	}
}
