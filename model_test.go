package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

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
	shown := func() string {
		var k []string
		for _, r := range m.visibleRows() {
			k = append(k, r.key)
		}
		return strings.Join(k, " ")
	}
	if got := shown(); got != "acme/api#3 acme/web#2 cli/cli#1 zeta/z#1" {
		t.Errorf("grouped order: %s", got)
	}
	m.watching, m.tcursor = true, 1 // the "acme" org heading
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := shown(); got != "acme/api#3 acme/web#2" || m.watching {
		t.Errorf("org filter: %s (watching=%v)", got, m.watching)
	}
	m.filter = filter{target: "cli/cli#1"}
	if got := shown(); got != "cli/cli#1" {
		t.Errorf("target filter: %s", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got := shown(); strings.Count(got, " ") != 3 {
		t.Errorf("esc should clear the filter, showing %s", got)
	}
}

func TestUpdateBranchKey(t *testing.T) {
	m := &model{queue: map[string]bool{}, rows: []row{{key: "a/x#1", target: "a/x", pullRequest: pullRequest{Number: 1, State: "OPEN", MergeStateStatus: "BEHIND"}}}}
	if cmd := m.press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")}); cmd == nil {
		t.Fatal("u on a PR should start an update")
	}
	if !strings.Contains(strings.Join(m.events, "\n"), "a/x#1 updating branch") {
		t.Errorf("events: %q", m.events)
	}
	m.Update(updatedMsg{key: "a/x#1"})
	if !strings.Contains(m.events[len(m.events)-1], "branch updated") {
		t.Errorf("events: %q", m.events)
	}
}
