package cmd

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// BenchmarkManyTargetsCommand isolates the command pipeline on a fixed local
// workload of 611 inputs, four responses per target, and 97,760 raw IDs.
// Timed iterations include command construction, fetch, output and summary;
// fixture preparation and exact multiset checks are outside the timer.
func BenchmarkManyTargetsCommand(b *testing.B) {
	const targets, pages, perPage = 611, 4, 40
	payloads := make(map[string]string, targets*pages)
	args := make([]string, 0, targets)
	want := make([]string, 0, targets*pages*perPage)
	for target := 1; target <= targets; target++ {
		mylist := target%2 == 0
		path, input := fmt.Sprintf("/users/%d/videos", target), fmt.Sprintf("nicovideo.jp/user/%d", target)
		if mylist {
			path, input = fmt.Sprintf("/mylists/%d", target), fmt.Sprintf("nicovideo.jp/mylist/%d", target)
		}
		args = append(args, input)
		for page := 1; page <= pages; page++ {
			ids := make([]string, perPage)
			for i := range ids {
				ids[i] = "sm" + strconv.Itoa(((target-1)*pages+page)*perPage-i+1)
			}
			ids[len(ids)-1] = "sm1"
			want = append(want, ids...)
			payloads[path+"?page="+strconv.Itoa(page)] = httpCommandPagePayload(mylist, pages*100, ids)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, ok := payloads[r.URL.Path+"?page="+r.URL.Query().Get("page")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	b.Cleanup(server.Close)
	for _, mode := range httpCommandOutputModes {
		b.Run(mode.name, func(b *testing.B) {
			b.StopTimer()
			cfg := testFetchConfig(server.URL)
			cfg.Concurrency, cfg.PageConcurrency, cfg.HTTPConcurrency = 16, 4, 16
			cfg.JSONOutput, cfg.NoSortOutput = mode.json, mode.noSort
			cfg.HTTPClientTimeout = 10 * time.Second
			deps := newTestRootDeps()
			deps.Logger = slog.New(slog.DiscardHandler)
			deps.Stderr = io.Discard
			var output bytes.Buffer
			deps.Stdout = &output
			if err := executeBenchmarkRootCommand(cfg, deps, args...); err != nil {
				b.Fatal(err)
			}
			assertHTTPCommandIDs(b, output.String(), mode, want)
			deps.Stdout = io.Discard
			b.ReportAllocs()
			b.ResetTimer()
			b.StartTimer()
			for range b.N {
				if err := executeBenchmarkRootCommand(cfg, deps, args...); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
