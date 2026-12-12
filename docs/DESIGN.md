# Design: go-nico-list

This document summarizes the behavior required for a coding agent to reproduce the same program.

## Purpose and Scope
- Purpose: Provide a CLI that fetches video IDs from niconico user pages and mylists, filters them, and outputs the list.
- In scope: fetching, filtering, sorting, output, error handling, tests.
- Out of scope: UI, persistence, auth, config files, i18n.

## Architecture

```
main.go
  └─ cmd.NewRootCommand(cfg, deps).ExecuteContext(ctx)
        ├─ RootConfig (flag values and defaults)
        ├─ RootDeps (IO, logger, progress bar, file openers)
        └─ runRootCmdWithConfig (runner)
              └─ internal/niconico (domain: fetch/retry/sort)
```

### Refactoring guardrails
- Behavior and output must remain identical during refactors.
- Refactors only change internal structure (function boundaries, helpers, file splits).
- CLI/user-facing flags, outputs, logs, exit codes, and progress behavior are unchanged.
- Domain API behavior (filters, pagination, retry/ratelimit semantics) is unchanged.

### Responsibilities
- `main.go`:
  - Resolve version (build info / ldflags).
  - Execute the root command with a signal-aware context and supply the CLI's FIFO log opener.
- `cmd/`:
  - `NewRootCommand(cfg, deps)` constructs the root command with injected `RootConfig` and `RootDeps`.
  - `RootConfig` holds all flag values and runtime defaults.
  - `RootDeps` provides external dependencies (stdout/stderr, logger, file openers, progress bar factory, terminal detection) for testability.
  - `runRootCmdWithConfig` is the runnable entry point that uses the config and deps.
  - Input validation (`concurrency-targets`, `retries`, dates).
  - Progress to stderr, results to stdout.
  - Output formatting (`--url`) and JSON payload assembly.
  - Call into `internal/niconico` and aggregate results.
- `internal/niconico/`:
  - API response types (`nico_data.go`).
  - Fetch entry points in `client.go`, pagination and filtering in `collection.go`, retry handling in `retry.go`, and raw ID sorting in `sort.go`.

## Documentation
- `README.md` remains at the repository root.
- `docs/README.ja.md` holds the Japanese README.
- `docs/DESIGN.md` is the canonical design overview.
- `CONTRIBUTING.md` remains at the repository root.

## Input and Output

### Input
- Arguments: `nicovideo.jp/user/<id>` or `nicovideo.jp/mylist/<id>` URL (scheme optional).
  - An input may contain an embedded target. Match the first `nicovideo.jp/user/` followed by 1 to 9 ASCII digits, or otherwise the first `nicovideo.jp/mylist/` followed by 1 to 12 ASCII digits.
  - Keep leading zeros and take only the first 9 or 12 digits of longer IDs.
  - Domain-less paths and plain digits are treated as invalid inputs.
  - Input lines read from `--input-file` or `--stdin` are limited to 1 MiB per line (`bufio.Scanner` limit); longer lines return an input read error.
- Flags:
  - `--comment` (default `0`): minimum comment count.
  - `--dateafter` (default `10000101`) / `--datebefore` (default `99991231`): `YYYYMMDD`.
    - Parsed by `time.Parse("20060102", ...)` (UTC).
    - `dateafter` must be on or before `datebefore`.
  - `--url` (default `false`): output formatting.
  - `-T, --concurrency-targets` (default `3`): concurrently fetched input targets.
  - `-P, --concurrency-pages` (default `1`): concurrent page requests per target. In fixed mode without an HTTP cap, total in-flight requests are roughly `--concurrency-targets * --concurrency-pages`.
  - `-H, --concurrency-http` (default `0`): command-wide HTTP cap; zero means no additional cap.
  - `-A, --concurrency-adaptive` (default `false`): automatically adjust unspecified target/page/HTTP concurrency.
  - `--rate-limit` (default `0`): maximum requests per second (finite non-negative float; `0` disables).
  - `--min-interval` (default `0s`): minimum interval between requests (`0` disables).
  - `--timeout` (default `10s`): HTTP client timeout.
  - `--retries` (default `10`): retry count.
  - `--no-sort` (default `false`): skip sorting the flattened output list for faster output.
  - `--logfile` (default `""`): log file path (empty = stderr, set = file output).

