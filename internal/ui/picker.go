package ui

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/theme"
)

const noRank = 1 << 30

// --- list items ---

type modelItem struct {
	m        api.Model
	cheapest *api.Provider
	rank     int
}

func (i modelItem) FilterValue() string { return i.m.ID }

type providerItem struct{ p api.Provider }

func (i providerItem) FilterValue() string { return i.p.Name }

// --- delegates ---

type modelDelegate struct{ st *theme.Styles }

func (d modelDelegate) Height() int                         { return 2 }
func (d modelDelegate) Spacing() int                        { return 1 }
func (d modelDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d modelDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(modelItem)
	if !ok {
		return
	}
	selected := index == m.Index()

	title := it.m.ID
	if it.rank < noRank {
		title += d.st.Dim.Render(fmt.Sprintf("  trending #%d", it.rank+1))
	}
	info := describeModel(it)

	if selected {
		fmt.Fprintf(w, "%s\n%s",
			d.st.Accent.Render("▸ ")+d.st.Accent.Bold(true).Render(it.m.ID)+strings.TrimPrefix(title, it.m.ID),
			"    "+d.st.Text.Render(info))
	} else {
		fmt.Fprintf(w, "%s\n%s",
			"  "+d.st.Text.Render(it.m.ID)+strings.TrimPrefix(title, it.m.ID),
			"    "+d.st.Dim.Render(info))
	}
}

func describeModel(it modelItem) string {
	ps := it.m.LiveProviders()
	parts := []string{fmt.Sprintf("%d provider%s", len(ps), plural(len(ps)))}
	if c := it.cheapest; c != nil {
		switch {
		case c.IsFree:
			parts = append(parts, "free tier available")
		case c.Pricing != nil:
			parts = append(parts, fmt.Sprintf("from $%.2f in / $%.2f out per 1M",
				c.Pricing.Input, c.Pricing.Output))
		}
		if c.ContextLength > 0 {
			parts = append(parts, formatCtx(c.ContextLength))
		}
	}
	if it.m.AcceptsImages() {
		parts = append(parts, "🖼 vision")
	}
	return strings.Join(parts, " · ")
}

type providerDelegate struct{ st *theme.Styles }

func (d providerDelegate) Height() int                         { return 1 }
func (d providerDelegate) Spacing() int                        { return 0 }
func (d providerDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d providerDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(providerItem)
	if !ok {
		return
	}
	p := it.p

	price := "     —      "
	switch {
	case p.IsFree:
		price = "    free    "
	case p.Pricing != nil:
		price = fmt.Sprintf("$%.2f/$%.2f", p.Pricing.Input, p.Pricing.Output)
	}
	ctx := "        "
	if p.ContextLength > 0 {
		ctx = fmt.Sprintf("%8s", formatCtx(p.ContextLength))
	}
	lat := "          "
	if p.FirstTokenLatencyMS > 0 {
		lat = fmt.Sprintf("%6.0fms TTFT", p.FirstTokenLatencyMS)
	}
	tools := "       "
	if p.SupportsTools {
		tools = "✓ tools"
	}
	row := fmt.Sprintf("%-16s %-14s %s  %s  %s", p.Name, price, ctx, lat, tools)

	if index == m.Index() {
		fmt.Fprint(w, d.st.Accent.Render("▸ "+row))
	} else {
		fmt.Fprint(w, "  "+d.st.Text.Render(row))
	}
}

// --- model ---

const (
	stageModels = iota
	stageProviders
)

type pickerModel struct {
	st            *theme.Styles
	list          list.Model
	models        []api.Model
	rank          map[string]int
	stage         int
	cur           api.Model
	loading       bool
	err           string
	width, height int
}

func newPickerModel(st *theme.Styles) pickerModel {
	l := list.New(nil, modelDelegate{st}, 0, 0)
	l.Title = "Select a model"
	l.SetShowStatusBar(false)
	l.SetShowHelp(true)
	l.SetFilteringEnabled(true)
	l.Styles.Title = st.Title
	return pickerModel{st: st, list: l, loading: true}
}

func (m *pickerModel) setSize(w, h int) {
	m.width, m.height = w, h
	m.list.SetSize(w, h)
}

func (m *pickerModel) setModels(models []api.Model) {
	m.models = models
	m.loading = false
	m.err = ""
	m.sortAndFill()
}

func (m *pickerModel) setRank(rank map[string]int) {
	m.rank = rank
	if len(m.models) > 0 {
		m.sortAndFill()
	}
}

