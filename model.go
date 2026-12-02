package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// row is a PR on screen. key is "owner/repo#12"; target is the watch-list entry that brought it in.
type row struct {
	key    string
	target string
	pullRequest
}

// filter narrows the Pull requests panel to one org or one watch-list entry; the zero value shows all.
type filter struct {
	org    string
	target string
}

func (f filter) matches(r row) bool {
	return (f.org == "" || owner(r.target) == f.org) && (f.target == "" || r.target == f.target)
}

type (
	fetchedMsg struct {
		rows     []row
		problems []string
		rate     rate
	}
	tickMsg   int // carries model.tick; stale ticks are ignored
	mergedMsg struct {
		key string
		err error
	}
	updatedMsg struct {
		key string
		err error
	}
	errMsg struct{ err error }
)

type model struct {
	// settings, saved in dir
	dir, base string
	targets   []string
	interval  time.Duration
	alert     func(title, msg string) // desktop notification; nil in tests

	// the last poll
	rows      []row
	problems  []string
	rate      rate
	fetchedAt time.Time
	loading   bool // a fetch is in flight
	stale     bool // another fetch is wanted as soon as it lands
	tick      int  // id of the pending poll timer

	queue  map[string]bool   // keys to merge once green
	last   map[string]string // key -> last CI status, to notify on change
	events []string          // the Log panel

	// UI
	watching      bool   // focus is on the Watching panel, else on Pull requests
	cursor        int    // selected PR, an index into visibleRows
	tcursor       int    // selected Watching line, an index into watchItems
	filter        filter // what the Pull requests panel shows
	prompt, input string // prompt is "a" or "b" while the user types
	width, height int
}

func (m *model) Init() tea.Cmd {
	m.loading = true
	return fetchAll(m.targets)
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		if int(msg) == m.tick {
			return m, m.refresh()
		}
	case fetchedMsg:
		return m, m.fetched(msg)
	case mergedMsg:
		if msg.err != nil {
			m.notify(msg.key, "merge refused: "+msg.err.Error())
		} else {
			m.notify(msg.key, "merged")
		}
		return m, m.refresh()
	case updatedMsg:
		if msg.err != nil {
			m.say(m.short(msg.key) + " update failed: " + msg.err.Error())
		} else {
			m.say(m.short(msg.key) + " branch updated, CI will run again")
		}
		return m, m.refresh()
	case errMsg:
		m.say(msg.err.Error())
	case tea.KeyMsg:
		if m.prompt != "" {
			return m, m.typing(msg)
		}
		return m, m.press(msg)
	}
	return m, nil
}

// visibleRows is the Pull requests panel: rows passing the filter, grouped by repo in name order.
func (m *model) visibleRows() []row {
	var vis []row
	for _, r := range m.rows {
		if m.filter.matches(r) {
			vis = append(vis, r)
		}
	}
	slices.SortStableFunc(vis, func(a, b row) int { return strings.Compare(repoOf(a.key), repoOf(b.key)) })
	return vis
}

// --- polling and merging

func fetchAll(targets []string) tea.Cmd {
	targets = slices.Clone(targets)
	return func() tea.Msg {
		var msg fetchedMsg
		for _, t := range targets {
			prs, err := fetch(t)
			if err != nil {
				msg.problems = append(msg.problems, t+": "+err.Error())
				continue
			}
			for _, pr := range prs {
				key := fmt.Sprintf("%s#%d", repoOf(t), pr.Number)
				if !slices.ContainsFunc(msg.rows, func(r row) bool { return r.key == key }) {
					msg.rows = append(msg.rows, row{key, t, pr})
				}
			}
		}
		msg.rate = rateLimit()
		return msg
	}
}

// refresh fetches now (or as soon as the fetch in flight lands) and cancels the pending timer.
func (m *model) refresh() tea.Cmd {
	m.tick++
	if m.loading {
		m.stale = true
		return nil
	}
	m.loading = true
	return fetchAll(m.targets)
}

// fetched shows a poll's results, notifies on CI changes, merges queued PRs that went green
// and schedules the next poll.
func (m *model) fetched(msg fetchedMsg) tea.Cmd {
	selected := ""
	if vis := m.visibleRows(); m.cursor < len(vis) {
		selected = vis[m.cursor].key
	}
	m.loading, m.rows, m.problems, m.fetchedAt = false, msg.rows, msg.problems, time.Now()
	if msg.rate.limit > 0 {
		m.rate = msg.rate
	}
	vis := m.visibleRows()
	m.cursor = min(m.cursor, max(0, len(vis)-1))
	for i, r := range vis {
		if r.key == selected {
			m.cursor = i // keep the selection on the same PR when rows move
		}
	}

	var cmds []tea.Cmd
	for _, r := range m.rows {
		status := ci(r.StatusCheckRollup)
		if prev, seen := m.last[r.key]; seen && prev != status && status != "pending" {
			m.notify(r.key, "CI "+status)
		}
		m.last[r.key] = status

		if !m.queue[r.key] {
			continue
		}
		switch {
		case r.State != "OPEN":
			delete(m.queue, r.key)
			m.notify(r.key, strings.ToLower(r.State)+", merge cancelled")
		case status == "fail":
			delete(m.queue, r.key)
			m.notify(r.key, "CI failed, merge cancelled")
		case status == "pass" && r.MergeStateStatus == "CLEAN":
			delete(m.queue, r.key)
			m.say(r.key + " is green, merging…")
			cmds = append(cmds, merge(r.key))
		}
	}

	if m.stale {
		m.stale = false
		cmds = append(cmds, m.refresh())
	} else {
		m.tick++
		id := m.tick
		cmds = append(cmds, tea.Tick(m.interval, func(time.Time) tea.Msg { return tickMsg(id) }))
	}
	return tea.Batch(cmds...)
}

