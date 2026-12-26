# go-nico-list

[Japanese README](docs/README.ja.md) · [Flags](#flags) · [Contributing](CONTRIBUTING.md)

List video IDs from niconico user pages and mylists. Filter by comment count and publication date, then print IDs, watch URLs or a JSON report.

## Install

Download a binary from [GitHub Releases](https://github.com/sh4869221b/go-nico-list/releases) or install from source with Go 1.27 or later.

```sh
go install github.com/sh4869221b/go-nico-list@latest
```

## Usage

Run `go-nico-list [flags] [target ...]` with one or more user or mylist URLs, or supply them from a file or stdin.

```sh
go-nico-list nicovideo.jp/user/12345
go-nico-list https://www.nicovideo.jp/user/12345/video --url
go-nico-list nicovideo.jp/user/1 nicovideo.jp/mylist/12484677 --dedupe
go-nico-list --input-file users.txt --comment 50 --dateafter 20240101
go-nico-list --stdin --json < users.txt
```

### Inputs and filters

- Combine command-line arguments, `--input-file` and `--stdin` in that processing order. Files and stdin take one target per line. Blank lines are skipped. A line exceeding the 1 MiB scanner limit causes an input error.
- Each target must contain `nicovideo.jp/user/<id>` or `nicovideo.jp/mylist/<id>`. The scheme is optional. Bare numbers and paths without the domain are invalid.
- A video must have **more than** the specified number of comments. The default of `0` excludes videos with no comments.
- Both dates are inclusive in UTC. Use `YYYYMMDD` and set `--dateafter` no later than `--datebefore`.

## Output

Results go to stdout. Progress, logs and the run summary go to stderr. Use `--logfile` to redirect only the logs.

| Mode | Output |
| --- | --- |
| Default | One ID per line, e.g. `sm123`, sorted by numeric video ID |
| `--url` | One watch URL per line, e.g. `https://www.nicovideo.jp/watch/sm123` |
| `--no-sort` | Line output as targets finish, with no guaranteed target, page or item order |
| `--json` | One JSON object with input counts, invalid inputs, target results, errors, `output_count` and `items` |

`--dedupe` keeps the first occurrence of each ID before sorting. In streaming line mode, the first copy to reach the writer wins.

### JSON reports

- `--url` has no effect on JSON. With `--no-sort`, the top-level `items` follow input target order. The separate `targets` array is always sorted by type (`mylist`, `user`) and numeric ID. Each target retains its own items even with `--dedupe`.
- JSON uses Go's `encoding/json/v2` defaults. API field names are case-sensitive. Unknown fields are ignored. Duplicate keys, invalid UTF-8 and invalid timestamps cause decode errors.
- Output preserves empty arrays, ends in a newline and leaves HTML-sensitive characters unescaped. Invalid UTF-8 in output strings causes an encoding error before any JSON is written.

### Logs and progress

Progress appears on a terminal by default. `--no-progress` takes precedence over `--progress`. The summary's `output_count` counts complete ID lines or the items in a complete JSON object, even if a later write fails.

Keep the log file separate from the input file and redirected stdin. On Linux and macOS, an interrupt stops a wait for a named pipe to connect. Interrupting the log file wait produces a zero-count summary and, with `--json`, an empty report.

## Exit status

- Successful runs exit with `0`. Invalid targets are logged and skipped. With `--strict`, they also cause a nonzero exit after valid results are printed.
- Fetch errors normally cause a nonzero exit. The command keeps partial results and logs the errors. `--best-effort` suppresses only the fetch error exit status.
- Missing input, invalid options and input or output failures cause a nonzero exit.
- A fetch interrupted by caller cancellation or the caller's deadline counts as an empty success for that target.

## Flags

| Flag | Description | Default |
| --- | --- | --- |
| `--input-file` | Read targets from a file | `""` |
| `--stdin` | Read targets from stdin | `false` |
| `-c, --comment` | Exclude videos with this many comments or fewer | `0` |
| `-a, --dateafter` | First publication date, inclusive | `10000101` |
| `-b, --datebefore` | Last publication date, inclusive | `99991231` |
| `-u, --url` | Print watch URLs in line mode | `false` |
| `--dedupe` | Remove duplicate IDs from the combined output | `false` |
| `--no-sort` | Skip numeric sorting of video IDs | `false` |
| `--json` | Write a JSON report to stdout | `false` |
| `--strict` | Fail on invalid input | `false` |
| `--best-effort` | Ignore only fetch errors when setting the exit status | `false` |
| `-T, --concurrency-targets` | Concurrent input targets (at least 1) | `3` |
| `-P, --concurrency-pages` | Concurrent pages per target (at least 1) | `1` |
| `-H, --concurrency-http` | Command-wide HTTP limit (0 for no additional cap) | `0` |
| `-A, --concurrency-adaptive` | Automatically adjust unspecified concurrency settings | `false` |
| `--rate-limit` | Maximum requests per second (0 disables) | `0` |
| `--min-interval` | Minimum time between requests (0 disables) | `0s` |
| `--timeout` | HTTP client timeout per attempt (positive duration) | `10s` |
| `--retries` | Maximum attempts per page, including the first (at least 1) | `10` |
| `--logfile` | Redirect structured logs to a file | `""` |
| `--http-metrics` | Log aggregate HTTP measurements | `false` |
| `--progress` | Force progress display | `false` |
| `--no-progress` | Disable progress display | `false` |

### Migrating older commands

| Removed name | Replacement |
| --- | --- |
| `--concurrency` | `--concurrency-targets` |
| `-n` | `-T` |
| `--page-concurrency` | `--concurrency-pages` |
| `--http-concurrency` | `--concurrency-http` |
| `--adaptive-concurrency` | `--concurrency-adaptive` |

## Fetching pages and handling errors

The command fetches page 1 first. With a known `totalCount` and parallel page fetching, that count bounds the remaining page range. With `-P 1` or an unknown total, it fetches sequentially until an empty page or HTTP 404. There is no user-configurable page or video limit. Large targets may require many requests.

- `--timeout` applies to each HTTP attempt, including reading the body. A timeout retries the same page within the `--retries` budget. If attempts run out, the command keeps results from earlier pages and reports a fetch error. Use `--retries 1` to stop after the first attempt.
- An incomplete HTTP 200 body, including empty or truncated JSON, triggers another attempt on the same page. A non-200 `meta.status` inside a successful response produces a warning and processing continues.
- HTTP statuses other than 200 and 404 cause a fetch error if attempts run out. HTTP 429 honors `Retry-After`.
- Each successful response body is limited to 8 MiB after automatic gzip decompression. Larger bodies fail with `response body exceeds 8 MiB limit` before decoding, without retrying that page. Overall memory usage can exceed this per-response limit.

### Concurrency and rate limits

With fixed settings, up to `-T` targets can each fetch up to `-P` pages concurrently. Use a positive `-H` to cap HTTP requests across all targets, pages and retries. Each request holds its slot through body close and releases it before retry waits. Negative caps are invalid.

`--rate-limit` and `--min-interval` apply globally, including retries. Both must be nonnegative and the rate must be finite. Extremely low positive rates and oversized `Retry-After` values saturate at the maximum wait (about 292 years). Waits remain cancelable.

## Experimental automatic concurrency

```sh
# Adjust all three layers.
go-nico-list --input-file users.txt -A
# Fix pages at 4 and adjust targets and HTTP.
go-nico-list --input-file users.txt -A -P 4
# Adjust pages only and log decisions.
go-nico-list --input-file users.txt -A -T 3 -H 8 --http-metrics
```

`-A` adjusts concurrency using feedback from this run. The controller starts at 8, grows with sustained healthy demand and backs off under latency or retry pressure. Running workers finish when the limit falls. A 429 pauses new requests command-wide until the retry deadline, then dispatch resumes gradually. Fixed mode retries each request independently.

Explicit `-T`, `-P` and `-H` values fix their respective layers, even when equal to the defaults. Their order relative to `-A` does not matter. The last value for each option wins across long and short forms. With `-H 0`, HTTP is uncapped. A positive `-H` also bounds the worker controller, which starts at `min(8, cap)`. Rate limits still apply.

Short runs or limited work may leave concurrency unchanged. Automatic tuning has no hidden cap or memory or file descriptor guard, and cannot guarantee the fastest setting. It sends no probes and saves no state between commands. See [adaptive concurrency and historical benchmarks](docs/ADAPTIVE_HTTP.md).

## HTTP performance diagnostics

```sh
go-nico-list --input-file users.txt --http-metrics
go-nico-list --input-file users.txt -T 8 -P 4 -H 8 --http-metrics --logfile run.jsonl
```

`--http-metrics` adds one `http_metrics` log event after an initialized run. It reports attempts, dispatched retries, status and error counts, connection reuse, concurrency peaks and timings. With `-A`, it also reports controller decisions. Metrics omit URLs, target IDs and response content. Ordinary logs, stdout, the summary and exit status keep their usual behavior.

Timing percentiles use up to 1,024 recent samples per metric. The p95 and p99 require 20 and 100 samples respectively. Trace intervals overlap, so adding them does not give elapsed time. See [metric definitions and local benchmarks](docs/HTTP_METRICS.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for the project structure, development checks, test commands and release process.
