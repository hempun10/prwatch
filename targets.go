package main

import (
	"net/url"
	"strconv"
	"strings"
)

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

// repoOf drops the "#12" from a key or target.
func repoOf(key string) string {
	repo, _, _ := strings.Cut(key, "#")
	return repo
}

// owner is the org (with its host, off github.com) of a key or target.
func owner(key string) string {
	repo := repoOf(key)
	return repo[:max(0, strings.LastIndex(repo, "/"))]
}
