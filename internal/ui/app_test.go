package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/config"
	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/tools"
)

// drive feeds messages through the real Update loop, executing every
// returned command (including batches) until the queue drains. This
// exercises the same paths a live terminal session would, minus rendering.
func drive(t *testing.T, app *App, msgs ...tea.Msg) {
	t.Helper()
	queue := append([]tea.Msg{}, msgs...)
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 10000 {
			t.Fatal("update loop did not settle")
		}
		msg := queue[0]
		queue = queue[1:]
		var cmd tea.Cmd
		_, cmd = app.Update(msg)
		queue = append(queue, runCmd(cmd)...)
	}
}

func runCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	// Cursor blink messages self-perpetuate (each one schedules the next);
	// in this synchronous driver they'd loop forever, so drop them.
	if _, ok := msg.(cursor.BlinkMsg); ok {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, runCmd(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func typeKeys(s string) []tea.Msg {
	var out []tea.Msg
	for _, r := range s {
		out = append(out, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return out
}

func newTestApp(t *testing.T, srvURL string) *App {
	t.Helper()
	// Keep saveStateCmd and friends away from the real ~/.local/share.
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	client := api.NewClient("test-token").WithBaseURL(srvURL)
	store := session.NewStore(t.TempDir())
	cfg := config.Default()
	sess := session.New("test/model", "prov",
		&api.Pricing{Input: 1, Output: 2}, 128000, false,
		session.GenParams{Temperature: 0.7, MaxTokens: 100})
	app := NewApp(cfg, client, store, t.TempDir(), sess, false, false)
	staticCursors(app)
	return app
}

// staticCursors disables cursor blinking so the synchronous drive loop isn't
// stalled ~500ms per keystroke by blocking BlinkCmd commands.
func staticCursors(app *App) {
	app.chat.ta.Cursor.SetMode(cursor.CursorStatic)
	app.token.input.Cursor.SetMode(cursor.CursorStatic)
}

func TestChatEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"there!\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":4}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	app := newTestApp(t, srv.URL)
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	drive(t, app, typeKeys("hi there")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})

	s := app.chat.sess
	if len(s.Messages) != 2 {
		t.Fatalf("messages = %d, want 2 (user+assistant): %+v", len(s.Messages), s.Messages)
	}
	if s.Messages[1].Content != "Hello there!" {
		t.Errorf("assistant said %q", s.Messages[1].Content)
	}
	if u := s.Messages[1].Usage; u == nil || u.PromptTokens != 10 || u.Estimated {
		t.Errorf("usage = %+v", s.Messages[1].Usage)
	}
	// 10 * 1/1e6 + 4 * 2/1e6
	if want := 18e-6; s.Totals.CostUSD != want {
		t.Errorf("cost = %v, want %v", s.Totals.CostUSD, want)
	}
	if app.chat.streaming {
		t.Error("still streaming after done")
	}

	// The transcript view should include both sides of the exchange
	// (strip ANSI codes — glamour styles individual characters).
	view := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(app.View(), "")
	if !strings.Contains(view, "hi there") || !strings.Contains(view, "Hello there!") {
		t.Errorf("view missing conversation content:\n%s", view)
	}

	// Autosave: session must be on disk with both messages.
	loaded, err := app.store.Load(s.ID)
	if err != nil {
		t.Fatalf("session not saved: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Errorf("saved messages = %d", len(loaded.Messages))
	}
}

func TestInterruptDiscardsStaleStream(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	app := newTestApp(t, srv.URL)
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	drive(t, app, typeKeys("q")...)

	// Send, then manually pump only until the first delta arrives.
	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	queue := runCmd(cmd)
	for len(queue) > 0 {
		msg := queue[0]
		queue = queue[1:]
		if _, ok := msg.(streamDeltaMsg); ok {
			app.Update(msg)
			queue = nil
			break
		}
		_, c := app.Update(msg)
		queue = append(queue, runCmd(c)...)
	}
	if !app.chat.streaming || string(app.chat.pending) != "partial" {
		t.Fatalf("expected in-flight stream with partial text, got streaming=%v pending=%q",
			app.chat.streaming, app.chat.pending)
	}

	// Esc interrupts: partial text is kept, marked interrupted.
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc})
	s := app.chat.sess
	if app.chat.streaming {
		t.Error("still streaming after esc")
	}
	if len(s.Messages) != 2 || !s.Messages[1].Interrupted || s.Messages[1].Content != "partial" {
		t.Errorf("interrupted message not recorded: %+v", s.Messages)
	}

	// A stale done event from the old generation must be ignored.
	before := len(s.Messages)
	drive(t, app, streamDoneMsg{gen: app.chat.gen - 1, usage: &api.Usage{PromptTokens: 99}})
	if len(s.Messages) != before {
		t.Error("stale stream event mutated the session")
	}
}

