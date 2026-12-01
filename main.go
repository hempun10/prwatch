// prwatch: watch your open PRs; type "m 4081" to merge it once CI is green.
//
// Usage: prwatch [pr...]   (PR numbers given here are queued for merge)
// Env:   PRWATCH_REPO (default aldcorporate/corporate-web-app), PRWATCH_INTERVAL (default 30s)
//
// ponytail: polls gh every PRWATCH_INTERVAL (webhooks need repo admin + a public URL);
// GitHub's own auto-merge would replace the queue if a repo admin enables it.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// check is one entry of statusCheckRollup: a CheckRun (Status/Conclusion) or a StatusContext (State).
type check struct {
	Status     string
	Conclusion string
	State      string
}

type pullRequest struct {
	Number            int
	Title             string
	BaseRefName       string
	ReviewDecision    string
	MergeStateStatus  string
	StatusCheckRollup []check
}

var failed = map[string]bool{
	"FAILURE": true, "ERROR": true, "CANCELLED": true, "TIMED_OUT": true, "ACTION_REQUIRED": true,
}

// ci reduces a PR's checks to "pass", "fail" or "pending". No checks yet counts as pending,
// so a freshly pushed PR can't merge before CI starts.
func ci(checks []check) string {
	if len(checks) == 0 {
		return "pending"
	}
	pending := false
	for _, c := range checks {
		result := c.Conclusion
		if result == "" {
			result = c.State
		}
		if failed[result] {
			return "fail"
		}
		if (c.Status != "" && c.Status != "COMPLETED") || c.State == "PENDING" {
			pending = true
		}
	}
	if pending {
		return "pending"
	}
	return "pass"
}

func listPRs(repo string) ([]pullRequest, error) {
	out, err := exec.Command("gh", "pr", "list", "-R", repo, "--author", "@me", "--state", "open",
		"--json", "number,title,baseRefName,reviewDecision,mergeStateStatus,statusCheckRollup").Output()
	if err != nil {
		return nil, err
	}
	var prs []pullRequest
	return prs, json.Unmarshal(out, &prs)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	repo := env("PRWATCH_REPO", "aldcorporate/corporate-web-app")
	interval, err := time.ParseDuration(env("PRWATCH_INTERVAL", "30s"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "PRWATCH_INTERVAL:", err)
		os.Exit(1)
	}

	queue := map[int]bool{}
	for _, arg := range os.Args[1:] {
		if n, err := strconv.Atoi(arg); err == nil {
			queue[n] = true
		}
	}
	last := map[int]string{}
	var events []string
	notify := func(n int, msg string) {
		events = append(events, fmt.Sprintf("%s #%d %s", time.Now().Format("15:04"), n, msg))
		script := fmt.Sprintf("display notification %q with title %q", msg, fmt.Sprintf("PR #%d", n))
		_ = exec.Command("osascript", "-e", script).Run()
	}

	input := make(chan string)
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			input <- scanner.Text()
		}
		close(input)
	}()

	for {
		prs, err := listPRs(repo)

		fmt.Print("\033[H\033[2J") // clear screen
		fmt.Printf("prwatch · %s · every %s · %s\n\n", repo, interval, time.Now().Format("15:04:05"))
		if err != nil {
			fmt.Printf("(gh failed: %v; retrying)\n", err)
		} else if len(prs) == 0 {
			fmt.Println("(no open PRs)")
		}

		table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(table, "PR\tCI\tSTATE\tREVIEW\tBASE\tTITLE")
		for _, pr := range prs {
			status := ci(pr.StatusCheckRollup)
			if prev, seen := last[pr.Number]; seen && prev != status && status != "pending" {
				notify(pr.Number, "CI "+status)
			}
			last[pr.Number] = status

			if queue[pr.Number] {
				switch {
				case status == "fail":
					delete(queue, pr.Number)
					notify(pr.Number, "CI failed, merge cancelled")
				case status == "pass" && pr.MergeStateStatus == "CLEAN":
					delete(queue, pr.Number)
					out, err := exec.Command("gh", "pr", "merge", strconv.Itoa(pr.Number), "-R", repo, "--merge").CombinedOutput()
					if err != nil {
						notify(pr.Number, "merge refused: "+strings.Join(strings.Fields(string(out)), " "))
					} else {
						notify(pr.Number, "merged")
					}
				}
			}

			title := []rune(pr.Title)
			if len(title) > 60 {
				title = title[:60]
			}
			mark := ""
			if queue[pr.Number] {
				mark = "  [merge queued]"
			}
			review := pr.ReviewDecision
			if review == "" {
				review = "-"
			}
			fmt.Fprintf(table, "#%d\t%s\t%s\t%s\t%s\t%s%s\n",
				pr.Number, status, pr.MergeStateStatus, review, pr.BaseRefName, string(title), mark)
		}
		table.Flush()

		if len(events) > 0 {
			fmt.Println("\n" + strings.Join(events[max(0, len(events)-5):], "\n"))
		}
		fmt.Print("\nm <pr> merge when green · u <pr> cancel · enter refresh · q quit\n> ")

		select {
		case line, open := <-input:
			if !open {
				return // stdin closed
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			n, _ := strconv.Atoi(strings.Join(fields[1:], ""))
			switch {
			case fields[0] == "q":
				return
			case fields[0] == "m" && n > 0:
				queue[n] = true
			case fields[0] == "u":
				delete(queue, n)
			}
		case <-time.After(interval):
		}
	}
}