### Output
- stdout: list of video IDs, optionally prefixed by `https://www.nicovideo.jp/watch/` when `--url` is set.
  - Lines are joined by `"\n"` and printed with a trailing newline (`fmt.Fprintln`).
  - If no IDs are retrieved, stdout prints **nothing**.
  - Duplicate IDs are **not deduplicated**.
- stderr: progress bar (log output switches to file when `--logfile` is set).
- Invalid userIDs only produce a warning and do not fail; valid IDs (if present) still output results.

## CLI additions (v0.22.0)
- Input sources:
  - `--input-file <path>` and/or `--stdin` read newline-separated inputs.
  - An input file or redirected stdin must be distinct from the log file, including when paths resolve through links. Once a conflict is detected, writes to that log file stop.
  - On interruption, the command stops taking new input and joins its cancelable input-file work before returning. A caller-supplied reader or opener can outlive the command if it blocks. Buffered output includes a valid target already read while waiting for a worker slot as an empty result. Streaming output drains completed batches while its writer is still available.
  - macOS FIFO input uses `select` to observe writer EOF. File descriptors outside its `fd_set` range use the platform's ordinary file open.
  - On Linux, the CLI starts the FIFO subprocess from the running image via `/proc/self/exe`. It resolves the log path in the parent and passes an `O_PATH` descriptor for the FIFO, including when the path refers to a parent descriptor such as `/dev/stdout`. The subprocess keeps a writer registered while it waits and returns the open writer over a Unix socket. Cancellation stops and reaps that subprocess without opening a reader on the FIFO. Cancellation while waiting for the logfile reports zero counts and emits a JSON report with empty results in JSON mode.
  - macOS, the embedded command, and Linux environments without the required procfs access or subprocess support retry the nonblocking open. Very brief readers can be missed in this mode.
- Validation and exit codes:
  - `--strict` returns non-zero if any invalid input is present (even if other inputs succeed).
  - If `--strict` and `--best-effort` are both set, **`--strict` takes precedence**.
  - `--best-effort` exits 0 even when fetch errors occur, while still logging errors.
- Output behavior:
  - Normal line output sorts IDs by numeric video ID.
  - `--dedupe` removes duplicate IDs **before** sorting/output. In unordered `--no-sort` line output, the first occurrence that reaches the writer is kept.
  - `--no-sort && !--json` uses an unordered streaming path: input target order, page order, and API item order are not guaranteed. Fetched batches are written by a single stdout writer as they arrive.
  - Each target is fetched without a user-configurable page or video cap and continues to the API's natural termination condition.
  - Uncapped collection preserves the filtering, ordering, JSON, summary, error, partial-result, retry/rate-limit, and cancellation contracts described below.
  - Run summary is emitted to stderr after processing (even on non-zero exit codes).
    - Format: `summary inputs=<n> valid=<n> invalid=<n> fetch_ok=<n> fetch_err=<n> output_count=<n>`.
    - `output_count` counts IDs whose complete lines reached stdout. For JSON it counts the IDs in the complete object, or zero if the object could not be fully written. Both paths flush a supplied `*bufio.Writer` and propagate its errors.
  - JSON processing uses `encoding/json/v2` defaults without v1 compatibility options (Go 1.27 or newer).
    - API field names match JSON tags exactly; unmatched fields are ignored. Duplicate object names, invalid UTF-8 and invalid timestamps are decode errors. JSON null resets the corresponding Go value; missing/null/empty item lists yield an empty page.
    - JSON output retains its schema, non-null empty arrays and trailing newline. HTML-sensitive characters and U+2028/U+2029 are emitted without extra escaping. Encoding errors (including invalid UTF-8 in input/error strings) return a non-zero result and write no JSON payload; stderr still receives the run summary. Decode-error text follows v2 and can appear in partial-result error fields.
  - `--json` emits a minimal schema to stdout (single JSON object; line output is disabled).
    - Summary still prints to stderr.
    - Schema:
      - `inputs`: `{ "total": n, "valid": n, "invalid": n }`
      - `invalid`: list of invalid input strings
      - `targets`: list of `{ "type": "user|mylist", "id": "<id>", "items": ["sm1"], "error": "" }`, sorted by `type` then numeric `id` ascending
      - `errors`: list of fetch error messages (order is nondeterministic)
      - `output_count`: count of `items` after dedupe (if enabled)
      - `items`: flattened list of IDs (raw `sm*` IDs; `--url` does not affect JSON)