func TestOverlaysAndSettings(t *testing.T) {
	app := newTestApp(t, "http://unused")
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})

	// Ctrl+P opens the picker; esc returns to chat.
	drive(t, app, tea.KeyMsg{Type: tea.KeyCtrlP})
	if app.mode != modePicker {
		t.Fatalf("mode = %v, want picker", app.mode)
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc})
	if app.mode != modeChat {
		t.Fatalf("esc did not return to chat")
	}

	// Feed the picker a model list and select the first one.
	models := []api.Model{{
		ID:           "org/picked",
		Architecture: api.Architecture{OutputModalities: []string{"text"}},
		Providers: []api.Provider{
			{Name: "spendy", Status: "live", Pricing: &api.Pricing{Input: 5, Output: 9}},
			{Name: "bargain", Status: "live", Pricing: &api.Pricing{Input: 0.1, Output: 0.2}, ContextLength: 4096},
		},
	}}
	drive(t, app, modelsLoadedMsg{models: models})
	drive(t, app, tea.KeyMsg{Type: tea.KeyCtrlP})
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	s := app.chat.sess
	if s.Model != "org/picked" || s.Provider != "bargain" || s.Pricing.Input != 0.1 {
		t.Errorf("picker chose %s:%s %+v, want org/picked:bargain", s.Model, s.Provider, s.Pricing)
	}
	if app.mode != modeChat {
		t.Error("not back in chat after pick")
	}

	// Settings: change temperature via the overlay.
	drive(t, app, tea.KeyMsg{Type: tea.KeyCtrlS})
	if app.mode != modeSettings {
		t.Fatalf("mode = %v, want settings", app.mode)
	}
	app.settings.inputs[fieldTemperature].SetValue("0.1")
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.chat.sess.Params.Temperature != 0.1 {
		t.Errorf("temperature = %v, want 0.1", app.chat.sess.Params.Temperature)
	}
}

func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	for _, msg := range runCmd(cmd) {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

func TestQuitKeys(t *testing.T) {
	// ctrl+q quits immediately from any mode.
	app := newTestApp(t, "http://unused")
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlQ})
	if !quits(cmd) {
		t.Error("ctrl+q did not quit from chat")
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyCtrlP})
	_, cmd = app.Update(tea.KeyMsg{Type: tea.KeyCtrlQ})
	if !quits(cmd) {
		t.Error("ctrl+q did not quit from picker")
	}

	// Double ctrl+c quits; note we deliberately do NOT execute the returned
	// tick command (it would sleep 1.5s and disarm).
	app2 := newTestApp(t, "http://unused")
	drive(t, app2, tea.WindowSizeMsg{Width: 80, Height: 24})
	_, first := app2.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quits(first) {
		t.Error("single ctrl+c must not quit")
	}
	_, second := app2.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !quits(second) {
		t.Error("double ctrl+c did not quit")
	}

	// ctrl+d quits on empty input.
	app3 := newTestApp(t, "http://unused")
	drive(t, app3, tea.WindowSizeMsg{Width: 80, Height: 24})
	_, cmd = app3.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	if !quits(cmd) {
		t.Error("ctrl+d did not quit on empty input")
	}

	// /quit slash command quits.
	app4 := newTestApp(t, "http://unused")
	drive(t, app4, tea.WindowSizeMsg{Width: 80, Height: 24})
	drive(t, app4, typeKeys("/quit")...)
	_, cmd = app4.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !quits(cmd) {
		t.Error("/quit did not quit")
	}
}

