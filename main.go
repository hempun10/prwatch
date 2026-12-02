// prwatch is a lazygit-style terminal UI for your GitHub pull requests: watch repos and PRs,
// see CI at a glance, and queue a PR to merge itself once CI is green.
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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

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
		alert:    macNotification,
	}
	for _, arg := range os.Args[1:] {
		m.add(arg)
	}
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func macNotification(title, msg string) {
	script := fmt.Sprintf("display notification %q with title %q", msg, title)
	go exec.Command("osascript", "-e", script).Run()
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
