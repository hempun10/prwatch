# prwatch

A lazygit-style terminal UI for your GitHub pull requests. Watch your repos and PRs, see CI at a glance, and queue a PR to **merge itself as soon as CI goes green**.

![prwatch: Watching, Pull requests, Details and Log panels](docs/screenshot.svg)

## Features

- **Watch repos or single PRs.** A repo shows your open PRs in it; a PR link watches that one PR, whoever wrote it.
- **Grouped views.** Projects are grouped by org, PRs by project. Press Enter on an org or project to show only its PRs.
- **Merge when green.** Press `m` on a PR and prwatch merges it once every check passes and GitHub reports it mergeable. A failed or closed PR drops out of the queue.
- **Update branch.** PRs that fall behind their base branch are tagged `[behind]`; press `u` to update the branch, like GitHub's "Update branch" button.
- **CI details.** Every check of the selected PR, with its review and merge state.
- **Notifications.** A macOS notification when a PR's CI passes or fails, and when a queued PR merges.
- **API quota meter.** The bottom bar shows how much of your GitHub API quota is used, as a bar that goes green, yellow, then red as it runs out.
- **GitHub Enterprise.** Paste a link from your company's GitHub server and it just works.

## Requirements

- [Go](https://go.dev/dl/) 1.24 or newer
- [GitHub CLI](https://cli.github.com/) (`gh`), logged in. prwatch makes every GitHub call through it, so it uses your existing login.
- macOS for desktop notifications. Everything else works on Linux too; notifications are just skipped.

## Install

Download the file for your system from the [latest release](https://github.com/hempun10/prwatch/releases/latest), then on macOS or Linux:

```sh
tar -xzf prwatch_*_<os>_<arch>.tar.gz
sudo mv prwatch_*_<os>_<arch>/prwatch /usr/local/bin/
prwatch
```

On macOS, if a browser download is blocked as coming from an "unverified developer", run `xattr -d com.apple.quarantine /usr/local/bin/prwatch` once. On Windows, unzip and run `prwatch.exe` in Windows Terminal.

With Go installed you can instead run `go install github.com/hempun10/prwatch@latest`.

Every release file is signed with a [build provenance attestation](https://docs.github.com/en/actions/concepts/security/artifact-attestations). To check that a download was built from this repository by its release workflow:

```sh
gh attestation verify prwatch_*_<os>_<arch>.tar.gz -R hempun10/prwatch
```

## Local setup

```sh
# 1. Get the code
git clone https://github.com/hempun10/prwatch.git
cd prwatch

# 2. Make sure gh is logged in (run `gh auth login` if not)
gh auth status

# 3. Install, then run it from any folder
go install .
prwatch
```

`go install` puts the binary in `$(go env GOPATH)/bin`. If your shell says `command not found`, add that folder to your PATH:

```sh
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.zshrc && source ~/.zshrc
```

To try it without installing, run `go run .` in the project folder.

## First run

1. Press `b` and type your org, such as `acme` or `https://github.com/acme`.
2. Press `a` and type a project name, such as `web-app`. Your open PRs in `acme/web-app` appear.
3. Move to a PR with ↑↓ and press `m`. prwatch merges it when CI is green.

You can also pass targets when starting: `prwatch acme/web-app https://github.com/acme/api/pull/88`.

## Keys

| Key | Pull requests panel | Watching panel |
|---|---|---|
| ↑↓ or `j` `k` | Move | Move |
| ←→, `h` `l` or Tab | Switch panel | Switch panel |
| Enter | Open the PR in your browser | Show only this org's or project's PRs |
| `m` | Merge when green (press again to cancel) | |
| `u` | Update the PR's branch with its base branch | |
| `o` | Open the PR in your browser | |
| `d` | | Stop watching this project |
| Esc | Show all PRs again | |
| `a` | Watch a repo or PR | Watch a repo or PR |
| `b` | Set your org | Set your org |
| `r` | Refresh now | Refresh now |
| `q` | Quit | Quit |

When typing after `a` or `b`, press Enter to confirm, Esc to cancel, and Ctrl+U to clear.

## What you can watch

| You type | prwatch watches |
|---|---|
| `web-app` | Your open PRs in `<org>/web-app` (needs an org set with `b`) |
| `web-app#412` | PR #412 in `<org>/web-app` |
| `owner/repo` or a repo link | Your open PRs in that repo |
| `owner/repo#412` or a PR link | That one PR, whoever wrote it |

Links can be from github.com or a GitHub Enterprise server, and may end in `/files`, `.git` or `#issuecomment-…`.

## How "merge when green" works

On every refresh, each queued PR is checked:

| CI | GitHub's merge state | What prwatch does |
|---|---|---|
| All checks passed | `CLEAN` | Merges it with a merge commit (`gh pr merge --merge`) |
| Any check failed | any | Takes it off the queue and tells you |
| PR closed or merged elsewhere | any | Takes it off the queue and tells you |
| Still running, or no checks yet | any | Keeps waiting |
| Passed | `BLOCKED` (approval or required check missing) | Keeps waiting; the Details panel says why |
| Passed | `BEHIND` (branch out of date, when the repo requires up-to-date branches) | Keeps waiting; press `u` to update the branch |

The queue lives in memory, so quitting prwatch clears it.

## Configuration

| Setting | Default | |
|---|---|---|
| `PRWATCH_INTERVAL` | `30s` | How often to refresh, e.g. `PRWATCH_INTERVAL=10s prwatch` |

Your watch list and org are saved as plain text files in `~/Library/Application Support/prwatch/` on macOS (`~/.config/prwatch/` on Linux): `targets` (one per line) and `base`.

## Development

```sh
go test ./...                 # run the tests
go vet ./...                  # static checks
go build -o bin/prwatch .     # build into bin/ (ignored by git)
```

| File | What's in it |
|---|---|
| `main.go` | Startup: reads settings, runs the app |
| `github.go` | Calls to `gh` and how check results become pass, fail or pending |
| `targets.go` | Reading repo and PR names and links |
| `model.go` | App state: polling, the merge queue, keys, the watch list |
| `view.go` | Drawing the panels and the key bar |

### CI and releasing

Every push to `main` and every pull request runs `gofmt`, `go vet` and the tests with the race detector (`.github/workflows/ci.yml`).

To release, push a version tag of the form `vX.Y.Z`:

```sh
git tag v0.3.0 && git push origin v0.3.0
```

`.github/workflows/release.yml` then tests, builds the binaries, signs a provenance attestation for each and publishes the release, with notes listing the commits since the previous tag. Write descriptive commit messages: they become the release notes.

Actions are pinned to exact commits. Dependabot (`.github/dependabot.yml`) proposes updates weekly, a week after each upstream release, for actions and Go modules.

Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea).