- Progress:
  - Progress output is auto-disabled on non-TTY stderr.
  - `--progress` forces progress on even when stderr is not a TTY.
  - `--no-progress` always disables progress output and takes precedence when both flags are set.

## Flow
1. `cmd/input_target.go` extracts the target type and ID from each input.
2. For each target, a goroutine calls `internal/niconico.GetVideoList` (user) or `internal/niconico.GetMylistVideoList` (mylist).
3. For normal output, aggregate raw IDs, optionally dedupe and sort them, apply optional URL formatting, then print to stdout.
4. For `--no-sort && !--json`, stream fetched batches through a single stdout writer and apply `--dedupe` there.

## Errors and Exit Codes
- Validation errors (`concurrency-targets`/`retries`/`timeout`/date format): **non-zero exit**.
  - Print **only the error message** to stderr; no usage output.
- If any fetch errors occur: **log all errors** to the log destination and still output any retrieved IDs, exit **non-zero**.
  - Errors include HTTP/IO/JSON failures from fetch operations.
  - Log order is **nondeterministic** due to concurrency.
  - The command returns **one** fetch error (the first observed); which error is returned is **nondeterministic** due to concurrency.
  - Cobra prints that error message to stderr even when `--logfile` is set.
- If all fetches succeed: output results to stdout (exit 0).
  - `context.Canceled/DeadlineExceeded` during fetch is treated as a successful empty result; the command may exit 0 with partial or no output.

## Core Logic

### Fetch (`internal/niconico.GetVideoList`, `internal/niconico.GetMylistVideoList`)
- Endpoints:
  - User: `https://nvapi.nicovideo.jp/v3/users/<userID>/videos?pageSize=100&page=<n>`
  - Mylist: `https://nvapi.nicovideo.jp/v2/mylists/<mylistID>?pageSize=100&page=<n>`
- Request headers:
  - `X-Frontend-Id: 6`
  - `Accept: */*`
- Pagination is uncapped and follows the API's natural termination conditions.
- When `totalCount` is present, page 1 determines the bounded page range and later pages use bounded page concurrency: the automatic budget unless `--concurrency-pages` is explicitly fixed, or the existing fixed setting without automatic mode.
- When `totalCount` is unavailable, pages are fetched sequentially until an empty page or HTTP 404; page-level concurrency does not apply.
- Filters:
  - `comment > commentCount`
  - `registeredAt` >= `dateafter`
  - `registeredAt` <= `datebefore` (inclusive via an exclusive upper bound: `registeredAt < beforeDate.AddDate(0,0,1)`)
- An empty page or HTTP 404 stops fetching and returns the IDs accumulated so far.
- `context.Canceled/DeadlineExceeded` returns empty result without error.
- Successful response bodies are limited to 8 MiB (8,388,608 bytes), after automatic HTTP gzip decompression. Read at most the limit plus one byte; reject larger bodies before JSON decoding with `response body exceeds 8 MiB limit`, close the body and propagate a fetch error without retrying the successful HTTP status. This applies to user and mylist pages regardless of Content-Length or chunked transfer. Existing partial-result, cancellation, metrics and best-effort behavior applies. This bounds individual body buffering, not total process memory or JSON-decoding allocations.
- HTTP 200 responses with `meta.status != 200` are logged as warnings and treated as successful responses.
- Returned IDs are raw `sm*` values (no output-formatting prefix).
- On errors during fetch, return partial results plus error (caller logs and continues).