// sortAndFill orders models by Hub trending rank (ranked first), then by
// provider count, then alphabetically.
func (m *pickerModel) sortAndFill() {
	items := make([]list.Item, 0, len(m.models))
	rankOf := func(id string) int {
		if r, ok := m.rank[id]; ok {
			return r
		}
		return noRank
	}
	sorted := make([]api.Model, len(m.models))
	copy(sorted, m.models)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, rj := rankOf(sorted[i].ID), rankOf(sorted[j].ID)
		if ri != rj {
			return ri < rj
		}
		pi, pj := len(sorted[i].LiveProviders()), len(sorted[j].LiveProviders())
		if pi != pj {
			return pi > pj
		}
		return sorted[i].ID < sorted[j].ID
	})
	for _, mod := range sorted {
		items = append(items, modelItem{m: mod, cheapest: mod.CheapestProvider(), rank: rankOf(mod.ID)})
	}
	m.list.SetItems(items)
}

func (m *pickerModel) enterProviderStage(mod api.Model) {
	m.stage = stageProviders
	m.cur = mod
	m.list.Title = shortModel(mod.ID) + " — pick a provider (cheapest first)"
	m.list.SetDelegate(providerDelegate{m.st})
	items := []list.Item{}
	for _, p := range mod.LiveProviders() {
		items = append(items, providerItem{p})
	}
	m.list.ResetFilter()
	m.list.SetItems(items)
	m.list.Select(0) // cheapest preselected
}

func (m *pickerModel) exitProviderStage() {
	m.stage = stageModels
	m.list.Title = "Select a model"
	m.list.SetDelegate(modelDelegate{m.st})
	m.list.ResetFilter()
	m.sortAndFill()
}

func pickMsg(mod api.Model, p api.Provider) tea.Cmd {
	return func() tea.Msg {
		return modelPickedMsg{
			model:         mod.ID,
			provider:      p.Name,
			pricing:       p.Pricing,
			ctxLen:        p.ContextLength,
			isFree:        p.IsFree,
			supportsTools: p.SupportsTools,
			acceptsImages: mod.AcceptsImages(),
		}
	}
}

func (m pickerModel) Update(msg tea.Msg) (pickerModel, tea.Cmd) {
	switch msg := msg.(type) {
	case modelsLoadedMsg:
		m.setModels(msg.models)
		return m, nil
	case trendingLoadedMsg:
		m.setRank(msg.rank)
		return m, nil
	case modelsErrMsg:
		m.loading = false
		m.err = msg.err.Error()
		return m, nil

	case tea.KeyMsg:
		if m.list.FilterState() == list.Filtering {
			break // let the list's filter input consume keys, incl. esc/enter
		}
		switch msg.String() {
		case "enter":
			switch m.stage {
			case stageModels:
				if it, ok := m.list.SelectedItem().(modelItem); ok && it.cheapest != nil {
					return m, pickMsg(it.m, *it.cheapest)
				}
			case stageProviders:
				if it, ok := m.list.SelectedItem().(providerItem); ok {
					return m, pickMsg(m.cur, it.p)
				}
			}
			return m, nil
		case "right", "tab":
			if m.stage == stageModels {
				if it, ok := m.list.SelectedItem().(modelItem); ok {
					m.enterProviderStage(it.m)
				}
				return m, nil
			}
		case "left":
			if m.stage == stageProviders {
				m.exitProviderStage()
				return m, nil
			}
		case "esc":
			if m.list.FilterState() != list.Unfiltered {
				break // list clears its own filter
			}
			if m.stage == stageProviders {
				m.exitProviderStage()
				return m, nil
			}
			return m, func() tea.Msg { return closeOverlayMsg{} }
		}
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m pickerModel) View() string {
	if m.loading {
		return "\n  " + m.st.Dim.Render("loading models from Hugging Face…")
	}
	if m.err != "" {
		return "\n  " + m.st.Error.Render("could not load models: "+m.err) +
			"\n\n  " + m.st.Dim.Render("esc to go back")
	}
	hint := "  " + m.st.Dim.Render("enter: use cheapest provider · →/tab: choose provider · /: filter · esc: back")
	if m.stage == stageProviders {
		hint = "  " + m.st.Dim.Render("enter: select provider · ←/esc: back to models")
	}
	return m.list.View() + "\n" + hint
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func formatCtx(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.0fM ctx", float64(n)/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%.0fk ctx", float64(n)/1000)
	default:
		return fmt.Sprintf("%d ctx", n)
	}
}
