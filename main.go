// prwatch: a lazygit-style terminal UI for your GitHub PRs; select one and press m to merge it once CI is green.
//
// Usage: prwatch [target...]   (targets are added to the watch list, same as pressing a)
// A target is owner/repo, owner/repo#12, or any repo/PR URL (GitHub Enterprise hosts work too).
// After setting an org with b, a bare repo or repo#12 means that org's repo.
// The watch list and org are saved in <user config dir>/prwatch/.
// Env: PRWATCH_INTERVAL (default 30s)
//
// ponytail: polls gh every PRWATCH_INTERVAL, one target after another (webhooks need repo admin
// + a public URL; fetch targets in parallel if the list gets long enough to feel slow).
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// check is one entry of statusCheckRollup: a CheckRun (Name, Status/Conclusion)
// or a StatusContext (Context, State).
type check struct {
	Name       string
	Context    string
	Status     string
	Conclusion string
	State      string
}

type pullRequest struct {
	Number            int
	Title             string
	URL               string
	Author            struct{ Login string }
	State             string
	HeadRefName       string
	BaseRefName       string
	ReviewDecision    string
	MergeStateStatus  string
	StatusCheckRollup []check
}

// row is a PR on screen. key is "owner/repo#12"; target is the watch-list entry that brought it in.
type row struct {
	key    string
	target string
	pullRequest
}

const fields = "number,title,url,author,state,headRefName,baseRefName,reviewDecision,mergeStateStatus,statusCheckRollup"

var failed = map[string]bool{
	"FAILURE": true, "ERROR": true, "CANCELLED": true, "TIMED_OUT": true, "ACTION_REQUIRED": true,
}

// checkStatus reduces one check to "pass", "fail" or "pending".
func checkStatus(c check) string {
	result := c.Conclusion
	if result == "" {
		result = c.State
	}
	switch {
	case failed[result]:
		return "fail"
	case (c.Status != "" && c.Status != "COMPLETED") || c.State == "PENDING":
		return "pending"
	}
	return "pass"
}

// ci reduces a PR's checks to "pass", "fail" or "pending". No checks yet counts as pending,
// so a freshly pushed PR can't merge before CI starts.
func ci(checks []check) string {
	if len(checks) == 0 {
		return "pending"
	}
	pending := false
	for _, c := range checks {
		switch checkStatus(c) {
		case "fail":
			return "fail"
		case "pending":
			pending = true
		}
	}
	if pending {
		return "pending"
	}
	return "pass"
}

// splitHost takes the scheme and host off a URL (or "github.com/..." pasted without a scheme).
// host is "" for github.com, else "host/", the prefix gh -R expects. A numeric #fragment is kept.
func splitHost(s string) (host, path string) {
	s = strings.TrimSpace(s)
	if first, _, _ := strings.Cut(s, "/"); strings.Contains(first, ".") {
		s = "https://" + s // URL pasted without its scheme; GitHub owners can't contain dots
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", s
	}
	if u.Host != "github.com" && u.Host != "www.github.com" {
		host = u.Host + "/"
	}
	path = u.Path
	if _, err := strconv.Atoi(u.Fragment); err == nil {
		path += "#" + u.Fragment
	}
	return host, path
}

// parseBase turns "org", "github.com/org" or an org (or repo) URL into "org", or "host/org" off github.com.
func parseBase(s string) (string, bool) {
	host, path := splitHost(s)
	org := strings.TrimPrefix(strings.Trim(path, "/"), "orgs/")
	org, _, _ = strings.Cut(org, "/")
	org, _, _ = strings.Cut(org, "#")
	return host + org, org != ""
}

// parseTarget turns owner/repo, owner/repo#12, github.com/owner/repo or a repo/PR URL into
// "owner/repo" or "owner/repo#12". Hosts other than github.com are kept ("ghe.acme.com/owner/repo"),
// which is the form gh -R expects. With a base org, a bare "repo" or "repo#12" is read as base/repo.
func parseTarget(s, base string) (string, bool) {
	host, s := splitHost(s)
	path, pr, _ := strings.Cut(s, "#")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if host == "" && len(parts) == 1 && parts[0] != "" && base != "" {
		if _, err := strconv.Atoi(parts[0]); err == nil {
			return "", false // a bare number is a PR, not a repo
		}
		return parseTarget(base+"/"+s, "")
	}
	if len(parts) >= 4 && parts[2] == "pull" {
		pr = parts[3]
	}
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	repo := host + parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
	if pr == "" {
		return repo, true
	}
	n, err := strconv.Atoi(pr)
	if err != nil || n <= 0 {
		return "", false
	}
	return repo + "#" + strconv.Itoa(n), true
}