### Retry (`internal/niconico.retriesRequest`)
- Retry on anything other than HTTP 200/404.
- For an HTTP 200 page, retry the same URL if the body read reports unexpected EOF or the JSON decoder reaches the end of input before a complete value. These attempts share the existing `--retries` budget and backoff with transport and HTTP status failures. Return the final error when the budget is exhausted. Other decode errors and oversized bodies remain terminal.
- When retries are exhausted and the final status is not 200/404, return an error and do not return a closed body.
- Exponential backoff starting at `100ms`, max `30s`, including arbitrarily large retry counts.
- Skip backoff sleep after the final attempt; backoff sleep is canceled by `ctx.Done()`.
- Apply global rate limiting before each request (including retries).
- Rate intervals beyond the `time.Duration` range saturate at its maximum; a small positive rate must never disable pacing.
- When both `--rate-limit` and `--min-interval` are set, use the stricter limit (max of `min-interval` and `1/rate-limit`).
- On HTTP 429 with `Retry-After`, wait for the longer of `Retry-After` and the computed backoff/interval delay. Values beyond the maximum representable duration saturate at that duration and the wait remains cancelable.

### Sort (`internal/niconico.NiconicoSort`)
- Sort raw `sm*` IDs by numeric part in ascending order.

## Concurrency
- Canonical concurrency options share the `--concurrency-` prefix: `--concurrency-targets` (`-T`, default `3`), `--concurrency-pages` (`-P`, default `1`), `--concurrency-http` (`-H`, default `0`), and `--concurrency-adaptive` (`-A`, default `false`). The first three identify a layer; `adaptive` selects automatic tuning across all three layers.
- Preserve the all-layer automatic tuning behavior introduced in #322. Explicit target/page/HTTP values fix only their own layer, including values equal to defaults. Unspecified layers remain automatic; an explicit HTTP zero disables HTTP admission capping while unspecified workers still adjust. Flag order does not change layer override precedence.
- Remove the former long names `--concurrency`, `--page-concurrency`, `--http-concurrency`, and `--adaptive-concurrency`; they return unknown-flag errors. No compatibility aliases are retained. Remove the former `-n` shorthand. Concurrency shorthands use uppercase scope/policy initials: `-T` for targets, `-P` for pages, `-H` for HTTP, and `-A` for adaptive mode. Repeated settings use the last value, including explicit boolean `false`.
- Runtime explicit-setting detection uses canonical flag names and recognizes `-T`, `-P`, and `-H` as explicit values for their corresponding layers. Preserve explicit overrides even when the value equals its default.
- The removed HTTP-only `--adaptive-http-concurrency` flag remains unknown. Do not recreate an HTTP-only adaptive switch or map it to all-layer tuning, because the scope would change.
- Keep existing `RootConfig` fields and domain APIs. Validation errors refer to canonical names. Update the English/Japanese READMEs and adaptive concurrency examples with canonical names, migration mappings and all-layer/per-layer precedence.
- Extend existing deterministic command tests to cover canonical names, rejection of removed names, default-equal overrides, all four uppercase shorthands, HTTP zero/positive overrides, boolean false, repeated settings, and help/defaults. Preserve existing cancellation, pagination, retry, output and metrics regression coverage.
- Target and known-total page schedulers enforce fixed or automatic worker budgets and respond to context cancellation. Automatic workers start lazily and drain on shrink; target/page waiting demand is visible to the shared HTTP feedback controller.
- Aggregated `[]string` is guarded by a mutex.
- Progress bar updates are serialized for race safety.

## Logging
- JSON logger via `slog`.
- Log all fetch errors; duplicates are **allowed**.
- With `--logfile`, switch logging destination to file:
  - `os.OpenFile` with `O_APPEND|O_CREATE|O_WRONLY`, permissions `0644`.
  - Failure to open the file is a non-zero error; the error is printed to stderr by Cobra (no logger output).

## Version
- `main.go` resolves `Version` and passes it to `cmd.Version`.
- `NewRootCommand` sets Cobra's version before execution.

## Tests
- CLI tests are split into focused files with shared helpers in `cmd/root_test_helpers_test.go`:
  - `cmd/root_validation_test.go` (flag validation).
  - `cmd/root_output_test.go` (stdout output and formatting).
  - `cmd/root_progress_test.go` (progress bar behavior).
  - `cmd/root_log_test.go` (logfile and logger setup).
  - `cmd/root_input_test.go` (input parsing and streaming).
  - `cmd/root_json_test.go` (JSON output assembly).