func TestTokenSetupFlow(t *testing.T) {
	whoami := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer hf_good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"name":"mitch"}`)
	}))
	defer whoami.Close()
	oldURL := api.WhoamiURL
	api.WhoamiURL = whoami.URL
	defer func() { api.WhoamiURL = oldURL }()

	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)

	client := api.NewClient("")
	store := session.NewStore(t.TempDir())
	sess := session.New("test/model", "cheapest", nil, 0, false, session.GenParams{})
	app := NewApp(config.Default(), client, store, t.TempDir(), sess, false, true)
	staticCursors(app)
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})

	if app.mode != modeToken {
		t.Fatalf("mode = %v, want token screen on first run", app.mode)
	}

	// A bad token is rejected and we stay on the screen.
	drive(t, app, typeKeys("hf_bad")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.mode != modeToken || app.token.err == "" {
		t.Fatalf("bad token: mode=%v err=%q", app.mode, app.token.err)
	}

	// Clear and enter the good token: validated, saved, into chat.
	app.token.input.Reset()
	drive(t, app, typeKeys("hf_good")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.mode != modeChat {
		t.Fatalf("mode = %v, want chat after valid token (err=%q)", app.mode, app.token.err)
	}
	saved, err := os.ReadFile(config.TokenFilePath())
	if err != nil {
		t.Fatalf("token file not written: %v", err)
	}
	if strings.TrimSpace(string(saved)) != "hf_good" {
		t.Errorf("saved token = %q", saved)
	}
	if config.ResolveToken("") != "hf_good" {
		t.Error("ResolveToken does not find the saved token")
	}
}

type fakeSearchTool struct{ gotArgs []string }

func (f *fakeSearchTool) Spec() api.ToolSpec {
	return api.ToolSpec{Type: "function", Function: api.ToolFunction{
		Name: "web_search", Description: "fake",
		Parameters: map[string]any{"type": "object"},
	}}
}

func (f *fakeSearchTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	f.gotArgs = append(f.gotArgs, string(args))
	return "SEARCH RESULT: microchat is a TUI", nil
}

func TestToolLoopEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if !strings.Contains(string(body), `"role":"tool"`) {
			// Round 1: the model asks for a search.
			if !strings.Contains(string(body), `"tools"`) {
				t.Error("first request did not declare tools")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"web_search","arguments":"{\"query\":\"microchat\"}"}}]}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// Round 2: tool result present → final answer.
		if !strings.Contains(string(body), "SEARCH RESULT: microchat is a TUI") {
			t.Error("second request missing tool result content")
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"It is a TUI chat app."}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":8}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	app := newTestApp(t, srv.URL)
	fake := &fakeSearchTool{}
	app.chat.tools = tools.NewRegistry(fake)
	app.chat.sess.SupportsTools = true

	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	drive(t, app, typeKeys("what is microchat?")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})

	s := app.chat.sess
	if len(s.Messages) != 4 {
		t.Fatalf("messages = %d, want 4 (user, assistant+calls, tool, assistant): %+v",
			len(s.Messages), s.Messages)
	}
	if len(s.Messages[1].ToolCalls) != 1 || s.Messages[1].ToolCalls[0].Function.Name != "web_search" {
		t.Errorf("tool-call turn = %+v", s.Messages[1])
	}
	if s.Messages[2].Role != "tool" || s.Messages[2].ToolCallID != "c1" {
		t.Errorf("tool result turn = %+v", s.Messages[2])
	}
	if s.Messages[3].Content != "It is a TUI chat app." {
		t.Errorf("final answer = %q", s.Messages[3].Content)
	}
	if len(fake.gotArgs) != 1 || !strings.Contains(fake.gotArgs[0], "microchat") {
		t.Errorf("tool args = %v", fake.gotArgs)
	}
	// Both rounds' usage must accumulate: 10+30 prompt, 5+8 completion.
	if s.Totals.PromptTokens != 40 || s.Totals.CompletionTokens != 13 {
		t.Errorf("totals = %+v", s.Totals)
	}
	if app.chat.streaming {
		t.Error("still streaming after tool loop finished")
	}

	view := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(app.View(), "")
	if !strings.Contains(view, "⚙ web_search") || !strings.Contains(view, "It is a TUI chat app.") {
		t.Errorf("view missing tool activity or answer:\n%s", view)
	}
}

func TestToolsNotSentWhenUnsupported(t *testing.T) {
	sawTools := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"tools"`) {
			sawTools = true
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	app := newTestApp(t, srv.URL) // SupportsTools defaults to false
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	drive(t, app, typeKeys("hi")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if sawTools {
		t.Error("tools were sent to a provider that does not support them")
	}
}

func TestSlashCommandMenu(t *testing.T) {
	app := newTestApp(t, "http://unused")
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})

	// Typing "/t" narrows the menu to /tools and /token.
	drive(t, app, typeKeys("/t")...)
	got := app.chat.slashMatches
	if len(got) != 2 || got[0].name != "/tools" || got[1].name != "/token" {
		t.Fatalf("matches for /t = %+v", got)
	}
	// Menu appears in the rendered view with the selection marker.
	view := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(app.View(), "")
	if !strings.Contains(view, "▸ /tools") || !strings.Contains(view, "/token") {
		t.Errorf("menu not rendered:\n%s", view)
	}

	// ↓ selects /token; tab completes it into the input.
	drive(t, app, tea.KeyMsg{Type: tea.KeyDown})
	drive(t, app, tea.KeyMsg{Type: tea.KeyTab})
	if got := app.chat.ta.Value(); got != "/token" {
		t.Errorf("tab completed to %q, want /token", got)
	}

	// Non-command input shows no menu.
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc}) // clear
	drive(t, app, typeKeys("hello")...)
	if len(app.chat.slashMatches) != 0 {
		t.Errorf("menu open for non-command input: %+v", app.chat.slashMatches)
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc})

	// Enter runs the *selected* command even when partially typed:
	// "/cl" + enter must execute /clear (new session).
	app.chat.sess.AddUserMessage("old message")
	oldID := app.chat.sess.ID
	drive(t, app, typeKeys("/cl")...)
	if len(app.chat.slashMatches) != 1 || app.chat.slashMatches[0].name != "/clear" {
		t.Fatalf("matches for /cl = %+v", app.chat.slashMatches)
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.chat.sess.ID == oldID || len(app.chat.sess.Messages) != 0 {
		t.Errorf("/clear via menu did not start a new session")
	}
	if len(app.chat.slashMatches) != 0 {
		t.Errorf("menu still open after running command")
	}
}

