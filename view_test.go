package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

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