- Domain tests: `internal/niconico/client_test.go` (fetch/retry/sort).
- Contract test: `internal/niconico/nico_data_contract_test.go` validates fixture JSON decode into `NicoData`.
- Fuzz tests: `internal/niconico/fuzz_test.go` and `cmd/root_fuzz_test.go` ensure sorting/url parsing paths do not panic.
- E2E test (opt-in): `internal/niconico/e2e_test.go` is gated by `//go:build e2e` and `GO_NICO_LIST_E2E_USER_ID`.
- Benchmark (opt-in): `internal/niconico/benchmark_test.go` provides a `NiconicoSort` baseline (`go test -bench`).

## Release process (CI)
- The main CI workflow runs on pull requests to `master` and pushes to `master`.
- `master` is enforced by a repository ruleset: pull-request-only updates, required conversation resolution, and required `go-ci` status checks.
- The main CI workflow verifies generated files (`go mod tidy`, `go generate ./...`).
- The main CI workflow runs quality gates (gofmt, go vet, golangci-lint, go test, go test -race).
- Release is triggered by pushing a `vX.Y.Z` tag to GitHub.
- Release tags (`refs/tags/v*`) are governed by a repository tag ruleset to restrict creation/update/deletion.
- The release workflow verifies generated files (`go mod tidy`, `go generate ./...`).
- The release workflow runs quality gates (gofmt, go vet, golangci-lint, go test, go test -race).
- `THIRD_PARTY_NOTICES.md` is generated by `scripts/gen-third-party-notices.sh` during release packaging.
  - The script uses `go-licenses report` across the release operating systems and excludes test-only dependencies by default.
  - `GO_LICENSES_SAVE_PATH` can be set to export license texts with `go-licenses save`.
- Workflow actions are pinned to commit SHAs to reduce supply-chain risk from mutable action tags.
- GoReleaser builds and publishes artifacts for supported OSes.

## Branch strategy
- Use `master` as the only long-lived branch.
- Create short-lived branches (e.g. `feature/*`) and merge via **squash PR** into `master`.
- Releases are tagged from `master` (`vX.Y.Z`).

## Change Guidelines
- Do not mix CLI and domain logic.
- Keep `cmd` limited to IO and parameter handling.
- Keep tests aligned with external API behavior changes.

## HTTP measurement and fixed command-wide admission (#300)

- `--http-metrics` (default false) emits one aggregate `http_metrics` JSON log event after initialized command execution finishes, to stderr or the existing `--logfile`. Pre-initialization validation/logger failures produce no event. Normal stdout, JSON schema, summary, progress and exit behavior are unchanged.
- `--concurrency-http N` defaults to 0 (no additional HTTP cap); negative values fail validation. An explicit positive value fixes reservations shared across all user/mylist, target/page, normal/JSON/unordered and retry paths in one command, including automatic mode. HTTP admission is automatically adjusted only with the separate opt-in mode below and no explicit HTTP value.
- A command-owned domain control object provides admission, worker budgets and optional observations; no process-global controller or new dependency is used. Filtering, natural termination and partial/canceled result contracts remain intact.
- Backoff/Retry-After waits occur without an HTTP reservation. Admission precedes rate-limit waiting, so rate grants do not accumulate while queued for a cap. Preserve the stricter rate/min-interval and retry deadlines without double waiting; relative reservation order across concurrent requests is not guaranteed. Existing rate reservation cancellation behavior is retained.
- Hold a reservation until response body Close returns, including 200, 404, retry statuses, read failures and cancellation; release once. JSON decode occurs after release. Close errors remain observational and do not change existing error behavior.
- Admission is FIFO and context-aware. Internal limit updates drain existing reservations on shrink without canceling them; reservations never exceed the original positive hard maximum. Fixed mode does not change the limit automatically.
- An application attempt is one actual `http.Client.Do` invocation; retries count only dispatched subsequent attempts. Redirect/transport-internal attempts are excluded from that counter; trace connection events are separate. Logical pages, successful pages and page errors are counted independently.
- Observe status classes (including 200/404/429/5xx), transport/body/close/decode errors, cancellation, body bytes, actual in-flight/peak/time-weighted mean, pending/reserved peaks, and execution elapsed time. Error counters may overlap. A successful HTTP header alone does not establish a successful page.
- Service time and actual in-flight cover Do through body close/transport cleanup. Observe semaphore, rate and backoff waits separately; these and decode are excluded from service time. Body read/close, connection acquisition, DNS, connect, TLS and first-byte trace intervals overlap; do not add them to infer wall time. Trace state is per application attempt and synchronized.
- Timing distributions use at most 1024 recent samples per metric, with cumulative totals and separate window counts. They are recent-window rather than all-run quantiles. Suppress p95 below 20 samples and p99 below 100. Do not store URLs, IDs, headers, credentials or body contents. Metrics collection and diagnostic presentation are separate.
- Both options disabled preserve the original request path without trace buffers or wrappers. Fixed cap alone does not enable full diagnostics.
- Verification uses local synthetic servers only, five-run before/after and metrics-off/on comparisons, short and supplied workloads, exact deterministic output or unordered ID multisets, cancellation/body-close/retry/rate tests and race checks. Investigate a stable-workload median overhead above 5% and report noise and allocations; do not claim an adaptive speedup. Live API measurements and publication require separate authorization.


