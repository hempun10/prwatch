package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
	selBlue = "\x1b[1;37;44m" // selected line in the focused panel
	emptyBg = "\x1b[37;100m"  // unused part of the quota meter
)

var icons = map[string]string{"pass": green + "✓" + reset, "fail": red + "✗" + reset, "pending": yellow + "●" + reset}

var prompts = map[string]string{
	"a": "Watch (repo, repo#12, owner/repo or URL): ",
	"b": "Org (name or URL; empty clears): ",
}

// View lays out lazygit-style panels: Watching and Log on the left, Pull requests and
// Details on the right, a key bar at the bottom.
func (m *model) View() string {
	if m.width < 60 || m.height < 12 {
		return "prwatch needs a terminal of at least 60×12"
	}
	h := m.height - 1 // key bar
	lw := min(44, m.width/3)
	rw := m.width - lw
	wh, ph := h-h/3, h/2 // Watching / Pull requests heights; Log and Details get the rest

	wlines, wsel := m.watchingLines()
	vis := m.visibleRows()
	plines, psel := m.prLines(vis)

	left := append(panel(m.watchingTitle(), wlines, wsel, lw, wh, m.watching),
		panel("Log", m.logLines(h-wh-2), -1, lw, h-wh, false)...)
	right := append(panel(m.prTitle(len(vis)), plines, psel, rw, ph, !m.watching),
		panel("Details", m.details(vis), -1, rw, h-ph, false)...)

	var b strings.Builder
	for i := range left {
		b.WriteString(left[i] + right[i] + "\n")
	}
	b.WriteString(m.keyBar())
	return b.String()
}

// item is a line of the Watching panel.
type item struct {
	label  string
	filter filter // what Enter applies
	target string // the watch-list entry d removes; "" for headers
}

// watchItems is the Watching panel: All projects, then each org followed by its repos and PRs, sorted.
func (m *model) watchItems() []item {
	count := func(f filter) int {
		n := 0
		for _, r := range m.rows {
			if f.matches(r) {
				n++
			}
		}
		return n
	}
	label := func(name string, f filter) string {
		return fmt.Sprintf("%s %s(%d)%s", name, dim, count(f), reset)
	}

	targets := slices.Clone(m.targets)
	slices.SortFunc(targets, func(a, b string) int {
		return cmp.Or(strings.Compare(owner(a), owner(b)), strings.Compare(a, b))
	})
	items := []item{{label: label("All projects", filter{})}}
	for i, t := range targets {
		org := owner(t)
		if i == 0 || owner(targets[i-1]) != org {
			f := filter{org: org}
			items = append(items, item{label: label(bold+org+reset, f), filter: f})
		}
		f := filter{target: t}
		items = append(items, item{label: label("  "+strings.TrimPrefix(t, org+"/"), f), filter: f, target: t})
	}
	return items
}

func (m *model) watchingTitle() string {
	if m.base == "" {
		return "Watching"
	}
	return "Watching · " + m.base
}

func (m *model) watchingLines() (lines []string, sel int) {
	items := m.watchItems()
	sel = min(m.tcursor, len(items)-1)
	for i, it := range items {
		switch {
		case it.filter == m.filter:
			it.label += green + " ●" + reset
		case i == sel && m.watching:
			it.label += " ⏎ filter"
		}
		lines = append(lines, it.label)
	}
	if len(m.targets) == 0 {
		lines = append(lines, "", dim+"nothing yet: press a"+reset)
	}
	return lines, sel
}

func (m *model) prTitle(n int) string {
	if m.filter == (filter{}) {
		return fmt.Sprintf("Pull requests (%d)", n)
	}
	return fmt.Sprintf("Pull requests · %s (%d) · esc shows all", m.short(cmp.Or(m.filter.target, m.filter.org)), n)
}