// gh runs the gh CLI and returns its stdout; on failure the error carries gh's stderr.
func gh(args ...string) ([]byte, error) {
	out, err := exec.Command("gh", args...).Output()
	if ee, ok := err.(*exec.ExitError); ok {
		err = fmt.Errorf("%s", strings.Join(strings.Fields(string(ee.Stderr)), " "))
	}
	return out, err
}

// fetch returns my open PRs for a repo target, or the one PR of an owner/repo#12 target.
func fetch(target string) ([]pullRequest, error) {
	repo, n, isPR := strings.Cut(target, "#")
	if isPR {
		out, err := gh("pr", "view", n, "-R", repo, "--json", fields)
		if err != nil {
			return nil, err
		}
		var pr pullRequest
		if err := json.Unmarshal(out, &pr); err != nil {
			return nil, err
		}
		return []pullRequest{pr}, nil
	}
	out, err := gh("pr", "list", "-R", repo, "--author", "@me", "--state", "open", "--json", fields)
	if err != nil {
		return nil, err
	}
	var prs []pullRequest
	if err := json.Unmarshal(out, &prs); err != nil {
		return nil, err
	}
	return prs, nil
}

func configDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "prwatch")
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	cyan    = "\x1b[36m"
	selBlue = "\x1b[1;37;44m" // selected line in the focused panel
)

var icons = map[string]string{"pass": green + "✓" + reset, "fail": red + "✗" + reset, "pending": yellow + "●" + reset}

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
	errMsg struct{ err error }
)

type model struct {
	dir, base string
	targets   []string
	interval  time.Duration
	alert     func(title, msg string) // desktop notification; nil in tests

	rows           []row
	problems       []string
	queue          map[string]bool   // keys to merge once green
	last           map[string]string // key -> last CI status, to notify on change
	events         []string
	fetchedAt      time.Time
	loading, stale bool // a fetch is in flight / another is wanted right after it
	tick           int

	rate rate // gh API quota, from the last poll

	watching        bool   // focus is on the Watching panel (else on Pull requests)
	cursor, tcursor int    // selected PR (in visibleRows) / selected Watching item (in watchItems)
	filter          string // "" for all PRs, "org:<owner>" or "t:<target>"
	prompt, input   string // prompt is "a" or "b" while the user types
	width, height   int
}

// rate is the GraphQL quota (what gh pr list/view spend). Reading it costs nothing.
type rate struct {
	limit, remaining int
	reset            time.Time
}

func rateLimit() rate {
	out, err := gh("api", "rate_limit")
	var r struct {
		Resources struct {
			Graphql struct {
				Limit, Remaining int
				Reset            int64
			}
		}
	}
	if err != nil || json.Unmarshal(out, &r) != nil {
		return rate{}
	}
	g := r.Resources.Graphql
	return rate{g.Limit, g.Remaining, time.Unix(g.Reset, 0)}
}

func repoOf(key string) string {
	repo, _, _ := strings.Cut(key, "#")
	return repo
}

// owner is the org (with host, off github.com) of a target or key.
func owner(target string) string {
	repo := repoOf(target)
	return repo[:max(0, strings.LastIndex(repo, "/"))]
}

func matches(r row, filter string) bool {
	kind, v, _ := strings.Cut(filter, ":")
	switch kind {
	case "org":
		return owner(r.target) == v
	case "t":
		return r.target == v
	}
	return true
}

// visibleRows is the Pull requests panel: rows passing the filter, grouped by repo in name order.
func (m *model) visibleRows() []row {
	var vis []row
	for _, r := range m.rows {
		if matches(r, m.filter) {
			vis = append(vis, r)
		}
	}
	slices.SortStableFunc(vis, func(a, b row) int { return strings.Compare(repoOf(a.key), repoOf(b.key)) })
	return vis
}

// item is a line of the Watching panel.
type item struct {
	label  string
	filter string // what Enter applies
	target string // the watch-list entry d removes; "" for headers
}

// watchItems is the Watching panel: All projects, then each org followed by its repos and PRs, sorted.
func (m *model) watchItems() []item {
	count := func(filter string) int {
		n := 0
		for _, r := range m.rows {
			if matches(r, filter) {
				n++
			}
		}
		return n
	}
	targets := slices.Clone(m.targets)
	slices.SortFunc(targets, func(a, b string) int {
		return cmp.Or(strings.Compare(owner(a), owner(b)), strings.Compare(a, b))
	})
	items := []item{{label: fmt.Sprintf("All projects %s(%d)%s", dim, len(m.rows), reset)}}
	for i, t := range targets {
		o := owner(t)
		if i == 0 || owner(targets[i-1]) != o {
			items = append(items, item{label: fmt.Sprintf("%s%s%s %s(%d)%s", bold, o, reset, dim, count("org:"+o), reset), filter: "org:" + o})
		}
		f := "t:" + t
		items = append(items, item{label: fmt.Sprintf("  %s %s(%d)%s", strings.TrimPrefix(t, o+"/"), dim, count(f), reset), filter: f, target: t})
	}
	return items
}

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
			repo, _, _ := strings.Cut(t, "#")
			for _, pr := range prs {
				key := fmt.Sprintf("%s#%d", repo, pr.Number)
				if !slices.ContainsFunc(msg.rows, func(r row) bool { return r.key == key }) {
					msg.rows = append(msg.rows, row{key, t, pr})
				}
			}
		}
		msg.rate = rateLimit()
		return msg
	}
}