## Adaptive concurrency

- `--concurrency-adaptive` is the opt-in switch for automatic target, per-target page, and command-wide HTTP concurrency. The former HTTP-only option and constructor remain removed; no alias for that removed option or wrapper for that constructor is retained.
- Explicit `--concurrency-targets` (including `-T`), `--concurrency-pages`, and `--concurrency-http` values fix only the corresponding layer. Detect explicit flags even when they equal defaults and regardless of flag order. Explicit HTTP zero preserves unlimited HTTP admission. Without automatic mode, existing defaults and fixed behavior remain unchanged.
- A shared HTTP feedback controller supplies the unspecified target/page layers with a positive changing worker budget. Worker gates follow the controller budget directly; blocked schedulers contribute pending demand without adding workers above the budget. Start workers lazily, wake schedulers on budget changes, and drain existing work on shrink. Fixed HTTP admission still permits feedback to tune unspecified workers. Preserve rate/min-interval, shared 429 cooldown, output, partial-result and cancellation behavior.
- Automatically parallelize only the bounded remaining pages discovered from `totalCount`. Unknown totals remain sequential until empty/404, with no speculative fetches. Explicit page concurrency 1 retains its existing sequential termination behavior.
- Controller policy below remains the basis for shared HTTP feedback. Automatic mode cannot guarantee a mathematical optimum, faster short commands, or prevention of OS resource exhaustion.

### HTTP feedback policy (#301)

