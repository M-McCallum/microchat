package api

import (
	"context"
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
