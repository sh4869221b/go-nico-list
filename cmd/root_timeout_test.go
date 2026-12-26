package cmd

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

func TestHTTPTimeoutPreservesPartialResults(t *testing.T) {
	for _, mode := range httpCommandAdmissionModes() {
		for _, bestEffort := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/bestEffort=%t", mode.name, bestEffort), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					originalTransport := http.DefaultTransport
					http.DefaultTransport = adaptiveInputErrorTransport(func(r *http.Request) (*http.Response, error) {
						if r.URL.Query().Get("page") == "1" {
							body := httpCommandPagePayload(false, 101, []string{"sm7"})
							return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
						}
						<-r.Context().Done()
						return nil, r.Context().Err()
					})
					defer func() { http.DefaultTransport = originalTransport }()

					cfg := RootConfig{BaseURL: "https://fixture.invalid", NoProgress: true}
					cfg.HTTPConcurrency, cfg.HTTPMetrics = 1, true
					cfg.AdaptiveConcurrency = mode.adaptive
					cfg.JSONOutput, cfg.NoSortOutput = mode.json, mode.noSort
					cfg.BestEffort = bestEffort
					var logs bytes.Buffer
					deps := newTestRootDeps()
					deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
					out, stderr, err := executeTestRootCommand(t, cfg, deps, "nicovideo.jp/user/1")
					if (bestEffort && err != nil) || (!bestEffort && !errors.Is(err, context.DeadlineExceeded)) {
						t.Fatalf("error=%v bestEffort=%t", err, bestEffort)
					}
					if !strings.Contains(stderr.String(), "summary inputs=1 valid=1 invalid=0 fetch_ok=0 fetch_err=1 output_count=1") {
						t.Fatalf("stderr=%q", stderr.String())
					}
					assertHTTPCommandIDs(t, out.String(), mode, []string{"sm7"})
					if mode.json {
						var payload jsonOutputPayload
						if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
							t.Fatal(err)
						}
						if len(payload.Errors) != 1 || len(payload.Targets) != 1 ||
							payload.Errors[0] == "" || payload.Targets[0].Error != payload.Errors[0] ||
							!slices.Equal(payload.Targets[0].Items, []string{"sm7"}) {
							t.Fatalf("missing partial target or error: %+v", payload)
						}
					}
					event := singleHTTPMetricEvent(t, logs.String())
					// One successful page followed by the default five attempts on page two.
					assertHTTPMetricCounter(t, event, "attempts", 6)
					assertHTTPMetricCounter(t, event, "page_errors", 1)
					assertHTTPMetricCounter(t, event, "transport_errors", 5)
				})
			})
		}
	}
}