// prLines lists vis under a heading per repo; sel is the line of the selected PR, or -1.
func (m *model) prLines(vis []row) (lines []string, sel int) {
	switch {
	case len(vis) > 0:
	case m.fetchedAt.IsZero():
		return []string{dim + "loading…" + reset}, -1
	case m.filter != (filter{}):
		return []string{dim + "no open PRs here (esc shows all)" + reset}, -1
	case len(m.targets) > 0:
		return []string{dim + "no open PRs" + reset}, -1
	default:
		return []string{dim + "press b to set your org, then a to add a repo or PR" + reset}, -1
	}

	perRepo := map[string]int{}
	for _, r := range vis {
		perRepo[repoOf(r.key)]++
	}
	sel = -1
	for i, r := range vis {
		repo := repoOf(r.key)
		if i == 0 || repoOf(vis[i-1].key) != repo {
			lines = append(lines, fmt.Sprintf("%s%s%s %s(%d)%s", bold, m.short(repo), reset, dim, perRepo[repo], reset))
		}
		if i == m.cursor {
			sel = len(lines)
		}
		var tag string
		switch {
		case r.State != "OPEN":
			tag = dim + "[" + strings.ToLower(r.State) + "] " + reset
		case m.queue[r.key]:
			tag = yellow + "[queued] " + reset
		}
		if r.State == "OPEN" && r.MergeStateStatus == "BEHIND" {
			tag += magenta + "[behind] " + reset
		}
		lines = append(lines, fmt.Sprintf("  %s %s#%d%s %s%s", icons[ci(r.StatusCheckRollup)], cyan, r.Number, reset, tag, r.Title))
	}
	return lines, sel
}

// logLines is the last n events, with this poll's errors at the end so they stay on screen.
func (m *model) logLines(n int) []string {
	var lines []string
	for _, e := range m.events {
		lines = append(lines, dim+e+reset)
	}
	for _, p := range m.problems {
		lines = append(lines, red+p+reset)
	}
	return lines[max(0, len(lines)-n):]
}

func (m *model) details(vis []row) []string {
	if m.watching {
		return []string{dim + "Press enter to show only the selected project's PRs." + reset}
	}
	if m.cursor >= len(vis) {
		return []string{dim + "select a PR to see its checks" + reset}
	}
	r := vis[m.cursor]
	status := ci(r.StatusCheckRollup)
	review := cmp.Or(r.ReviewDecision, "none")
	lines := []string{
		bold + r.Title + reset,
		cyan + m.short(r.key) + reset + dim + " by " + r.Author.Login + " · " + r.HeadRefName + " → " + r.BaseRefName + reset,
		fmt.Sprintf("CI %s %s · state %s · merge %s · review %s", icons[status], status, r.State, r.MergeStateStatus, review),
	}
	if m.queue[r.key] {
		msg := "queued: merges once CI is green and merge state is CLEAN"
		if r.MergeStateStatus == "BLOCKED" {
			msg += " (blocked: needs an approval or a required check)"
		}
		lines = append(lines, yellow+msg+reset)
	}
	if r.MergeStateStatus == "BEHIND" {
		lines = append(lines, magenta+"branch is behind "+r.BaseRefName+": press u to update it"+reset)
	}
	lines = append(lines, dim+r.URL+reset, "")
	for _, c := range r.StatusCheckRollup {
		lines = append(lines, icons[checkStatus(c)]+" "+cmp.Or(c.Name, c.Context))
	}
	if len(r.StatusCheckRollup) == 0 {
		lines = append(lines, dim+"no checks yet"+reset)
	}
	return lines
}

