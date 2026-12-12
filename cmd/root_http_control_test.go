package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultAPIEndpoints(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	http.DefaultTransport = adaptiveInputErrorTransport(func(r *http.Request) (*http.Response, error) {
		status := http.StatusOK
		var payload string
		switch r.URL.String() {
		case "https://nvapi.nicovideo.jp/v3/users/1/videos?pageSize=100&page=1":
			payload = httpCommandPagePayload(false, 1, []string{"sm1"})
		case "https://nvapi.nicovideo.jp/v2/mylists/2?pageSize=100&page=1":
			payload = httpCommandPagePayload(true, 1, []string{"sm2"})
		default:
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
	})

	out, _, err := executeTestRootCommand(t, newTestRootConfig(), newTestRootDeps(), "nicovideo.jp/user/1", "nicovideo.jp/mylist/2")
	if err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "sm1\nsm2\n" {
		t.Fatalf("output = %q, want both videos", got)
	}
}

func TestHTTPControlInitializationFailures(t *testing.T) {
	for _, test := range []struct {
		name                          string
		args                          []string
		configNegative, loggerFailure bool
		want                          string
	}{
		{name: "negative_flag", args: []string{"--concurrency-http=-1"}, want: "concurrency-http must be >= 0"},
		{name: "adaptive_negative_ceiling", args: []string{"--concurrency-adaptive", "--concurrency-http=-1"}, want: "concurrency-http must be >= 0"},
		{name: "negative_config", configNegative: true, want: "concurrency-http must be >= 0"},
		{name: "invalid_date", args: []string{"--dateafter=invalid"}, want: "dateafter format error"},
		{name: "logger_failure", args: []string{"--logfile=unopenable.log"}, loggerFailure: true, want: "log open failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := newTestRootConfig()
			cfg.HTTPMetrics = true
			if test.configNegative {
				cfg.HTTPConcurrency = -1
			}
			var logs bytes.Buffer
			deps := newTestRootDeps()
			deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			if test.loggerFailure {
				deps.OpenLogFile = func(string) (io.WriteCloser, error) { return nil, errors.New(test.want) }
			}
			out, errOut, err := executeTestRootCommand(t, cfg, deps, test.args...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("initialization error=%v, want %q", err, test.want)
			}
			if out.Len() != 0 || strings.Contains(errOut.String(), "Usage:") || logs.Len() != 0 {
				t.Fatalf("initialization failure wrote data, usage, or diagnostics: stdout=%q stderr=%q logs=%q", out.String(), errOut.String(), logs.String())
			}
		})
	}
}

