package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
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

// rate is the GraphQL quota, which is what gh pr list/view spend. Reading it costs nothing.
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