- `--concurrency-adaptive` defaults to false. With automatic mode and no explicit HTTP flag, HTTP admission follows a positive changing feedback limit with no configured hard maximum. Explicit HTTP zero disables the admission cap, while an explicit positive value fixes HTTP admission and sets the feedback controller maximum for unspecified workers. Negative values fail validation. Fixed/unlimited behavior remains unchanged when automatic mode is disabled.
- Share one feedback limit across unspecified target/page/HTTP layers, preserving explicit layer values and user rate/min-interval settings. The feedback minimum is 1; initial limit is 8 without a configured maximum, or `min(8, explicit positive HTTP value)`. No public tuning knobs or persistent learned state are added.
- A small deterministic state machine consumes explicit times and bounded per-attempt observations. It increases gradually only after healthy windows with sufficient samples, queued work and actual HTTP utilization. Low samples, low worker supply, rate limitation and recovery cause holds. Sustained relative latency or eligible error pressure reduces the limit; one slow request does not cause a decrease.
- Controller observations are independent of optional full diagnostics. Successful HTTP service ends after complete body read and close and excludes admission/rate/backoff/decode. 404, caller cancellation, unrelated 4xx and decode errors are not congestion; client timeout while the caller context is live remains an eligible error. Preserve existing retry and result/exit-code contracts.
- Observe 429 at header receipt before body close. In adaptive mode only, reduce once per congestion generation and extend a shared pause for new dispatches to honor Retry-After and applicable retry/backoff deadlines. Drain already-dispatched work without forced cancellation. Retry/cooldown waits hold no HTTP reservation; already admitted rate-waiters recheck the shared gate before dispatch. Resume gradually, with fresh healthy evidence required before growth.
- Preserve independent rate/min-interval constraints. Shared cooldown, retry eligibility and recovery pacing are deadlines combined without reapplying whole delays. Do not accumulate pre-pause dispatch permissions for a burst after reopening.
- Attempts carry a controller generation. Stale completions retain diagnostics but cannot immediately earn growth or repeatedly reduce the same congestion wave. Keep the successful-latency reference from drifting upward through congestion; permit explicit stable rebaselining at the minimum after a sustained latency change.
- State and decision history are bounded; no probing requests, background learning or extra permanent goroutines. Context cancellation unblocks all admission/cooldown waits. Locking must not encompass HTTP, body close, sleep, logging or diagnostic snapshot sorting.
- Extra output remains gated by `--http-metrics`; adaptive state, reasons, window sample counts and decisions extend the existing final aggregate. Keep stdout/JSON, summary, progress, filters, natural termination, partial results and strict/best-effort precedence unchanged.
- Validate the pure controller first, then all runner integrations and synthetic fixed/adaptive comparisons. Coefficients are internal and evaluated against startup-through-output behavior, sufficiently supplied and supply-limited work, overload/recovery and short commands. Do not claim an optimum or change defaults from a favorable isolated sample. Live API load and any subsequent PR merge require separate authorization.
- Current internal coefficients: 24 eligible attempts per count window, at least 20 successful samples for p95, a one-second evaluation opportunity, and a 25ms minimum ordinary decision interval. At limits of 16 and above, growth waits at least 40ms after a resize. Neutral completions count diagnostically but do not consume the eligible sample budget. Sparse evidence can remain open within `max(1s, 2*service, 40*service/current)` freshness, using the maximum of baseline, prior-window and current-window observed service; expire before adding a post-idle sample.
- Healthy growth normally requires two consecutive windows, current queued work (HTTP or blocked target/page schedulers), completion-sampled actual utilization at least 80%, and rate wait at most 10% of aggregate service-plus-rate time. Increase by 1 below limit 8 and by up to 4 otherwise. Two windows above 1.5 times baseline p95, or at least four overloads representing at least 10% of at least 20 eligible attempts, can halve the limit. A single outlier cannot satisfy these rules.
- After a protective decrease, remember the previous limit for this command. Recover toward one growth step below it, shortening the last step if necessary. Before returning to the previous limit, require as many consecutive healthy windows as the current limit at 4–7, and eight at 8 or more. Clear the remembered limit on crossing it or replace it on fresh pressure. This delays repeated congestion without imposing a hard ceiling or delaying recovery from the lowest limits.
- Smooth healthy downward baseline changes with weight 0.2; never ratchet upward during pressure. Four stable, error-free floor windows within 10% permit deliberate rebaselining after a persistent latency change. Existing work supplies all samples.
- Adaptive retry eligibility is anchored at response headers for retry statuses, including body-close time in the wait deadline instead of reapplying the delay afterward. Transport-error retry eligibility begins after cleanup. A separate pause epoch invalidates rate grants even when a stale 429 extends a pause without changing the controller generation.
- After a 429 pause, pace the first current-limit dispatches at baseline/current clamped to 25–250ms, while independently respecting the user's stricter rate/min-interval. With automatic HTTP admission, current in-flight work must be below the shrunken limit before a previously granted reservation starts new HTTP work. Explicit HTTP admission remains fixed or unlimited; unspecified worker budgets still follow the feedback decrease.

- Automatic mode without an explicit HTTP value retains a positive changing admission limit with no configured maximum. Explicit HTTP zero removes the admission cap while retaining worker feedback. Preserve conservative growth, rate limits, Retry-After and drain-on-shrink. No hidden numeric operational ceiling, probing requests or maximum-sized allocations are introduced. Represent absent maxima as zero in aggregate diagnostics; integer representability is an implementation boundary and growth must never wrap.
- Actual HTTP work remains limited by supplied target/page workers. The FIFO queue holds only actual waiting workers; samples and decision history stay fixed-size. Existing eligible-error and latency feedback may reduce pressure but cannot guarantee prevention of process/OS memory or descriptor exhaustion. No automatic memory-limit changes, platform-specific resource monitor or new resource-pressure heuristic is introduced by this change.
