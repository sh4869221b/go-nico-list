# go-nico-list

## Source of truth

The code is the source of truth for current behavior. Read the relevant
implementation and use its tests to check expectations. If a document
disagrees with the code, verify the behavior before deciding what to change.

Keep decisions that code cannot convey in the nearest applicable `AGENTS.md`.
Examples include reasons for compatibility constraints, external obligations
and how to evaluate a change. Keep shared guidance here. Do not maintain a
parallel specification or copy flags, defaults, algorithms or schemas into
these guides.

## Scope and ownership

Read the guides for the directories you change. This project is a CLI for
listing niconico video IDs. A UI, persistence, authentication, configuration
files and runtime localization are outside its current scope.

- Keep process-level concerns such as signal handling and the Linux FIFO
  subprocess in the executable so embedded callers control their own process.
- [cmd](cmd/AGENTS.md) owns Cobra, input, target scheduling, output and exit behavior.
- [internal/niconico](internal/niconico/AGENTS.md) owns API data, pagination,
  filtering, raw ID sorting, retries and HTTP concurrency control.
- [internal/logfile](internal/logfile/AGENTS.md) owns log file opening and FIFO waits.
  Consult it for changes to `log_fifo_linux.go` as well.
- [.github/workflows](.github/workflows/AGENTS.md) covers CI, release packaging
  and the connection between `.goreleaser.yaml` and `scripts/gen-third-party-notices.sh`.

## Change boundaries

- Get explicit approval before implementing a change to user-visible behavior
  or package responsibilities. Describe the proposed change in the discussion.
  Track undecided proposals in GitHub Issues.
- Preserve CLI and API behavior during refactors. For user-facing changes,
  update `README.md` and `docs/README.ja.md` together. Keep the root README
  and all AGENTS files in English. Usage guides and benchmark reports are
  reference material.
- Get approval before adding runtime dependencies. Follow the docstring policy
  in [CONTRIBUTING.md](CONTRIBUTING.md) for non-test Go types, functions and methods.
- Keep `WORKLOG.md` local and in English. Never commit it, agent state, caches
  or the release-generated `THIRD_PARTY_NOTICES.md`.

## Verification

- Format changed Go files with `gofmt -w <files>`. Update tests for behavior
  changes. Use finite `httptest.Server` responses and deterministic synchronization.
  See `CONTRIBUTING.md` for optional fixture, fuzz, benchmark and live E2E commands.
- Use local synthetic workloads for HTTP performance work. Live API measurements,
  publication and merging each require separate authorization.
- After changes run `go vet ./...`, `go test ./...` and `go test -race ./...`.
  Review the diff and results. Before a PR also run `golangci-lint run ./...`
  and check generated drift on a clean implementation commit with
  `go mod tidy`, `go generate ./...` and `git diff --exit-code`, in order.

## Delivery when requested

- Follow the commit conventions in `CONTRIBUTING.md`, including the
  `AI-Assisted: Codex` trailer. Use short-lived branches and squash PRs into
  `master`. Never push directly to `master` or rewrite release tags.
- Open the PR after the initial implementation commit with `gh pr create --body-file`.
  Keep every section of `.github/PULL_REQUEST_TEMPLATE.md`. Append each correction
  to the fix log and submit the full body with `gh pr edit -F <file>`.
- Clarify ambiguous findings with numbered questions. After fixes, rerun the
  affected checks and request Codex re-review in chat.
- For multiple PRs, open all before the final checks and merges. Unless explicitly
  told to skip waiting, use `gh pr checks --watch`. Resolve conversations and
  ensure required checks pass before non-interactive `gh pr merge --squash`.
- Follow the maintainer release process in `CONTRIBUTING.md`. Match the completed
  milestone version and close it only after the release workflow succeeds.
