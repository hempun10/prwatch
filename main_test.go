package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestCI(t *testing.T) {
	cases := []struct {
		name   string
		checks []check
		want   string
	}{
		{"no checks yet", nil, "pending"},
		{"all passed or skipped", []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}, {Status: "COMPLETED", Conclusion: "SKIPPED"}}, "pass"},
		{"one still running", []check{{Status: "IN_PROGRESS"}, {Status: "COMPLETED", Conclusion: "SUCCESS"}}, "pending"},
		{"failure wins over running", []check{{Status: "IN_PROGRESS"}, {Status: "COMPLETED", Conclusion: "FAILURE"}}, "fail"},
		{"status context pending", []check{{State: "PENDING"}}, "pending"},
		{"status context success", []check{{State: "SUCCESS"}}, "pass"},
		{"status context error", []check{{State: "ERROR"}}, "fail"},
	}
	for _, c := range cases {
		if got := ci(c.checks); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestParseTarget(t *testing.T) {
	cases := []struct{ in, base, want string }{ // want "" = rejected
		{"owner/repo", "", "owner/repo"},
		{"owner/repo#12", "", "owner/repo#12"},
		{"https://github.com/owner/repo", "", "owner/repo"},
		{"https://github.com/owner/repo.git", "", "owner/repo"},
		{"https://github.com/owner/repo/pulls", "", "owner/repo"},
		{"https://github.com/owner/repo/pull/12/files", "", "owner/repo#12"},
		{"https://github.com/owner/repo/pull/12#issuecomment-99", "", "owner/repo#12"},
		{"github.com/owner/repo/pull/12", "", "owner/repo#12"},
		{"github.com/owner/repo#12", "", "owner/repo#12"},
		{"https://ghe.acme.com/owner/repo/pull/3", "", "ghe.acme.com/owner/repo#3"},
		{"https://github.com/owner", "", ""},
		{"4081", "", ""},
		{"owner/repo#x", "", ""},
		// with a base org
		{"web-app", "acme", "acme/web-app"},
		{"web-app#12", "acme", "acme/web-app#12"},
		{"other/repo", "acme", "other/repo"},
		{"web-app#7", "ghe.acme.com/acme", "ghe.acme.com/acme/web-app#7"},
		{"4081", "acme", ""},
		{"web-app", "", ""},
	}
	for _, c := range cases {
		got, ok := parseTarget(c.in, c.base)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("parseTarget(%q, %q) = %q, %v; want %q", c.in, c.base, got, ok, c.want)
		}
	}
}

func TestParseBase(t *testing.T) {
	cases := map[string]string{
		"acme":                    "acme",
		"https://github.com/acme": "acme",
		"https://github.com/orgs/acme/repositories": "acme",
		"github.com/acme/":                          "acme",
		"https://ghe.acme.com/acme":                 "ghe.acme.com/acme",
		"https://github.com/":                       "",
	}
	for in, want := range cases {
		if got, ok := parseBase(in); got != want || ok != (want != "") {
			t.Errorf("parseBase(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestQueue(t *testing.T) {
	m := &model{queue: map[string]bool{"a/x#1": true, "a/x#2": true, "a/x#3": true, "a/x#4": true}, last: map[string]string{}, interval: time.Minute}
	green := []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
	m.Update(fetchedMsg{rows: []row{
		{key: "a/x#1", pullRequest: pullRequest{Number: 1, State: "OPEN", MergeStateStatus: "CLEAN", StatusCheckRollup: green}},
		{key: "a/x#2", pullRequest: pullRequest{Number: 2, State: "OPEN", MergeStateStatus: "BLOCKED", StatusCheckRollup: green}},
		{key: "a/x#3", pullRequest: pullRequest{Number: 3, State: "OPEN", StatusCheckRollup: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}}},
		{key: "a/x#4", pullRequest: pullRequest{Number: 4, State: "CLOSED", StatusCheckRollup: green}},
	}})
	// #1 green and clean: merging; #2 blocked: still waiting; #3 failed and #4 closed: dropped.
	if m.queue["a/x#1"] || !m.queue["a/x#2"] || m.queue["a/x#3"] || m.queue["a/x#4"] {
		t.Errorf("queue after fetch: %v", m.queue)
	}
}

// Every line of the screen must be exactly as wide as the terminal, or the panels misalign.
func TestViewFitsTerminal(t *testing.T) {
	green := []check{{Name: "build", Status: "COMPLETED", Conclusion: "SUCCESS"}}
	m := &model{
		base: "acme", targets: []string{"acme/web", "other/repo#7"}, interval: time.Minute,
		queue: map[string]bool{"acme/web#1": true}, last: map[string]string{}, fetchedAt: time.Now(),
		events:   []string{strings.Repeat("a long event line ", 10)},
		problems: []string{"other/repo#7: not found"},
	}
	for i := 1; i <= 40; i++ { // more rows than fit, to exercise scrolling
		m.rows = append(m.rows, row{key: "acme/web#" + strings.Repeat("1", i%5+1), target: "acme/web",
			pullRequest: pullRequest{Title: "Fix ünïcode 修正 " + strings.Repeat("x", i*3), State: "OPEN", StatusCheckRollup: green}})
	}
	for _, size := range [][2]int{{60, 12}, {80, 24}, {203, 51}} {
		m.cursor = 39
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(m.View(), "\n")
		if len(lines) != m.height {
			t.Errorf("%v: %d lines, want %d", size, len(lines), m.height)
		}
		for i, l := range lines[:len(lines)-1] {
			if w := ansi.StringWidth(l); w != m.width {
				t.Errorf("%v line %d: width %d, want %d: %q", size, i, w, m.width, ansi.Strip(l))
			}
		}
		if !strings.Contains(m.View(), selBlue) {
			t.Errorf("%v: selected PR scrolled off screen", size)
		}
	}
}

func TestGroupsAndFilter(t *testing.T) {
	m := &model{base: "acme", targets: []string{"zeta/z", "acme/web", "acme/api", "cli/cli#1"}, queue: map[string]bool{}}
	m.rows = []row{
		{key: "zeta/z#1", target: "zeta/z"}, {key: "acme/web#2", target: "acme/web"},
		{key: "cli/cli#1", target: "cli/cli#1"}, {key: "acme/api#3", target: "acme/api"},
	}
	var labels []string
	for _, it := range m.watchItems() {
		labels = append(labels, ansi.Strip(it.label))
	}
	want := []string{"All projects (4)", "acme (2)", "  api (1)", "  web (1)", "cli (1)", "  cli#1 (1)", "zeta (1)", "  z (1)"}
	if strings.Join(labels, "|") != strings.Join(want, "|") {
		t.Errorf("watch items:\n got %q\nwant %q", labels, want)
	}
	keysOf := func() (k []string) {
		for _, r := range m.visibleRows() {
			k = append(k, r.key)
		}
		return
	}
	if got := strings.Join(keysOf(), " "); got != "acme/api#3 acme/web#2 cli/cli#1 zeta/z#1" {
		t.Errorf("grouped order: %s", got)
	}
	m.watching, m.tcursor = true, 1 // "acme" org header
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := strings.Join(keysOf(), " "); got != "acme/api#3 acme/web#2" || m.watching {
		t.Errorf("org filter: %s (watching=%v)", got, m.watching)
	}
	m.filter = "t:cli/cli#1"
	if got := strings.Join(keysOf(), " "); got != "cli/cli#1" {
		t.Errorf("target filter: %s", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(keysOf()) != 4 {
		t.Error("esc should clear the filter")
	}
}