func TestHTTPControlsPreserveOutputContracts(t *testing.T) {
	server, args, want := newHTTPCommandFixture(t, 3, 2)
	modes := append(slices.Clone(httpCommandOutputModes),
		httpCommandOutputMode{name: "url", url: true},
		httpCommandOutputMode{name: "unordered_url", noSort: true, url: true},
		httpCommandOutputMode{name: "json_url", json: true, url: true},
	)
	for _, mode := range modes {
		for _, dedupe := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dedupe=%t", mode.name, dedupe), func(t *testing.T) {
				var baselineOut, baselineSummary string
				for _, flags := range []struct {
					name     string
					args     []string
					metrics  bool
					adaptive bool
					max      int
				}{
					{name: "default"},
					{name: "cap", args: []string{"--concurrency-http=2"}},
					{name: "metrics", args: []string{"--http-metrics"}, metrics: true},
					{name: "cap_and_metrics", args: []string{"--concurrency-http=2", "--http-metrics"}, metrics: true},
					{name: "adaptive", args: []string{"--concurrency-http=2", "--concurrency-adaptive"}, adaptive: true, max: 2},
					{name: "adaptive_and_metrics", args: []string{"--concurrency-http=2", "--concurrency-adaptive", "--http-metrics"}, metrics: true, adaptive: true, max: 2},
					{name: "adaptive_default_max_and_metrics", args: []string{"--concurrency-adaptive", "--http-metrics"}, metrics: true, adaptive: true},
				} {
					t.Run(flags.name, func(t *testing.T) {
						cfg := testFetchConfig(server.URL)
						cfg.Concurrency, cfg.PageConcurrency = 3, 3
						cfg.JSONOutput, cfg.NoSortOutput, cfg.URL = mode.json, mode.noSort, mode.url
						cfg.DedupeOutput = dedupe
						var logs bytes.Buffer
						deps := newTestRootDeps()
						deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
						out, errOut, err := executeTestRootCommand(t, cfg, deps, append(slices.Clone(flags.args), args...)...)
						if err != nil {
							t.Fatalf("command: %v", err)
						}
						expected := slices.Clone(want)
						if dedupe {
							slices.Sort(expected)
							expected = slices.Compact(expected)
						}
						assertHTTPCommandIDs(t, out.String(), mode, expected)
						if flags.name == "default" {
							baselineOut, baselineSummary = out.String(), errOut.String()
						} else {
							if mode.json || !mode.noSort {
								if out.String() != baselineOut {
									t.Fatalf("HTTP controls changed deterministic output:\n got %s\nwant %s", out.String(), baselineOut)
								}
							}
							if errOut.String() != baselineSummary {
								t.Fatalf("HTTP controls changed summary: got %q, want %q", errOut.String(), baselineSummary)
							}
						}
						events := httpMetricEvents(t, logs.String())
						if flags.metrics {
							if len(events) != 1 {
								t.Fatalf("expected one metrics event, got %d", len(events))
							}
							assertHTTPMetricCounter(t, events[0], "attempts", 9)
							assertHTTPMetricCounter(t, events[0], "pages", 9)
							if flags.adaptive {
								assertAdaptiveHTTPMetric(t, events[0], flags.max, flags.max > 0)
							} else if events[0].HTTP.Adaptive != nil {
								t.Fatal("fixed/unlimited mode emitted adaptive state")
							}
						} else if len(events) != 0 {
							t.Fatalf("metrics disabled but got %d events", len(events))
						}
					})
				}
			})
		}
	}
}

func TestHTTPConcurrencySharedAcrossMixedTargetsAndKnownPages(t *testing.T) {
	for _, mode := range httpCommandAdmissionModes() {
		t.Run(mode.name, func(t *testing.T) {
			const cap = 2
			started := make(chan struct{}, 9)
			release := make(chan struct{})
			var releaseOnce sync.Once
			var active, peak atomic.Int64
			var mu sync.Mutex
			seen := make(map[string]int)
			fixture, args, want := httpCommandFixture(3, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := r.URL.Path + "?page=" + r.URL.Query().Get("page")
				mu.Lock()
				seen[key]++
				mu.Unlock()
				if r.URL.Query().Get("page") != "1" {
					current := active.Add(1)
					for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
					}
					started <- struct{}{}
					select {
					case <-release:
					case <-r.Context().Done():
					}
					active.Add(-1)
				}
				w.Header().Set("Content-Type", "application/json")
				payload, ok := fixture[key]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = io.WriteString(w, payload)
			}))
			t.Cleanup(server.Close)
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			cfg := testFetchConfig(server.URL)
			cfg.Concurrency, cfg.PageConcurrency = 3, 3
			cfg.HTTPConcurrency, cfg.HTTPMetrics = cap, true
			cfg.AdaptiveConcurrency = mode.adaptive
			cfg.JSONOutput, cfg.NoSortOutput = mode.json, mode.noSort
			cfg.HTTPClientTimeout = 10 * time.Second
			var logs bytes.Buffer
			deps := newTestRootDeps()
			deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			cmd, out, _ := newTestRootCommand(t, cfg, deps)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			t.Cleanup(cancel)
			cmd.SetContext(ctx)
			cmd.SetArgs(append([]string{"--concurrency-targets=3", "--concurrency-pages=3", "--concurrency-http=2"}, args...))
			done := make(chan error, 1)
			go func() { done <- cmd.Execute() }()
			for range cap {
				select {
				case <-started:
				case err := <-done:
					t.Fatalf("command ended before filling the cap: %v", err)
				case <-ctx.Done():
					t.Fatal("command failed to fill the cap")
				}
			}
			releaseOnce.Do(func() { close(release) })
			if err := <-done; err != nil {
				t.Fatalf("command: %v", err)
			}
			assertHTTPCommandIDs(t, out.String(), mode, want)
			if peak.Load() != cap {
				t.Fatalf("server observed peak blocked HTTP work %d, want %d", peak.Load(), cap)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(seen) != len(fixture) {
				t.Fatalf("fetched %d distinct pages, want %d: %v", len(seen), len(fixture), seen)
			}
			for key := range fixture {
				if seen[key] != 1 {
					t.Errorf("page %s fetched %d times, want once", key, seen[key])
				}
			}
			event := singleHTTPMetricEvent(t, logs.String())
			admission := event.HTTP.Admission
			if admission.HardMax != cap || admission.Limit != cap || admission.PeakReserved != cap || admission.Reserved != 0 || admission.Pending != 0 {
				t.Fatalf("unexpected final admission snapshot: %+v", admission)
			}
			assertHTTPMetricCounter(t, event, "attempts", 9)
			assertHTTPMetricCounter(t, event, "page_success", 9)
		})
	}
}

