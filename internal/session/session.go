// Package session holds conversation state, cost accounting, and on-disk
// persistence for microchat.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/M-McCallum/microchat/internal/api"
)

type GenParams struct {
	Temperature  float64 `json:"temperature"`
	MaxTokens    int     `json:"max_tokens"`
	SystemPrompt string  `json:"system_prompt,omitempty"`
}

type Usage struct {
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	Estimated        bool `json:"estimated,omitempty"`
}

// Attachment is an image sent with a user message, stored as a data URI so
// resumed sessions can replay it even if the source file moved.
type Attachment struct {
	Name    string `json:"name"`
	DataURI string `json:"data_uri"`
}

type Message struct {
	Role        string         `json:"role"` // "user" | "assistant" | "tool"
	Content     string         `json:"content"`
	Images      []Attachment   `json:"images,omitempty"` // user
	Interrupted bool           `json:"interrupted,omitempty"`
	Usage       *Usage         `json:"usage,omitempty"`
	CostUSD     float64        `json:"cost_usd,omitempty"`
	ToolCalls   []api.ToolCall `json:"tool_calls,omitempty"`   // assistant
	ToolCallID  string         `json:"tool_call_id,omitempty"` // tool
	ToolName    string         `json:"tool_name,omitempty"`    // tool
	Time        time.Time      `json:"time"`
}

type Totals struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	Estimated        bool    `json:"estimated,omitempty"`
}

type Session struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Model         string       `json:"model"`
	Provider      string       `json:"provider"` // concrete provider, or "cheapest"
	Pricing       *api.Pricing `json:"pricing,omitempty"`
	CtxLen        int          `json:"context_length,omitempty"`
	IsFree        bool         `json:"is_free,omitempty"`
	SupportsTools bool         `json:"supports_tools,omitempty"`
	AcceptsImages bool         `json:"accepts_images,omitempty"` // vision model
	ToolsDisabled bool         `json:"tools_disabled,omitempty"` // per-session /tools toggle

	Params   GenParams `json:"params"`
	Messages []Message `json:"messages"`
	Totals   Totals    `json:"totals"`
}

func New(model, provider string, pricing *api.Pricing, ctxLen int, isFree bool, params GenParams) *Session {
	now := time.Now()
	return &Session{
		ID:        newID(now),
		CreatedAt: now,
		UpdatedAt: now,
		Model:     model,
		Provider:  provider,
		Pricing:   pricing,
		CtxLen:    ctxLen,
		IsFree:    isFree,
		Params:    params,
	}
}

// newID is time-sortable: timestamp plus random suffix.
func newID(t time.Time) string {
	suf := make([]byte, 3)
	_, _ = rand.Read(suf)
	return t.Format("20060102T150405") + "-" + hex.EncodeToString(suf)
}

// ModelRef is the model field sent to the router: "org/model:provider".
func (s *Session) ModelRef() string {
	if s.Provider == "" {
		return s.Model
	}
	return s.Model + ":" + s.Provider
}

func (s *Session) AddUserMessage(content string, images ...Attachment) {
	if s.Title == "" {
		s.Title = makeTitle(content)
	}
	s.Messages = append(s.Messages, Message{Role: "user", Content: content, Images: images, Time: time.Now()})
	s.UpdatedAt = time.Now()
}

// AddAssistantMessage records a completed (or interrupted) response. When the
// provider returned no usage, tokens are estimated at ~4 chars/token; prompt
// size is estimated from the full request text.
func (s *Session) AddAssistantMessage(content string, usage *api.Usage, interrupted bool) {
	s.addAssistant(content, usage, interrupted, nil)
}

// AddAssistantToolCalls records an intermediate assistant turn that requested
// tool invocations (its usage/cost is tracked like any other turn).
func (s *Session) AddAssistantToolCalls(content string, calls []api.ToolCall, usage *api.Usage) {
	s.addAssistant(content, usage, false, calls)
}

// AddToolResult records the local execution result of one tool call.
func (s *Session) AddToolResult(callID, name, content string) {
	s.Messages = append(s.Messages, Message{
		Role: "tool", Content: content,
		ToolCallID: callID, ToolName: name, Time: time.Now(),
	})
	s.UpdatedAt = time.Now()
}

func (s *Session) addAssistant(content string, usage *api.Usage, interrupted bool, calls []api.ToolCall) {
	u := Usage{}
	if usage != nil {
		u.PromptTokens = usage.PromptTokens
		u.CompletionTokens = usage.CompletionTokens
	} else {
		u.Estimated = true
		u.CompletionTokens = EstimateTokens(content)
		var promptChars int
		promptChars += len(s.Params.SystemPrompt)
		for _, m := range s.Messages {
			promptChars += len(m.Content)
		}
		u.PromptTokens = int(math.Ceil(float64(promptChars) / 4))
	}
	cost := s.Cost(u)
	s.Messages = append(s.Messages, Message{
		Role: "assistant", Content: content, Interrupted: interrupted,
		Usage: &u, CostUSD: cost, ToolCalls: calls, Time: time.Now(),
	})
	s.Totals.PromptTokens += u.PromptTokens
	s.Totals.CompletionTokens += u.CompletionTokens
	s.Totals.CostUSD += cost
	if u.Estimated {
		s.Totals.Estimated = true
	}
	s.UpdatedAt = time.Now()
}

// Cost computes USD cost of one exchange from the session's pinned pricing.
func (s *Session) Cost(u Usage) float64 {
	if s.Pricing == nil || s.IsFree {
		return 0
	}
	return float64(u.PromptTokens)*s.Pricing.Input/1e6 +
		float64(u.CompletionTokens)*s.Pricing.Output/1e6
}

// LastAssistant returns the most recent assistant message content, or "".
func (s *Session) LastAssistant() string {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == "assistant" {
			return s.Messages[i].Content
		}
	}
	return ""
}

// ChatMessages builds the API message list, including the system prompt and
// any tool-call/tool-result exchanges.
func (s *Session) ChatMessages() []api.ChatMessage {
	var out []api.ChatMessage
	if strings.TrimSpace(s.Params.SystemPrompt) != "" {
		out = append(out, api.ChatMessage{Role: "system", Content: s.Params.SystemPrompt})
	}
	for _, m := range s.Messages {
		var imgs []string
		for _, a := range m.Images {
			imgs = append(imgs, a.DataURI)
		}
		out = append(out, api.ChatMessage{
			Role: m.Role, Content: m.Content, Images: imgs,
			ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID,
		})
	}
	return out
}

// EstimateTokens is the rough fallback when a provider omits usage.
func EstimateTokens(text string) int {
	return int(math.Ceil(float64(len(text)) / 4))
}

func makeTitle(content string) string {
	t := strings.Join(strings.Fields(content), " ")
	if len(t) > 60 {
		t = t[:60] + "…"
	}
	return t
}

// FormatCost renders a cost for display, with "~" when estimated.
func FormatCost(usd float64, estimated, free bool) string {
	if free {
		return "$0.00 (free)"
	}
	prefix := ""
	if estimated {
		prefix = "~"
	}
	switch {
	case usd >= 0.1:
		return fmt.Sprintf("%s$%.2f", prefix, usd)
	default:
		return fmt.Sprintf("%s$%.4f", prefix, usd)
	}
}
