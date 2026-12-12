# API compatibility and HTTP tuning

- External payloads define the decoding contract. Retain JSON fields even
  when filtering does not use them. When that contract changes, update
  `testdata/` and `nico_data_contract_test.go` together.
- Treat API totals as scheduling hints. They can be too large to allocate
  from, and absent totals give no basis for speculative requests. A page
  discarded by local filters says nothing about the next page.
- Parallel fetches must preserve the results a sequential reader would see.
  Test out-of-order completion with an earlier terminal page and a later
  failure. Use controlled responses and injected clocks for timing tests.
- A response still consumes HTTP resources while its body closes. Check
  slow closes, cancellation and retry waits when changing admission. Keep
  blocking I/O, sleeps, logging and diagnostic sorting outside controller locks.
- Keep metrics aggregate and bounded. Never retain URLs, IDs, headers,
  credentials or response content in diagnostics. Overlapping trace intervals
  cannot be added to reconstruct elapsed time.

## Adaptive concurrency

Use actual command traffic for feedback. Extra probes and persistent learning
would change service load and make one run affect the next. Avoid hidden caps,
resource heuristics and tuning flags without a separate decision. Automatic
tuning cannot guarantee an optimal rate or prevent resource exhaustion.

Validate controller decisions first, then exercise the CLI under fixed and
adaptive settings using the [command comparison guidance](../../cmd/AGENTS.md).
The [historical measurements](../../docs/ADAPTIVE_HTTP.md) used different
worker scheduling. They cannot justify changing defaults, claiming a speedup
or declaring performance acceptance for the current implementation.
