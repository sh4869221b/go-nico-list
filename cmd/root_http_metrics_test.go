package cmd

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHTTPMetricsRetryAndNaturalTermination(t *testing.T) {
	for _, adaptive := range []bool{false, true} {
		t.Run(fmt.Sprintf("adaptive=%t", adaptive), func(t *testing.T) {
			var firstPageAttempts atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") == "2" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if firstPageAttempts.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"meta":{"status":200},"data":{"items":[{"essential":{"id":"sm8","registeredAt":"2024-01-02T03:04:05Z","count":{"comment":12}}}]}}`)
			}))
			t.Cleanup(server.Close)
			cfg := testFetchConfig(server.URL)
			cfg.Retries, cfg.HTTPConcurrency, cfg.HTTPMetrics = 2, 1, true
			cfg.AdaptiveConcurrency = adaptive
			var logs bytes.Buffer
			deps := newTestRootDeps()
			deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			out, _, err := executeTestRootCommand(t, cfg, deps, "nicovideo.jp/user/1")
			if err != nil || out.String() != "sm8\n" {
				t.Fatalf("stdout=%q error=%v", out.String(), err)
			}
			event := singleHTTPMetricEvent(t, logs.String())
			for name, want := range map[string]int64{"attempts": 3, "retries": 1, "http_200": 1, "http_404": 1, "http_429": 1, "pages": 2, "page_success": 2} {
				assertHTTPMetricCounter(t, event, name, want)
			}
			if event.HTTP.Admission.Reserved != 0 || event.HTTP.Admission.PeakReserved != 1 {
				t.Fatalf("retry leaked/exceeded reservations: %+v", event.HTTP.Admission)
			}
		})
	}
}

func TestHTTPMetricsRoutingAndContentIsolation(t *testing.T) {
	const secretHeader = "private-header-marker"
	const secretBody = "private-title-marker"
	const privateID = "sm918273645"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Private-Test", secretHeader)
		if r.URL.Query().Get("page") != "1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		payload := httpCommandPagePayload(false, 1, []string{privateID})
		_, _ = io.WriteString(w, strings.Replace(payload, `"count":`, `"title":"`+secretBody+`","count":`, 1))
	}))
	t.Cleanup(server.Close)
	for _, destination := range []string{"stderr", "injected_logger", "logfile"} {
		for _, adaptive := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/adaptive=%t", destination, adaptive), func(t *testing.T) {
				cfg := testFetchConfig(server.URL)
				cfg.HTTPConcurrency, cfg.HTTPMetrics = 2, true
				cfg.AdaptiveConcurrency = adaptive
				var stderr, injected bytes.Buffer
				deps := newTestRootDeps()
				deps.Stderr = &stderr
				loggerOutput := &injected
				if destination == "stderr" {
					loggerOutput = &stderr
				}
				deps.Logger = slog.New(slog.NewJSONHandler(loggerOutput, nil))
				if destination == "logfile" {
					cfg.LogFilePath = filepath.Join(t.TempDir(), "metrics.log")
				}
				out, _, err := executeTestRootCommand(t, cfg, deps, "--concurrency-pages=1", "nicovideo.jp/user/918273645")
				if err != nil || out.String() != privateID+"\n" {
					t.Fatalf("stdout=%q error=%v", out.String(), err)
				}
				logs := loggerOutput.String()
				if destination == "logfile" {
					data, err := os.ReadFile(cfg.LogFilePath)
					if err != nil {
						t.Fatal(err)
					}
					logs = string(data)
					if injected.Len() != 0 {
						t.Fatalf("logfile should replace injected logger: %q", injected.String())
					}
				}
				event := singleHTTPMetricEvent(t, logs)
				for _, forbidden := range []string{server.URL, "/users/", "918273645", secretHeader, secretBody, "registeredAt"} {
					if strings.Contains(string(event.RawHTTP), forbidden) {
						t.Errorf("metrics retained request/response content %q: %s", forbidden, event.RawHTTP)
					}
				}
				if strings.Contains(out.String(), "http_metrics") || strings.Contains(out.String(), "summary") {
					t.Fatalf("operational output leaked to stdout: %q", out.String())
				}
				if destination != "stderr" && strings.Contains(stderr.String(), "http_metrics") {
					t.Fatalf("metrics leaked to stderr: %q", stderr.String())
				}
				if !strings.Contains(stderr.String(), "summary inputs=1 valid=1 invalid=0 fetch_ok=1 fetch_err=0 output_count=1") {
					t.Fatalf("summary missing from stderr: %q", stderr.String())
				}
			})
		}
	}
}

