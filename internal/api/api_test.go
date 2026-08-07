package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLiveProvidersCheapestFirst(t *testing.T) {
	m := Model{Providers: []Provider{
		{Name: "no-pricing", Status: "live"},
		{Name: "expensive", Status: "live", Pricing: &Pricing{Input: 3, Output: 15}},
		{Name: "offline", Status: "offline", Pricing: &Pricing{Input: 0.01, Output: 0.01}},
		{Name: "cheap", Status: "live", Pricing: &Pricing{Input: 0.09, Output: 0.18}},
		{Name: "free", Status: "live", IsFree: true},
	}}
	got := m.LiveProviders()
	want := []string{"free", "cheap", "expensive", "no-pricing"}
	if len(got) != len(want) {
		t.Fatalf("got %d providers, want %d", len(got), len(want))
	}
	for i, name := range want {
		if got[i].Name != name {
			t.Errorf("position %d: got %s, want %s", i, got[i].Name, name)
		}
	}
	if c := m.CheapestProvider(); c == nil || c.Name != "free" {
		t.Errorf("CheapestProvider = %v, want free", c)
	}
}

func TestLiveProvidersTieBreakByLatency(t *testing.T) {
	m := Model{Providers: []Provider{
		{Name: "slow", Status: "live", Pricing: &Pricing{Input: 1, Output: 2}, FirstTokenLatencyMS: 900},
		{Name: "fast", Status: "live", Pricing: &Pricing{Input: 1, Output: 2}, FirstTokenLatencyMS: 100},
	}}
	if got := m.LiveProviders()[0].Name; got != "fast" {
		t.Errorf("tie-break winner = %s, want fast", got)
	}
}

func sseServer(t *testing.T, lines []string, delay time.Duration) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for _, line := range lines {
			fmt.Fprint(w, line+"\n\n")
			fl.Flush()
			if delay > 0 {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(delay):
				}
			}
		}
	}))
}

func collect(ch <-chan StreamEvent) (text string, done StreamEvent) {
	for ev := range ch {
		if ev.Done {
			done = ev
			continue
		}
		text += ev.Delta
	}
	return
}

func TestStreamChat(t *testing.T) {
	srv := sseServer(t, []string{
		`data: {"choices":[{"delta":{"content":"Hel"}}]}`,
		`data: {"choices":[{"delta":{"content":"lo!"}}]}`,
		`data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3}}`,
		`data: [DONE]`,
		`data: {"choices":[{"delta":{"content":"IGNORED"}}]}`,
	}, 0)
	defer srv.Close()

	c := NewClient("test-token").WithBaseURL(srv.URL)
	ch := make(chan StreamEvent, 16)
	go c.StreamChat(context.Background(), ChatRequest{Model: "m"}, ch)
	text, done := collect(ch)

	if text != "Hello!" {
		t.Errorf("text = %q, want Hello!", text)
	}
	if done.Err != nil {
		t.Errorf("err = %v", done.Err)
	}
	if done.Usage == nil || done.Usage.PromptTokens != 12 || done.Usage.CompletionTokens != 3 {
		t.Errorf("usage = %+v", done.Usage)
	}
}

func TestStreamChatCancel(t *testing.T) {
	srv := sseServer(t, []string{
		`data: {"choices":[{"delta":{"content":"a"}}]}`,
		`data: {"choices":[{"delta":{"content":"b"}}]}`,
		`data: {"choices":[{"delta":{"content":"c"}}]}`,
	}, 200*time.Millisecond)
	defer srv.Close()

	c := NewClient("test-token").WithBaseURL(srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan StreamEvent, 16)
	go c.StreamChat(ctx, ChatRequest{Model: "m"}, ch)

	<-ch // first delta
	cancel()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return // channel closed after cancel — no goroutine leak
			}
		case <-deadline:
			t.Fatal("stream channel not closed after cancel")
		}
	}
}

