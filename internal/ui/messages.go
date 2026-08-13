package ui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/config"
	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/tools"
)

// --- async results ---

type modelsLoadedMsg struct{ models []api.Model }
type trendingLoadedMsg struct{ rank map[string]int }
type modelsErrMsg struct{ err error }

type streamStartedMsg struct {
	gen    int
	ch     <-chan api.StreamEvent
	cancel context.CancelFunc
}
type streamDeltaMsg struct {
	gen  int
	text string
}
type streamDoneMsg struct {
	gen       int
	usage     *api.Usage
	toolCalls []api.ToolCall
	err       error
}

type toolResult struct {
	callID  string
	name    string
	content string
}

type toolResultsMsg struct {
	gen     int
	results []toolResult
}

// permPromptMsg asks the app to open the permission overlay for tool calls
// that need filesystem grants; permDecidedMsg carries the outcome back.
type permPromptMsg struct {
	gen      int
	requests []permRequest
}
type permDecidedMsg struct {
	gen    int
	denied map[int]bool // indexes into the pending tool calls
}

type clipboardResultMsg struct{ err error }
type exportedMsg struct {
	path string
	err  error
}
type sessionSavedMsg struct{ err error }
type ctrlCTimeoutMsg struct{}

// --- mode/overlay switching (emitted by submodels, handled by App) ---

type openPickerMsg struct{}
type openSessionsMsg struct{}
type openSettingsMsg struct{}
type openTokenMsg struct{}

type tokenValidatedMsg struct {
	token string
	user  string
	err   error
}
type tokenAcceptedMsg struct {
	token string
	user  string
}
type toggleHelpMsg struct{}
type closeOverlayMsg struct{}
type newSessionMsg struct{}

type modelPickedMsg struct {
	model         string
	provider      string
	pricing       *api.Pricing
	ctxLen        int
	isFree        bool
	supportsTools bool
	acceptsImages bool
}

type sessionPickedMsg struct{ sess *session.Session }

type settingsAppliedMsg struct{ params session.GenParams }

// --- commands ---

func loadModelsCmd(client *api.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		models, err := client.ListModels(ctx)
		if err != nil {
			return modelsErrMsg{err}
		}
		return modelsLoadedMsg{models}
	}
}

func loadTrendingCmd(cacheDir string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rank, err := api.TrendingRank(ctx, cacheDir)
		if err != nil {
			return trendingLoadedMsg{rank: nil} // ordering is best-effort
		}
		return trendingLoadedMsg{rank: rank}
	}
}

func startStreamCmd(client *api.Client, req api.ChatRequest, gen int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan api.StreamEvent, 64)
		go client.StreamChat(ctx, req, ch)
		return streamStartedMsg{gen: gen, ch: ch, cancel: cancel}
	}
}

// pumpCmd forwards one stream event per Bubble Tea message; the receiver
// re-queues it after each delta so the UI loop never blocks on the network.
func pumpCmd(ch <-chan api.StreamEvent, gen int) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return streamDoneMsg{gen: gen}
		}
		if ev.Done {
			return streamDoneMsg{gen: gen, usage: ev.Usage, toolCalls: ev.ToolCalls, err: ev.Err}
		}
		return streamDeltaMsg{gen: gen, text: ev.Delta}
	}
}

// execToolsCmd runs the model's requested tool calls locally. Calls whose
// index is in denied are not executed; the model sees a denial instead.
// Failures are fed back to the model as tool output so it can recover.
func execToolsCmd(reg *tools.Registry, calls []api.ToolCall, denied map[int]bool, gen int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		results := make([]toolResult, 0, len(calls))
		for i, c := range calls {
			var out string
			if denied[i] {
				out = "error: the user denied permission for this operation"
			} else {
				var err error
				out, err = reg.Execute(ctx, c.Function.Name, []byte(c.Function.Arguments))
				if err != nil {
					out = "error: " + err.Error()
				}
			}
			results = append(results, toolResult{callID: c.ID, name: c.Function.Name, content: out})
		}
		return toolResultsMsg{gen: gen, results: results}
	}
}

// saveStateCmd persists the last-picked model so the next launch starts on it.
func saveStateCmd(model, provider string) tea.Cmd {
	return func() tea.Msg {
		_ = config.SaveState(config.State{LastModel: model, LastProvider: provider})
		return nil
	}
}

func saveCmd(store *session.Store, s *session.Session) tea.Cmd {
	return func() tea.Msg {
		return sessionSavedMsg{err: store.Save(s)}
	}
}

func copyCmd(text string) tea.Cmd {
	return func() tea.Msg {
		return clipboardResultMsg{err: copyToClipboard(text)}
	}
}

func exportCmd(s *session.Session) tea.Cmd {
	return func() tea.Msg {
		path, err := session.ExportToFile(s, "")
		return exportedMsg{path: path, err: err}
	}
}