// keyBar is the bottom line: the prompt being typed, or the keys for the focused panel,
// with the gh API quota and last update on the right.
func (m *model) keyBar() string {
	var left, right string
	switch {
	case m.prompt != "":
		left = bold + prompts[m.prompt] + reset + m.input + "█"
		right = dim + "enter ok · esc cancel" + reset
	case m.watching:
		left = keys("↑↓", "move", "⏎", "filter PRs", "←→", "panels", "a", "add", "d", "remove", "b", "org", "r", "refresh", "q", "quit")
	case m.filter != (filter{}):
		left = keys("↑↓", "move", "←→", "panels", "m", "merge when green", "u", "update branch", "o", "open", "esc", "show all", "a", "add", "r", "refresh", "q", "quit")
	default:
		left = keys("↑↓", "move", "←→", "panels", "m", "merge when green", "u", "update branch", "o", "open", "a", "add", "b", "org", "r", "refresh", "q", "quit")
	}
	if right == "" {
		right = m.syncStatus()
	}
	room := m.width - ansi.StringWidth(right) - 2
	if room < 20 { // too narrow for both: keys win
		return ansi.Truncate(left, m.width, "…")
	}
	left = ansi.Truncate(left, room, "…")
	return left + strings.Repeat(" ", m.width-ansi.StringWidth(left)-ansi.StringWidth(right)) + right
}

func (m *model) syncStatus() string {
	status := dim + m.fetchedAt.Format("15:04:05") + reset
	if m.loading {
		status = dim + "refreshing…" + reset
	}
	if m.rate.limit == 0 {
		return status
	}
	width := 14
	if m.width >= 100 {
		width = 20
	}
	quota := dim + "API " + reset + quotaBar(m.rate, width)
	if m.rate.remaining < m.rate.limit/10 { // running low: say when it comes back
		quota += red + " resets " + m.rate.reset.Format("15:04") + reset
	}
	return quota + dim + " · " + reset + status
}

// quotaBar draws the API quota as a meter width cells wide: the used share filled in a color
// that goes green, yellow, then red as the quota runs out, the rest empty, with the numbers on top.
func quotaBar(r rate, width int) string {
	used := r.limit - r.remaining
	fill := min(width, used*width/r.limit)
	if used > 0 {
		fill = max(fill, 1)
	}
	color := "\x1b[30;42m"
	switch {
	case r.remaining < r.limit/10:
		color = "\x1b[30;41m"
	case r.remaining < r.limit/2:
		color = "\x1b[30;43m"
	}
	text := []rune(ansi.Truncate(fmt.Sprintf("%d/%d used", used, r.limit), width, ""))
	pad := (width - len(text)) / 2
	cells := []rune(strings.Repeat(" ", pad) + string(text) + strings.Repeat(" ", width-pad-len(text)))
	return color + string(cells[:fill]) + emptyBg + string(cells[fill:]) + reset
}

func keys(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, cyan+pairs[i]+reset+" "+pairs[i+1])
	}
	return strings.Join(parts, "  ")
}

// short drops the base org from a key or target.
func (m *model) short(s string) string {
	if m.base == "" {
		return s
	}
	return strings.TrimPrefix(s, m.base+"/")
}

// panel draws a rounded box of w×h cells with the title in its top border. sel (-1 for none)
// is the highlighted line; the body scrolls to keep it visible.
func panel(title string, lines []string, sel, w, h int, focused bool) []string {
	border, hl := "", bold
	if focused {
		border, hl = green, selBlue
	}
	inner := w - 2
	title = ansi.Truncate(title, max(0, w-5), "…")
	out := []string{border + "╭─ " + title + " " + strings.Repeat("─", max(0, w-5-ansi.StringWidth(title))) + "╮" + reset}
	start := max(0, sel-(h-2)+1)
	for i := start; i < start+h-2; i++ {
		line := ""
		if i < len(lines) {
			line = ansi.Truncate(lines[i], inner, "…")
		}
		pad := strings.Repeat(" ", inner-ansi.StringWidth(line))
		if i == sel {
			line = hl + ansi.Strip(line) + pad + reset
		} else {
			line += reset + pad
		}
		out = append(out, border+"│"+reset+line+border+"│"+reset)
	}
	return append(out, border+"╰"+strings.Repeat("─", inner)+"╯"+reset)
}