func TestHTTPMetricsCommandIsolation(t *testing.T) {
	server, args, _ := newHTTPCommandFixture(t, 1, 1)
	cfg := testFetchConfig(server.URL)
	cfg.PageConcurrency = 2
	for _, test := range []struct {
		name    string
		flags   []string
		targets []string
		want    int64
		cap     int
	}{
		{name: "first", flags: []string{"--http-metrics", "--concurrency-http=1"}, targets: args[:1], want: 1, cap: 1},
		{name: "second", flags: []string{"--http-metrics", "--concurrency-http=2"}, targets: args, want: 3, cap: 2},
		{name: "adaptive", flags: []string{"--http-metrics", "--concurrency-http=16", "--concurrency-adaptive"}, targets: args, want: 3, cap: 16},
		{name: "adaptive_unlimited", flags: []string{"--http-metrics", "--concurrency-adaptive"}, targets: args, want: 3},
		{name: "disabled", targets: args[:1]},
		{name: "empty", flags: []string{"--http-metrics"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			deps := newTestRootDeps()
			deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			_, _, err := executeTestRootCommand(t, cfg, deps, append(slices.Clone(test.flags), test.targets...)...)
			if test.name == "empty" {
				if err == nil || err.Error() != "no inputs provided" {
					t.Fatalf("expected empty-input error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if test.name == "disabled" {
				if events := httpMetricEvents(t, logs.String()); len(events) != 0 {
					t.Fatalf("previous command enabled metrics on a fresh command: %+v", events)
				}
				return
			}
			event := singleHTTPMetricEvent(t, logs.String())
			assertHTTPMetricCounter(t, event, "attempts", test.want)
			if event.HTTP.Admission.HardMax != test.cap || event.HTTP.Admission.Reserved != 0 || event.HTTP.Admission.Pending != 0 {
				t.Fatalf("command inherited admission state: %+v", event.HTTP.Admission)
			}
		})
	}
	if cfg.HTTPMetrics || cfg.HTTPConcurrency != 0 || cfg.AdaptiveConcurrency {
		t.Fatalf("command flags mutated caller config: %+v", cfg)
	}
}

type httpCommandMetricEvent struct {
	HTTP struct {
		Admission struct {
			HardMax      int `json:"hard_max"`
			Limit        int `json:"limit"`
			Reserved     int `json:"reserved"`
			PeakReserved int `json:"peak_reserved"`
			Pending      int `json:"pending"`
			PeakPending  int `json:"peak_pending"`
		} `json:"admission"`
		Adaptive *struct {
			Initial int    `json:"initial"`
			Current int    `json:"current"`
			Max     int    `json:"max"`
			Reason  string `json:"last_reason"`
		} `json:"adaptive,omitempty"`
		Metrics struct {
			Counters map[string]int64 `json:"counters"`
		} `json:"metrics"`
	} `json:"http"`
	RawHTTP jsontext.Value `json:"-"`
}

func httpMetricEvents(tb testing.TB, logs string) []httpCommandMetricEvent {
	tb.Helper()
	var events []httpCommandMetricEvent
	for _, line := range strings.Split(logs, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var envelope struct {
			Message string         `json:"msg"`
			HTTP    jsontext.Value `json:"http"`
		}
		if err := json.Unmarshal([]byte(line), &envelope); err != nil {
			tb.Fatalf("invalid log event: %v: %s", err, line)
		}
		if envelope.Message != "http_metrics" {
			continue
		}
		var event httpCommandMetricEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			tb.Fatalf("invalid metrics event: %v", err)
		}
		if len(envelope.HTTP) == 0 || event.HTTP.Metrics.Counters == nil {
			tb.Fatalf("metrics event missing http/counters: %s", line)
		}
		event.RawHTTP = envelope.HTTP
		events = append(events, event)
	}
	return events
}

func singleHTTPMetricEvent(tb testing.TB, logs string) httpCommandMetricEvent {
	tb.Helper()
	events := httpMetricEvents(tb, logs)
	if len(events) != 1 {
		tb.Fatalf("expected one metrics event, got %d in %q", len(events), logs)
	}
	return events[0]
}

func assertHTTPMetricCounter(tb testing.TB, event httpCommandMetricEvent, name string, want int64) {
	tb.Helper()
	if got, ok := event.HTTP.Metrics.Counters[name]; !ok || got != want {
		tb.Fatalf("counter %q=%d (present=%t), want %d", name, got, ok, want)
	}
}

func assertAdaptiveHTTPMetric(tb testing.TB, event httpCommandMetricEvent, max int, fixedHTTP ...bool) {
	tb.Helper()
	state := event.HTTP.Adaptive
	initial := 8
	if max > 0 && max < initial {
		initial = max
	}
	if state == nil || state.Initial != initial || state.Max != max || state.Current < 1 || (max > 0 && state.Current > max) || state.Reason == "" {
		tb.Fatalf("invalid adaptive state: %+v, hard maximum %d", state, max)
	}
	limit := state.Current
	if len(fixedHTTP) > 0 && fixedHTTP[0] {
		limit = max
	}
	if event.HTTP.Admission.HardMax != max || event.HTTP.Admission.Limit != limit {
		tb.Fatalf("admission and adaptive state disagree: admission=%+v adaptive=%+v", event.HTTP.Admission, state)
	}
}