func TestStreamChatToolCallDeltas(t *testing.T) {
	// id/name arrive once; JSON arguments stream in fragments; two calls
	// interleave by index — all standard OpenAI streaming behavior.
	srv := sseServer(t, []string{
		`data: {"choices":[{"delta":{"content":"Let me check."}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"web_search","arguments":""}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"que"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","function":{"name":"fetch_url","arguments":"{\"url\":\"x\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ry\":\"go\"}"}}]}}]}`,
		`data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":9}}`,
		`data: [DONE]`,
	}, 0)
	defer srv.Close()

	c := NewClient("test-token").WithBaseURL(srv.URL)
	ch := make(chan StreamEvent, 16)
	go c.StreamChat(context.Background(), ChatRequest{Model: "m"}, ch)
	text, done := collect(ch)

	if text != "Let me check." {
		t.Errorf("text = %q", text)
	}
	if len(done.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v, want 2", done.ToolCalls)
	}
	a, b := done.ToolCalls[0], done.ToolCalls[1]
	if a.ID != "call_a" || a.Function.Name != "web_search" || a.Function.Arguments != `{"query":"go"}` {
		t.Errorf("call a = %+v", a)
	}
	if b.ID != "call_b" || b.Function.Name != "fetch_url" || b.Function.Arguments != `{"url":"x"}` {
		t.Errorf("call b = %+v", b)
	}
	if done.Usage == nil || done.Usage.CompletionTokens != 9 {
		t.Errorf("usage = %+v", done.Usage)
	}
}

func TestStreamChatHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		fmt.Fprint(w, `{"error":{"message":"insufficient credits"}}`)
	}))
	defer srv.Close()

	c := NewClient("test-token").WithBaseURL(srv.URL)
	ch := make(chan StreamEvent, 16)
	go c.StreamChat(context.Background(), ChatRequest{Model: "m"}, ch)
	_, done := collect(ch)

	if done.Err == nil || !strings.Contains(done.Err.Error(), "insufficient credits") {
		t.Errorf("err = %v, want insufficient credits", done.Err)
	}
}

func TestListModelsFiltersNonText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[
			{"id":"a/chat","architecture":{"output_modalities":["text"]},"providers":[{"provider":"p","status":"live"}]},
			{"id":"b/image","architecture":{"output_modalities":["image"]},"providers":[{"provider":"p","status":"live"}]},
			{"id":"c/dead","architecture":{"output_modalities":["text"]},"providers":[{"provider":"p","status":"offline"}]}
		]}`)
	}))
	defer srv.Close()

	c := NewClient("").WithBaseURL(srv.URL)
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "a/chat" {
		t.Errorf("models = %+v, want just a/chat", models)
	}
}

func TestChatMessageMarshalImages(t *testing.T) {
	// Plain messages keep the simple string content shape.
	plain, _ := json.Marshal(ChatMessage{Role: "user", Content: "hi"})
	if string(plain) != `{"content":"hi","role":"user"}` {
		t.Errorf("plain message = %s", plain)
	}

	// With images, content becomes the multimodal parts array.
	raw, _ := json.Marshal(ChatMessage{
		Role: "user", Content: "what is this?",
		Images: []string{"data:image/png;base64,AAAA"},
	})
	var out struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("content is not a parts array: %v\n%s", err, raw)
	}
	if len(out.Content) != 2 || out.Content[0].Type != "text" ||
		out.Content[0].Text != "what is this?" ||
		out.Content[1].Type != "image_url" ||
		out.Content[1].ImageURL.URL != "data:image/png;base64,AAAA" {
		t.Errorf("parts = %+v", out.Content)
	}
}

func TestModelAcceptsImages(t *testing.T) {
	vision := Model{Architecture: Architecture{InputModalities: []string{"text", "image"}}}
	textOnly := Model{Architecture: Architecture{InputModalities: []string{"text"}}}
	if !vision.AcceptsImages() || textOnly.AcceptsImages() {
		t.Error("AcceptsImages misclassified models")
	}
}
