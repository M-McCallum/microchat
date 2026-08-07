package session

import (
	"strings"
	"testing"
	"time"

	"github.com/mitchcrum/microchat/internal/api"
)

func newTestSession() *Session {
	return New("org/model", "prov", &api.Pricing{Input: 0.5, Output: 2.0}, 128000, false,
		GenParams{Temperature: 0.7, MaxTokens: 100, SystemPrompt: "sys"})
}

func TestCostExact(t *testing.T) {
	s := newTestSession()
	s.AddUserMessage("hi")
	s.AddAssistantMessage("hello", &api.Usage{PromptTokens: 1000, CompletionTokens: 500}, false)

	m := s.Messages[1]
	if m.Usage.Estimated {
		t.Error("usage should not be estimated")
	}
	// 1000 * 0.5/1e6 + 500 * 2.0/1e6 = 0.0005 + 0.001
	if want := 0.0015; m.CostUSD != want {
		t.Errorf("cost = %v, want %v", m.CostUSD, want)
	}
	if s.Totals.CostUSD != m.CostUSD || s.Totals.PromptTokens != 1000 {
		t.Errorf("totals = %+v", s.Totals)
	}
}

func TestCostEstimatedFallback(t *testing.T) {
	s := newTestSession()
	s.AddUserMessage("aaaa")                            // 4 chars
	s.AddAssistantMessage("bbbbbbbb", nil, false)       // 8 chars → 2 tokens
	m := s.Messages[1]
	if !m.Usage.Estimated || !s.Totals.Estimated {
		t.Error("expected estimated usage")
	}
	if m.Usage.CompletionTokens != 2 {
		t.Errorf("completion tokens = %d, want 2", m.Usage.CompletionTokens)
	}
	// prompt estimate: system "sys" (3) + user "aaaa" (4) = 7 chars → 2 tokens
	if m.Usage.PromptTokens != 2 {
		t.Errorf("prompt tokens = %d, want 2", m.Usage.PromptTokens)
	}
}

func TestFreeCostsNothing(t *testing.T) {
	s := New("m", "p", &api.Pricing{Input: 1, Output: 1}, 0, true, GenParams{})
	s.AddUserMessage("q")
	s.AddAssistantMessage("a", &api.Usage{PromptTokens: 100, CompletionTokens: 100}, false)
	if s.Totals.CostUSD != 0 {
		t.Errorf("free session cost = %v", s.Totals.CostUSD)
	}
	if got := FormatCost(0, false, true); got != "$0.00 (free)" {
		t.Errorf("FormatCost free = %q", got)
	}
}

func TestChatMessagesIncludesSystemPrompt(t *testing.T) {
	s := newTestSession()
	s.AddUserMessage("hi")
	msgs := s.ChatMessages()
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[0].Content != "sys" {
		t.Errorf("messages = %+v", msgs)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	st := NewStore(t.TempDir())
	s := newTestSession()
	s.AddUserMessage("hello world")
	s.AddAssistantMessage("hi", &api.Usage{PromptTokens: 5, CompletionTokens: 2}, false)
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}

	loaded, err := st.Load(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Title != "hello world" || len(loaded.Messages) != 2 ||
		loaded.Pricing == nil || loaded.Pricing.Output != 2.0 {
		t.Errorf("round trip mismatch: %+v", loaded)
	}

	// Latest picks the most recently updated of two sessions.
	s2 := newTestSession()
	s2.AddUserMessage("newer")
	s2.UpdatedAt = time.Now().Add(time.Hour)
	if err := st.Save(s2); err != nil {
		t.Fatal(err)
	}
	latest, err := st.Latest()
	if err != nil {
		t.Fatal(err)
	}
	if latest.ID != s2.ID {
		t.Errorf("Latest = %s, want %s", latest.ID, s2.ID)
	}

	all, _ := st.List()
	if len(all) != 2 {
		t.Errorf("List len = %d", len(all))
	}
}

func TestExportMarkdown(t *testing.T) {
	s := newTestSession()
	s.AddUserMessage("question?")
	s.AddAssistantMessage("**answer**", &api.Usage{PromptTokens: 5, CompletionTokens: 2}, true)
	out := string(ExportMarkdown(s))
	for _, want := range []string{"model: org/model", "## System", "## User", "question?", "## Assistant", "**answer**", "*(interrupted)*"} {
		if !strings.Contains(out, want) {
			t.Errorf("export missing %q:\n%s", want, out)
		}
	}
}