func merge(key string) tea.Cmd {
	return func() tea.Msg {
		repo, n, _ := strings.Cut(key, "#")
		_, err := gh("pr", "merge", n, "-R", repo, "--merge")
		return mergedMsg{key, err}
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

func (m *model) say(msg string) {
	m.events = append(m.events, time.Now().Format("15:04")+" "+msg)
}

func (m *model) notify(key, msg string) {
	m.say(key + " " + msg)
	if m.alert != nil {
		m.alert(key, msg)
	}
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

// refresh fetches now (or right after the fetch in flight) and cancels the pending tick.
func (m *model) refresh() tea.Cmd {
	m.tick++
	if m.loading {
		m.stale = true
		return nil
	}
	m.loading = true
	return fetchAll(m.targets)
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

// fetched shows new PR data, notifies on CI changes, merges queued PRs that went green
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
		m.filter, m.cursor = "", 0
	case "d":
		if !m.watching {
			break
		}
		t := items[m.tcursor].target
		if t == "" {
			m.say("select a project to remove it")
			break
		}
		m.say("stopped watching " + m.short(t))
		m.targets = slices.DeleteFunc(m.targets, func(s string) bool { return s == t })
		m.save("targets", strings.Join(m.targets, "\n"))
		if m.filter == items[m.tcursor].filter {
			m.filter = ""
		}
		return m.refresh()
	case "m":
		if m.watching || sel == nil {
			break
		}
		if m.queue[sel.key] {
			delete(m.queue, sel.key)
			m.say(m.short(sel.key) + " merge cancelled")
			break
		}
		m.queue[sel.key] = true
		m.say(m.short(sel.key) + " will merge when green")
		return m.refresh()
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

// short drops the org prefix from a key or target when it's the base org.
func (m *model) short(s string) string {
	if m.base == "" {
		return s
	}
	return strings.TrimPrefix(s, m.base+"/")
}

// View lays out lazygit-style panels: Watching and Log on the left, Pull requests and
// Details on the right, a key-hint bar at the bottom.
func (m *model) View() string {
	if m.width < 60 || m.height < 12 {
		return "prwatch needs a terminal of at least 60×12"
	}
	h := m.height - 1 // status bar
	lw := min(44, m.width/3)
	rw := m.width - lw
	th, ph := h-h/3, h/2 // Watching / Pull requests heights

	title := "Watching"
	if m.base != "" {
		title += " · " + m.base
	}
	items := m.watchItems()
	tsel := min(m.tcursor, len(items)-1)
	var tlines []string
	for i, it := range items {
		switch {
		case it.filter == m.filter:
			it.label += green + " ●" + reset
		case i == tsel && m.watching:
			it.label += " ⏎ filter"
		}
		tlines = append(tlines, it.label)
	}
	if len(m.targets) == 0 {
		tlines = append(tlines, "", dim+"nothing yet: press a"+reset)
	}

	vis := m.visibleRows()
	var plines []string
	psel := -1
	for i, r := range vis {
		repo := repoOf(r.key)
		if i == 0 || repoOf(vis[i-1].key) != repo {
			n := 0
			for _, v := range vis {
				if repoOf(v.key) == repo {
					n++
				}
			}
			plines = append(plines, fmt.Sprintf("%s%s%s %s(%d)%s", bold, m.short(repo), reset, dim, n, reset))
		}
		if i == m.cursor {
			psel = len(plines)
		}
		tag := ""
		if r.State != "OPEN" {
			tag = dim + "[" + strings.ToLower(r.State) + "] " + reset
		} else if m.queue[r.key] {
			tag = yellow + "[queued] " + reset
		}
		plines = append(plines, fmt.Sprintf("  %s %s#%d%s %s%s", icons[ci(r.StatusCheckRollup)], cyan, r.Number, reset, tag, r.Title))
	}
	switch {
	case len(vis) > 0:
	case m.fetchedAt.IsZero():
		plines = []string{dim + "loading…" + reset}
	case m.filter != "":
		plines = []string{dim + "no open PRs here (esc shows all)" + reset}
	case len(m.targets) > 0:
		plines = []string{dim + "no open PRs" + reset}
	default:
		plines = []string{dim + "press b to set your org, then a to add a repo or PR" + reset}
	}
	ptitle := fmt.Sprintf("Pull requests (%d)", len(vis))
	if m.filter != "" {
		_, v, _ := strings.Cut(m.filter, ":")
		ptitle = fmt.Sprintf("Pull requests · %s (%d) · esc shows all", m.short(v), len(vis))
	}

	var log []string
	for _, e := range m.events {
		log = append(log, dim+e+reset)
	}
	for _, p := range m.problems { // last, so the tail keeps them on screen
		log = append(log, red+p+reset)
	}
	log = log[max(0, len(log)-(h-th-2)):]

	left := append(panel(title, tlines, tsel, lw, th, m.watching), panel("Log", log, -1, lw, h-th, false)...)
	right := append(panel(ptitle, plines, psel, rw, ph, !m.watching), panel("Details", m.details(vis), -1, rw, h-ph, false)...)
	var b strings.Builder
	for i := range left {
		b.WriteString(left[i] + right[i] + "\n")
	}
	b.WriteString(m.statusBar())
	return b.String()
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
	review := r.ReviewDecision
	if review == "" {
		review = "none"
	}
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
	lines = append(lines, dim+r.URL+reset, "")
	for _, c := range r.StatusCheckRollup {
		name := c.Name
		if name == "" {
			name = c.Context
		}
		lines = append(lines, icons[checkStatus(c)]+" "+name)
	}
	if len(r.StatusCheckRollup) == 0 {
		lines = append(lines, dim+"no checks yet"+reset)
	}
	return lines
}

func (m *model) statusBar() string {
	var left, right string
	switch {
	case m.prompt == "a":
		left = bold + "Watch (repo, repo#12, owner/repo or URL): " + reset + m.input + "█"
		right = dim + "enter ok · esc cancel" + reset
	case m.prompt == "b":
		left = bold + "Org (name or URL; empty clears): " + reset + m.input + "█"
		right = dim + "enter ok · esc cancel" + reset
	case m.watching:
		left = keys("↑↓", "move", "⏎", "filter PRs", "←→", "panels", "a", "add", "d", "remove", "b", "org", "r", "refresh", "q", "quit")
	case m.filter != "":
		left = keys("↑↓", "move", "←→", "panels", "m", "merge when green", "o", "open", "esc", "show all", "a", "add", "r", "refresh", "q", "quit")
	default:
		left = keys("↑↓", "move", "←→", "panels", "m", "merge when green", "o", "open", "a", "add", "b", "org", "r", "refresh", "q", "quit")
	}
	if right == "" {
		right = dim + m.fetchedAt.Format("15:04:05") + reset
		if m.loading {
			right = dim + "refreshing…" + reset
		}
		if m.rate.limit > 0 {
			quota := fmt.Sprintf("%sapi %d/%d%s", dim, m.rate.remaining, m.rate.limit, reset)
			if m.rate.remaining < m.rate.limit/10 { // running low: say when it comes back
				quota = fmt.Sprintf("%sapi %d/%d, resets %s%s", red, m.rate.remaining, m.rate.limit, m.rate.reset.Format("15:04"), reset)
			}
			right = quota + dim + " · " + reset + right
		}
	}
	room := m.width - ansi.StringWidth(right) - 2
	if room < 20 { // too narrow for both: keys win
		return ansi.Truncate(left, m.width, "…")
	}
	left = ansi.Truncate(left, room, "…")
	return left + strings.Repeat(" ", m.width-ansi.StringWidth(left)-ansi.StringWidth(right)) + right
}

func keys(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, cyan+pairs[i]+reset+" "+pairs[i+1])
	}
	return strings.Join(parts, "  ")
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

func main() {
	interval, err := time.ParseDuration(env("PRWATCH_INTERVAL", "30s"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "PRWATCH_INTERVAL:", err)
		os.Exit(1)
	}
	dir := configDir()
	targets, _ := os.ReadFile(filepath.Join(dir, "targets"))
	base, _ := os.ReadFile(filepath.Join(dir, "base"))
	m := &model{
		dir:      dir,
		targets:  strings.Fields(string(targets)),
		base:     strings.TrimSpace(string(base)),
		interval: interval,
		queue:    map[string]bool{},
		last:     map[string]string{},
		alert: func(title, msg string) {
			script := fmt.Sprintf("display notification %q with title %q", msg, title)
			go exec.Command("osascript", "-e", script).Run()
		},
	}
	for _, arg := range os.Args[1:] {
		m.add(arg)
	}
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
