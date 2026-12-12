# Contributing

## Setup

Use the Go version in [go.mod](go.mod). The help command runs without contacting niconico.

```bash
go mod download
go run . --help
```

## Local development

Format changed Go files with `gofmt -w`. Run these checks before opening a PR.

```bash
go vet ./...
golangci-lint run ./...
go test ./...
go test -race ./...
```

Check for generated changes on a clean implementation commit, in the same order as [CI](.github/workflows/ci.yml).

```bash
go mod tidy
go generate ./...
git diff --exit-code
```

## Focused tests and benchmarks

Command tests use local HTTP servers and check stdout, stderr and returned errors.
The API contract test decodes a fixture from [testdata](internal/niconico/testdata/).

```bash
# Contract fixture decode checks
go test ./internal/niconico -run TestNicoDataContract -count=1

# Fuzz smoke run (short)
go test ./cmd -run=^$ -fuzz=FuzzParseInputTargetNoPanic -fuzztime=10s
go test ./internal/niconico -run=^$ -fuzz=FuzzNiconicoSortNoPanic -fuzztime=10s

# Local benchmarks
go test ./internal/niconico -run=^$ -bench=BenchmarkNiconicoSort -benchmem -count=1
go test ./cmd -run '^$' -bench '^BenchmarkHTTPCommand$' -benchmem -benchtime=10x -count=5
```

See [HTTP metrics](docs/HTTP_METRICS.md) and [adaptive concurrency](docs/ADAPTIVE_HTTP.md)
for the synthetic workloads, reproduction commands and limitations of historical results.

The opt-in E2E test contacts the live API. For an authorized run, replace `12345` with a user ID that has matching videos.

```bash
GO_NICO_LIST_E2E_USER_ID=12345 go test -tags=e2e ./internal/niconico -run TestGetVideoListE2E -count=1
```

## Third-party notices

`THIRD_PARTY_NOTICES.md` is generated during release packaging and is not committed.
To inspect the release notices locally after dependency changes, run the following command.

```bash
bash scripts/gen-third-party-notices.sh
```

The script uses `go-licenses` (pinned in the script) and excludes test-only dependencies by default.
Set `GO_LICENSES_SAVE_PATH` when you also want to save license texts to a directory.
Requires bash and network access.

## Project structure

- [main.go](main.go) resolves the version, handles signals and starts the CLI. The executable also owns the Linux FIFO subprocess.
- [cmd/](cmd/) handles flags, validation, input, target scheduling, output and exit behavior.
- [internal/niconico/](internal/niconico/) handles API requests, pagination, filtering, sorting, retries and HTTP concurrency.
- [internal/logfile/](internal/logfile/) opens log files and manages waits for named pipes.

The code is the source of truth for current behavior. Use tests to check expected
outcomes. Record rationale and constraints that the code cannot express in the
nearest applicable `AGENTS.md`. Use the [root guide](AGENTS.md) for shared guidance.
Track undecided proposals in GitHub Issues.
Keep `WORKLOG.md` local-only (git-ignored); do not commit it.

## Docstring policy

- Add docstrings for all non-test functions, methods, and types.
- Start docstrings with the identifier name and keep them to a single sentence when possible.
- Test functions (`Test*`, `Benchmark*`, `Example*`) are exempt.
- Docstrings for `const`/`var` are optional; add them when intent is non-obvious.

## Pull requests

- Keep diffs small and focused.
- Avoid adding new runtime dependencies without prior discussion.
- Releases are performed by the maintainer.
- CI runs on pull requests to `master` and pushes to `master`.
- `master` is protected by a repository ruleset: changes must go through PRs, require conversation resolution, and pass the required `go-ci` status check.
- CI runs the [local checks](#local-development) and verifies the Windows dependency notice and license.
- Workflow actions are pinned by commit SHA. When upgrading action versions, update the pinned SHAs intentionally.
- After addressing review feedback, request a Codex re-review in chat.
- When using `gh pr create`, always use `--body-file` with `.github/PULL_REQUEST_TEMPLATE.md` to avoid literal `\n` in the description.

## Release process

1. Ensure master is green and up to date.
2. If a versioned milestone is complete, release using the same version number.
3. Create and push a version tag: `vX.Y.Z`.
   - Release tags are protected by a repository ruleset for `refs/tags/v*`.
4. GitHub Actions runs the release workflow, verifying generated files (`go mod tidy`, `go generate ./...`) and running gofmt/go vet/golangci-lint/go test/go test -race.
5. GoReleaser generates `THIRD_PARTY_NOTICES.md` before packaging, publishes the GitHub Release, and uploads artifacts.
6. After the release workflow succeeds, close the milestone.

## Branch strategy

- Use `master` as the only long-lived branch.
- Create short-lived branches (e.g. `feature/*`) and merge via **squash PR** into `master`.
- Tags for releases (`vX.Y.Z`) are cut from `master`.

## Review criteria

- CI must be green.
- If behavior changes, add or update tests; otherwise explain why in the PR.
- If user-facing behavior changes, update `README.md` and `docs/README.ja.md` together.
- If dependencies change, run `go mod tidy`.
- Breaking changes must be called out in the PR and docs.

## Commit messages

- Use `type: summary` (Conventional Commits style), e.g. `fix: handle empty output`.
- Allowed types: `feat`, `fix`, `docs`, `ci`, `chore`, `refactor`, `test`, `build`.
- Keep the summary on the first line.
- For complex changes (multiple files or behavior changes), add a blank line, then details from line 3 onward.
- When Codex is used, add the trailer line: `AI-Assisted: Codex`.

Example:

```
refactor: split client package

- move fetch/retry/sort into internal/niconico
- update tests to match new entry points
```

## Reporting issues

Please use the issue templates and include:

- your OS / shell
- tool version (`go-nico-list --version`)
- the exact command you ran
- whether the issue is reproducible
- expected vs actual behavior
- any relevant logs (stderr or `--logfile` output)

## Issue status labels

Use status labels to separate confirmed items from open questions:

- `confirmed`: use when the owner decides the issue is confirmed.
- `needs-decision`: use when the idea is not finalized yet.
- `needs-clarification`: use when more information is required from the reporter, and remove it once clarified.
