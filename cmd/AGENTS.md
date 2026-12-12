# CLI compatibility

- Scripts consume stdout directly. Keep diagnostics off that stream and
  treat JSON field names, empty values, ordering and summary counts as public
  interfaces. Preserve fields even if this program never reads them back.
- Embedded callers handle returned errors themselves. Keep process exit and
  error printing at the executable boundary to avoid duplicate messages.
- Preserve the distinction between an omitted option and an explicit default.
  Scripts can pin one concurrency layer while accepting automatic changes to
  others. Do not restore removed aliases, especially the former HTTP-only
  option, which would silently change the scope of tuning.
- An input and log destination can refer to the same file through different
  paths or redirected stdin. Keep the checks around opening files to prevent
  the command from consuming its own logs.
- Respect ownership on cancellation. Caller-supplied I/O can remain blocked
  outside the command's control. Avoid leaking command-owned work or losing
  completed batches when the output writer is still available.

## Verification

Use `root_test_helpers_test.go` to check stdout, stderr and returned errors
separately. Decode JSON and compare unordered lines as multisets. Concurrent
fetches make log order and the first observed failure unreliable assertions.
For output changes, include partial writes and flush errors when relevant.

For HTTP performance comparisons, measure from command construction through
final output. Separate short, worker-limited, saturated and overload/recovery
cases. Report public CLI runs separately from synthetic controller settings
and historical results. For metrics overhead, compare before/after and
metrics off/on over five runs per setting. Report noise and allocations and
investigate median overhead above 5% on stable workloads.
