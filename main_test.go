package main

import "testing"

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