func TestUndoAndHistoryRecall(t *testing.T) {
	app := newTestApp(t, "http://unused")
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})

	drive(t, app, typeKeys("hello")...)
	if got := app.chat.ta.Value(); got != "hello" {
		t.Fatalf("input = %q", got)
	}
	// Esc clears; ctrl+z brings it back.
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc})
	if app.chat.ta.Value() != "" {
		t.Fatal("esc did not clear input")
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyCtrlZ})
	if got := app.chat.ta.Value(); got != "hello" {
		t.Errorf("undo restored %q, want hello", got)
	}

	// History recall: with prior user messages and empty input, ↑ recalls.
	app.chat.sess.AddUserMessage("first question")
	app.chat.sess.AddUserMessage("second question")
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc}) // clear "hello"
	drive(t, app, tea.KeyMsg{Type: tea.KeyUp})
	if got := app.chat.ta.Value(); got != "second question" {
		t.Errorf("recall = %q, want second question", got)
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyUp})
	if got := app.chat.ta.Value(); got != "first question" {
		t.Errorf("recall = %q, want first question", got)
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyDown})
	drive(t, app, tea.KeyMsg{Type: tea.KeyDown})
	if got := app.chat.ta.Value(); got != "" {
		t.Errorf("down past newest should clear, got %q", got)
	}
}

func TestModelPickSavesState(t *testing.T) {
	app := newTestApp(t, "http://unused")
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	models := []api.Model{{
		ID:           "org/vision-model",
		Architecture: api.Architecture{InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"}},
		Providers:    []api.Provider{{Name: "cheap", Status: "live", Pricing: &api.Pricing{Input: 0.1, Output: 0.2}}},
	}}
	drive(t, app, modelsLoadedMsg{models: models})
	drive(t, app, tea.KeyMsg{Type: tea.KeyCtrlP})
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})

	st := config.LoadState()
	if st.LastModel != "org/vision-model" || st.LastProvider != "cheap" {
		t.Errorf("state = %+v, want org/vision-model:cheap", st)
	}
	// The pick also flags the session as vision-capable.
	if !app.chat.sess.AcceptsImages {
		t.Error("AcceptsImages not set from picked model")
	}
}

