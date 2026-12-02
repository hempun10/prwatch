package main

import "testing"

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