func merge(key string) tea.Cmd {
	return func() tea.Msg {
		repo, n, _ := strings.Cut(key, "#")
		_, err := gh("pr", "merge", n, "-R", repo, "--merge")
		return mergedMsg{key, err}
	}
}

// updateBranch brings a PR's branch up to date with its base, like GitHub's "Update branch" button.
func updateBranch(key string) tea.Cmd {
	return func() tea.Msg {
		repo, n, _ := strings.Cut(key, "#")
		_, err := gh("pr", "update-branch", n, "-R", repo)
		return updatedMsg{key, err}
	}
}

func open(key string) tea.Cmd {
	return func() tea.Msg {
		repo, n, _ := strings.Cut(key, "#")
		if _, err := gh("pr", "view", n, "-R", repo, "--web"); err != nil {
			return errMsg{err}
		}
		return nil
	}
}

// --- keys

func (m *model) press(msg tea.KeyMsg) tea.Cmd {
	var sel *row
	if vis := m.visibleRows(); m.cursor < len(vis) {
		sel = &vis[m.cursor]
	}
	items := m.watchItems()
	m.tcursor = min(m.tcursor, len(items)-1)

	switch msg.String() {
	case "q", "ctrl+c":
		return tea.Quit
	case "tab", "shift+tab", "h", "l", "left", "right":
		m.watching = !m.watching
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "r":
		return m.refresh()
	case "a":
		m.prompt, m.input = "a", ""
	case "b":
		m.prompt, m.input = "b", m.base
	case "esc":
		m.filter, m.cursor = filter{}, 0
	case "enter":
		if m.watching {
			m.filter, m.cursor, m.watching = items[m.tcursor].filter, 0, false
		} else if sel != nil {
			return open(sel.key)
		}
	case "o":
		if !m.watching && sel != nil {
			return open(sel.key)
		}
	case "d":
		if m.watching {
			return m.unwatch(items[m.tcursor])
		}
	case "m":
		if !m.watching && sel != nil {
			return m.toggleMerge(sel.key)
		}
	case "u":
		if !m.watching && sel != nil {
			m.say(m.short(sel.key) + " updating branch…")
			return updateBranch(sel.key)
		}
	}
	return nil
}

func (m *model) move(d int) {
	if m.watching {
		m.tcursor = max(0, min(m.tcursor+d, len(m.watchItems())-1))
	} else {
		m.cursor = max(0, min(m.cursor+d, len(m.visibleRows())-1))
	}
}

func (m *model) toggleMerge(key string) tea.Cmd {
	if m.queue[key] {
		delete(m.queue, key)
		m.say(m.short(key) + " merge cancelled")
		return nil
	}
	m.queue[key] = true
	m.say(m.short(key) + " will merge when green")
	return m.refresh() // it may be green already
}

// typing edits the a/b prompt in the bottom bar.
func (m *model) typing(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyCtrlC:
		return tea.Quit
	case tea.KeyEsc:
		m.prompt = ""
	case tea.KeyBackspace:
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		m.input = ""
	case tea.KeyRunes, tea.KeySpace:
		m.input += string(msg.Runes)
	case tea.KeyEnter:
		if m.prompt == "a" {
			for _, f := range strings.Fields(m.input) {
				m.add(f)
			}
		} else {
			m.setBase(strings.TrimSpace(m.input))
		}
		m.prompt = ""
		return m.refresh()
	}
	return nil
}

// --- watch list and settings

func (m *model) add(arg string) {
	t, ok := parseTarget(arg, m.base)
	switch {
	case !ok:
		m.say("not a repo or PR: " + arg)
	case !slices.Contains(m.targets, t):
		m.targets = append(m.targets, t)
		m.save("targets", strings.Join(m.targets, "\n"))
	}
}

func (m *model) unwatch(it item) tea.Cmd {
	if it.target == "" {
		m.say("select a project to remove it")
		return nil
	}
	m.targets = slices.DeleteFunc(m.targets, func(t string) bool { return t == it.target })
	m.save("targets", strings.Join(m.targets, "\n"))
	m.say("stopped watching " + m.short(it.target))
	if m.filter == it.filter {
		m.filter = filter{}
	}
	return m.refresh()
}

func (m *model) setBase(s string) {
	if s != "" {
		b, ok := parseBase(s)
		if !ok {
			m.say("not an org: " + s)
			return
		}
		s = b
	}
	m.base = s
	m.save("base", s)
}

func (m *model) save(name, content string) {
	err := os.MkdirAll(m.dir, 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(m.dir, name), []byte(content+"\n"), 0o644)
	}
	if err != nil {
		m.say("couldn't save: " + err.Error())
	}
}

// --- log

func (m *model) say(msg string) {
	m.events = append(m.events, time.Now().Format("15:04")+" "+msg)
}

func (m *model) notify(key, msg string) {
	m.say(key + " " + msg)
	if m.alert != nil {
		m.alert(key, msg)
	}
}