func TestImageAttachFlow(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"A nice photo."}}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	img := filepath.Join(t.TempDir(), "cat photo.png")
	if err := os.WriteFile(img, []byte("\x89PNG fake image bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := newTestApp(t, srv.URL)
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})

	// Attaching on a text-only model is refused.
	drive(t, app, typeKeys("/attach "+img)...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if len(app.chat.attachments) != 0 {
		t.Fatal("attachment staged on a non-vision model")
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc}) // clear the leftover input

	// On a vision model it stages, renders as a chip, and sends as image_url.
	app.chat.sess.AcceptsImages = true
	drive(t, app, typeKeys("/attach "+img)...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if len(app.chat.attachments) != 1 || app.chat.attachments[0].Name != "cat photo.png" {
		t.Fatalf("attachments = %+v (notice=%q)", app.chat.attachments, app.chat.notice)
	}
	view := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(app.View(), "")
	if !strings.Contains(view, "📎 cat photo.png") {
		t.Errorf("staged attachment not shown:\n%s", view)
	}

	drive(t, app, typeKeys("what is this?")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(gotBody, `"image_url"`) ||
		!strings.Contains(gotBody, "data:image/png;base64,") ||
		!strings.Contains(gotBody, `"text":"what is this?"`) {
		t.Errorf("request body missing multimodal parts:\n%s", gotBody)
	}
	if len(app.chat.attachments) != 0 {
		t.Error("attachments not cleared after send")
	}
	s := app.chat.sess
	if len(s.Messages) != 2 || len(s.Messages[0].Images) != 1 {
		t.Fatalf("messages = %+v", s.Messages)
	}
	// Attachment survives the session round-trip for resume.
	loaded, err := app.store.Load(s.ID)
	if err != nil || len(loaded.Messages[0].Images) != 1 ||
		!strings.HasPrefix(loaded.Messages[0].Images[0].DataURI, "data:image/png;base64,") {
		t.Errorf("attachment not persisted: %v %+v", err, loaded.Messages[0].Images)
	}

	// esc with empty input clears staged attachments.
	drive(t, app, typeKeys("/attach "+img)...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if len(app.chat.attachments) != 1 {
		t.Fatal("second attach failed")
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc})
	if len(app.chat.attachments) != 0 {
		t.Error("esc did not clear attachments")
	}
}

// fsToolServer scripts a conversation where the model reads files: odd
// requests ask for a read_file call, even requests return an answer echoing
// whether the tool succeeded.
func fsPermApp(t *testing.T, paths []string, onBody func(n int, body string)) *App {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n++
		if onBody != nil {
			onBody(n, string(body))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if n%2 == 1 { // request a read of the next path
			path := paths[(n-1)/2]
			args := fmt.Sprintf(`{\"path\":\"%s\"}`, path)
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c%d","function":{"name":"read_file","arguments":"%s"}}]}}]}`+"\n\n", n, args)
		} else {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"done"}}]}`+"\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	app := newTestApp(t, srv.URL)
	app.chat.sess.SupportsTools = true
	drive(t, app, tea.WindowSizeMsg{Width: 80, Height: 24})
	return app
}

func TestFSPermissionAllowFlow(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(dir, "b.txt")
	os.WriteFile(fileA, []byte("SECRET-A"), 0o644)
	os.WriteFile(fileB, []byte("SECRET-B"), 0o644)

	var bodies []string
	app := fsPermApp(t, []string{fileA, fileB}, func(n int, body string) {
		bodies = append(bodies, body)
	})

	// First read: the permission overlay must open before anything executes.
	drive(t, app, typeKeys("read a")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.mode != modePerm {
		t.Fatalf("mode = %v, want perm overlay", app.mode)
	}
	view := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(app.View(), "")
	if !strings.Contains(view, "permission request") || !strings.Contains(view, "a.txt") {
		t.Errorf("overlay missing request details:\n%s", view)
	}

	// "a" = allow the whole directory for this session → executes, finishes.
	drive(t, app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if app.mode != modeChat || app.chat.streaming {
		t.Fatalf("after allow: mode=%v streaming=%v", app.mode, app.chat.streaming)
	}
	if !strings.Contains(bodies[1], "SECRET-A") {
		t.Errorf("tool result not sent to model:\n%s", bodies[1])
	}

	// Second read in the same directory: covered by the grant, no prompt.
	drive(t, app, typeKeys("read b")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.mode != modeChat {
		t.Fatalf("dir grant did not cover second file; mode=%v", app.mode)
	}
	if len(bodies) != 4 || !strings.Contains(bodies[3], "SECRET-B") {
		t.Errorf("second read did not execute: %d bodies", len(bodies))
	}
}

func TestFSPermissionDeny(t *testing.T) {
	file := filepath.Join(t.TempDir(), "private.txt")
	os.WriteFile(file, []byte("TOP-SECRET"), 0o644)

	var bodies []string
	app := fsPermApp(t, []string{file}, func(n int, body string) {
		bodies = append(bodies, body)
	})

	drive(t, app, typeKeys("read it")...)
	drive(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if app.mode != modePerm {
		t.Fatalf("mode = %v, want perm overlay", app.mode)
	}
	drive(t, app, tea.KeyMsg{Type: tea.KeyEsc}) // esc = deny
	if app.mode != modeChat || app.chat.streaming {
		t.Fatalf("after deny: mode=%v streaming=%v", app.mode, app.chat.streaming)
	}
	if strings.Contains(bodies[1], "TOP-SECRET") {
		t.Error("denied file content was sent to the model")
	}
	if !strings.Contains(bodies[1], "denied permission") {
		t.Errorf("model was not told about the denial:\n%s", bodies[1])
	}
}