func TestHTTPControlsPreserveStrictBestEffortAndPartialResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/mylists/") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, httpCommandPagePayload(false, 1, []string{"sm7"}))
	}))
	t.Cleanup(server.Close)
	for _, mode := range httpCommandOutputModes {
		for _, behavior := range []struct {
			name       string
			strict     bool
			bestEffort bool
			wantError  bool
		}{
			{name: "default", wantError: true},
			{name: "best_effort", bestEffort: true},
			{name: "strict", strict: true, wantError: true},
			{name: "strict_overrides_best_effort", strict: true, bestEffort: true, wantError: true},
		} {
			t.Run(mode.name+"/"+behavior.name, func(t *testing.T) {
				var baseline, summary, errorText string
				for _, controlMode := range []string{"disabled", "fixed", "adaptive", "adaptive_unlimited"} {
					cfg := testFetchConfig(server.URL)
					cfg.Concurrency, cfg.PageConcurrency = 3, 3
					cfg.JSONOutput, cfg.NoSortOutput = mode.json, mode.noSort
					cfg.StrictInput, cfg.BestEffort = behavior.strict, behavior.bestEffort
					if controlMode != "disabled" {
						cfg.HTTPConcurrency, cfg.HTTPMetrics = 2, true
						cfg.AdaptiveConcurrency = strings.HasPrefix(controlMode, "adaptive")
						if controlMode == "adaptive_unlimited" {
							cfg.HTTPConcurrency = 0
						}
					}
					var logs bytes.Buffer
					deps := newTestRootDeps()
					deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
					out, errOut, err := executeTestRootCommand(t, cfg, deps, "nicovideo.jp/user/1", "nicovideo.jp/mylist/2", "invalid")
					if (err != nil) != behavior.wantError {
						t.Fatalf("mode=%s: error=%v, wantError=%t", controlMode, err, behavior.wantError)
					}
					if behavior.strict && err.Error() != "invalid input detected" {
						t.Fatalf("strict input error lost precedence: %v", err)
					}
					assertHTTPCommandIDs(t, out.String(), mode, []string{"sm7"})
					gotError := fmt.Sprint(err)
					if controlMode == "disabled" {
						baseline, summary, errorText = out.String(), errOut.String(), gotError
					} else {
						if out.String() != baseline || errOut.String() != summary || gotError != errorText {
							t.Fatalf("controls changed partial output/summary/error: stdout=%q stderr=%q error=%q", out.String(), errOut.String(), gotError)
						}
						event := singleHTTPMetricEvent(t, logs.String())
						assertHTTPMetricCounter(t, event, "attempts", 2)
					}
				}
			})
		}
	}
}
