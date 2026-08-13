package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/theme"
)

func formatTokens(n int) string {
	if n >= 10000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}

// renderStatusBar builds the single styled line between transcript and input:
//
//	model:provider │ ▲in ▼out tok · $cost session │ last: n tok · $cost │ n% ctx
//
// During streaming the right side shows the spinner and elapsed time; a
// transient notice (copied / exported / error) overrides the right side.
func renderStatusBar(st *theme.Styles, width int, sess *session.Session,
	streaming bool, spin string, started time.Time,
	runningTool string, toolsActive bool, notice string, noticeErr bool) string {

	sep := st.StatusBar.Render(" │ ")

	left := st.StatusAccent.Render(" "+shortModel(sess.Model)) +
		st.StatusBar.Render(":"+sess.Provider)
	if toolsActive {
		left += st.StatusBar.Render(" ⚒")
	}

	mid := st.StatusBar.Render(fmt.Sprintf("▲%s ▼%s tok · %s session",
		formatTokens(sess.Totals.PromptTokens),
		formatTokens(sess.Totals.CompletionTokens),
		session.FormatCost(sess.Totals.CostUSD, sess.Totals.Estimated, sess.IsFree)))

	var right string
	switch {
	case notice != "":
		s := st.StatusBar
		if noticeErr {
			s = s.Foreground(lipgloss.Color(st.Theme.Error))
		}
		right = s.Render(notice)
	case runningTool != "":
		right = st.StatusBar.Render(spin + "running " + runningTool + " · esc to interrupt")
	case streaming:
		right = st.StatusBar.Render(fmt.Sprintf("%s streaming %.1fs · esc to interrupt",
			spin, time.Since(started).Seconds()))
	default:
		if u := lastUsage(sess); u != nil {
			last := fmt.Sprintf("last: %s tok · %s",
				formatTokens(u.PromptTokens+u.CompletionTokens),
				session.FormatCost(lastCost(sess), u.Estimated, sess.IsFree))
			if sess.CtxLen > 0 {
				pct := 100 * (u.PromptTokens + u.CompletionTokens) / sess.CtxLen
				last += fmt.Sprintf(" · %d%% ctx", pct)
			}
			right = st.StatusBar.Render(last)
		} else {
			right = st.StatusBar.Render("? for help")
		}
	}

	bar := left + sep + mid + sep + right
	if pad := width - lipgloss.Width(bar); pad > 0 {
		bar += st.StatusBar.Render(strings.Repeat(" ", pad))
	}
	return bar
}

func shortModel(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

func lastUsage(s *session.Session) *session.Usage {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == "assistant" && s.Messages[i].Usage != nil {
			return s.Messages[i].Usage
		}
	}
	return nil
}

func lastCost(s *session.Session) float64 {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == "assistant" {
			return s.Messages[i].CostUSD
		}
	}
	return 0
}
