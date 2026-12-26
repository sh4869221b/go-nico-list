package niconico

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

// BenchmarkReadPageBody measures read and assembly costs independently of JSON decoding.
func BenchmarkReadPageBody(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"ordinary", 32 << 10},
		{"large", 200 << 10},
		{"limit", maxPageBodyBytes},
		{"oversized", maxPageBodyBytes + 1},
	} {
		b.Run(tc.name, func(b *testing.B) {
			data := make([]byte, tc.size)
			var reader bytes.Reader
			var scratch pageBodyBuffer
			b.SetBytes(int64(tc.size))
			b.ReportAllocs()
			for b.Loop() {
				reader.Reset(data)
				scratch.Reset()
				body, count, err := readPageBody(&reader, &scratch)
				if count != tc.size {
					b.Fatalf("read %d bytes, want %d", count, tc.size)
				}
				if tc.size > maxPageBodyBytes {
					if !errors.Is(err, errPageBodyTooLarge) {
						b.Fatalf("expected oversized response error, got %v", err)
					}
				} else if err != nil || len(body) != tc.size {
					b.Fatalf("unexpected body length %d, error %v", len(body), err)
				}
			}
		})
	}
}

func TestReadPageBodyBufferBoundary(t *testing.T) {
	boundary := maxPooledPageBodyBytes - bytes.MinRead
	for _, size := range []int{boundary - 1, boundary, boundary + 1, 2*boundary - 1, 2 * boundary, 2*boundary + 1} {
		const pattern = "abcdefghijklmnopqrstuvwxyz"
		want := strings.Repeat(pattern, 1+size/len(pattern))[:size]
		var buffer pageBodyBuffer
		body, n, err := readPageBody(iotest.DataErrReader(strings.NewReader(want)), &buffer)
		if err != nil || n != size || string(body) != want {
			t.Fatalf("read %d bytes with error %v, want %d matching bytes", n, err, size)
		}
		if buffer.Cap() > maxPooledPageBodyBytes {
			t.Fatalf("buffer capacity %d exceeds %d bytes", buffer.Cap(), maxPooledPageBodyBytes)
		}
	}
}

func TestFetchPageCountsPartialLargeBody(t *testing.T) {
	payload := strings.Repeat(" ", 200<<10)
	client := &http.Client{Timeout: time.Second, Transport: controlRoundTripper(func(r *http.Request) (*http.Response, error) {
		body := io.MultiReader(strings.NewReader(payload), iotest.ErrReader(context.Canceled))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body), ContentLength: -1, Header: make(http.Header), Request: r}, nil
	})}
	control := NewHTTPControl(1, true)
	parse := func([]byte) (parsedPage, error) {
		t.Fatal("partial body decoded")
		return parsedPage{}, nil
	}
	_, err := fetchPage(context.Background(), "http://fixture.invalid", client, 1, nil, slog.New(slog.DiscardHandler), parse, control)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("read error = %v, want context cancellation", err)
	}
	got := control.Snapshot()
	counters := got.Metrics.Counters
	if got.Admission.Reserved != 0 || counters["body_bytes"] != int64(len(payload)) || counters["body_errors"] != 1 || counters["body_cancellations"] != 1 {
		t.Fatalf("unexpected observations: %+v", got)
	}
}

func TestFetchPageRetriesIncompleteResponse(t *testing.T) {
	const complete = `{"meta":{"status":200},"data":{"items":[]}}`
	type response struct {
		status int
		body   string
		length string
	}
	for _, tc := range []struct {
		name         string
		responses    []response
		adaptive     bool
		retries      int
		wantAttempts int32
		wantLog      string
	}{
		{
			name: "empty JSON", responses: []response{{status: 200}, {status: 200, body: complete}},
			retries: 2, wantAttempts: 2,
		},
		{
			name: "truncated JSON with adaptive concurrency", responses: []response{{status: 200, body: `{"data":`}, {status: 200, body: complete}},
			adaptive: true, retries: 2, wantAttempts: 2,
		},
		{
			name: "short HTTP body", responses: []response{{status: 200, body: `{"data":`, length: "100"}, {status: 200, body: complete}},
			adaptive: true, retries: 2, wantAttempts: 2,
		},
		{
			name: "shared retry budget", responses: []response{{status: 503}, {status: 200, body: `{"data":`}, {status: 200, body: complete}},
			retries: 2, wantAttempts: 2, wantLog: "failed to unmarshal response body",
		},
		{
			name: "malformed JSON", responses: []response{{status: 200, body: "invalid"}, {status: 200, body: complete}},
			retries: 2, wantAttempts: 1, wantLog: "failed to unmarshal response body",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useAdaptiveTestClock(t)
			const path = "/users/1/videos?pageSize=100&page=2"
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != path {
					t.Errorf("request = %s, want %s", r.URL.RequestURI(), path)
				}
				i := int(attempts.Add(1)) - 1
				if i >= len(tc.responses) {
					t.Error("unexpected extra request")
					w.WriteHeader(http.StatusNotFound)
					return
				}
				res := tc.responses[i]
				if res.length != "" {
					w.Header().Set("Content-Length", res.length)
				}
				w.WriteHeader(res.status)
				_, _ = io.WriteString(w, res.body)
			}))
			t.Cleanup(server.Close)

			control := NewHTTPControl(1, true)
			if tc.adaptive {
				control = NewAdaptiveConcurrencyControl(1, false, true)
			}
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			page, err := fetchPage(t.Context(), server.URL+path, newAPIClient(time.Second), tc.retries, nil, logger, parseUserVideoPage, control)
			if tc.wantLog == "" {
				if err != nil || page.Status != http.StatusOK || logs.Len() != 0 {
					t.Fatalf("page=%+v error=%v logs=%s", page, err, &logs)
				}
			} else if err == nil || !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("error=%v logs=%s, want %q", err, &logs, tc.wantLog)
			}
			if attempts.Load() != tc.wantAttempts {
				t.Fatalf("attempts=%d, want %d", attempts.Load(), tc.wantAttempts)
			}
			got := control.Snapshot()
			if got.Admission.Reserved != 0 || got.Metrics.Counters["pages"] != 1 || got.Metrics.Counters["retries"] != int64(tc.wantAttempts-1) {
				t.Fatalf("unexpected observations: %+v", got)
			}
		})
	}
}

// Exercise the real transport, including net/http's transparent decompression.
func TestFetchPageBodyLimitHTTP(t *testing.T) {
	for _, endpoint := range []struct {
		name  string
		parse parsePageFunc
	}{
		{"user", parseUserVideoPage}, {"mylist", parseMylistPage},
	} {
		for _, transfer := range []string{"length", "chunked", "gzip"} {
			for _, size := range []int{maxPageBodyBytes - 1, maxPageBodyBytes, maxPageBodyBytes + 1} {
				t.Run(endpoint.name+"/"+transfer+"/"+strconv.Itoa(size), func(t *testing.T) {
					payload := `{"meta":{"status":200},"data":{"items":[]}}`
					body := payload + strings.Repeat(" ", size-len(payload))
					var requests atomic.Int32
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						requests.Add(1)
						switch transfer {
						case "length":
							w.Header().Set("Content-Length", strconv.Itoa(len(body)))
							_, _ = io.WriteString(w, body)
						case "chunked":
							w.(http.Flusher).Flush()
							_, _ = io.WriteString(w, body)
						case "gzip":
							if r.Header.Get("Accept-Encoding") != "gzip" {
								t.Error("transport did not request gzip")
							}
							var compressed bytes.Buffer
							zw := gzip.NewWriter(&compressed)
							_, _ = io.WriteString(zw, body)
							_ = zw.Close()
							w.Header().Set("Content-Encoding", "gzip")
							w.Header().Set("Content-Length", strconv.Itoa(compressed.Len()))
							_, _ = w.Write(compressed.Bytes())
						}
					}))
					defer server.Close()
					parsed := false
					parse := func(b []byte) (parsedPage, error) { parsed = true; return endpoint.parse(b) }
					control := NewHTTPControl(1, true)
					_, err := fetchPage(context.Background(), server.URL, newAPIClient(10*time.Second), 3, nil, slog.New(slog.DiscardHandler), parse, control)
					oversized := size > maxPageBodyBytes
					if oversized && !errors.Is(err, errPageBodyTooLarge) || !oversized && err != nil {
						t.Fatalf("size=%d error=%v", size, err)
					}
					if parsed == oversized || requests.Load() != 1 {
						t.Fatalf("parsed=%v requests=%d", parsed, requests.Load())
					}
					got := control.Snapshot()
					if got.Admission.Reserved != 0 || got.Metrics.Counters["body_bytes"] != int64(size) || got.Metrics.Counters["decode_errors"] != 0 {
						t.Fatalf("unexpected observations: %+v", got)
					}
					if oversized && (got.Metrics.Counters["body_errors"] != 1 || got.Metrics.Counters["page_errors"] != 1) {
						t.Fatalf("missing errors: %+v", got)
					}
				})
			}
		}
	}
}

type oversizedPageBody struct {
	read   int
	closes int
}

func (b *oversizedPageBody) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	b.read += len(p)
	return len(p), nil // Model an endless response without allocating its contents.
}
func (b *oversizedPageBody) Close() error { b.closes++; return nil }

func TestFetchPageStopsReadingHugeBody(t *testing.T) {
	for _, measured := range []bool{false, true} {
		t.Run(strconv.FormatBool(measured), func(t *testing.T) {
			body := &oversizedPageBody{}
			client := &http.Client{Timeout: time.Second, Transport: controlRoundTripper(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: body, ContentLength: 1 << 40, Header: make(http.Header), Request: r}, nil
			})}
			var control *HTTPControl
			if measured {
				control = NewHTTPControl(1, true)
			}
			_, err := fetchPage(context.Background(), "http://fixture.invalid", client, 3, nil, slog.New(slog.DiscardHandler), func([]byte) (parsedPage, error) { t.Fatal("oversized body decoded"); return parsedPage{}, nil }, control)
			if !errors.Is(err, errPageBodyTooLarge) || err.Error() != "response body exceeds 8 MiB limit" || body.read != maxPageBodyBytes+1 || body.closes != 1 {
				t.Fatalf("err=%v read=%d closes=%d", err, body.read, body.closes)
			}
		})
	}
}

func TestFetchPageFullFixturePage(t *testing.T) {
	raw, err := os.ReadFile("testdata/nvapi_user_videos_page1.json")
	if err != nil {
		t.Fatal(err)
	}
	var payload NicoData
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	// Expand the checked-in two-item contract fixture to the requested pageSize=100.
	items := payload.Data.Items
	for len(payload.Data.Items) < 100 {
		payload.Data.Items = append(payload.Data.Items, items...)
	}
	count := 100
	payload.Data.TotalCount = &count
	raw, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("100-item synthetic fixture page: %d bytes; limit: %d bytes", len(raw), maxPageBodyBytes)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(raw) }))
	defer server.Close()
	page, err := fetchPage(context.Background(), server.URL, newAPIClient(time.Second), 1, nil, slog.New(slog.DiscardHandler), parseUserVideoPage, nil)
	if err != nil || len(page.Items) != 100 {
		t.Fatalf("items=%d error=%v", len(page.Items), err)
	}
}

func TestFetchPageRetriesBodyTimeout(t *testing.T) {
	for _, tc := range []struct {
		name     string
		firstErr error
		recover  bool
	}{
		{"client timeout", context.DeadlineExceeded, true},
		{"socket timeout", os.ErrDeadlineExceeded, true},
		{"exhausted", context.DeadlineExceeded, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useAdaptiveTestClock(t)
			attempts := 0
			client := &http.Client{Transport: controlRoundTripper(func(r *http.Request) (*http.Response, error) {
				attempts++
				body := io.MultiReader(strings.NewReader(`{"data":`), iotest.ErrReader(tc.firstErr))
				if attempts == 2 && tc.recover {
					body = strings.NewReader(`{"meta":{"status":200},"data":{"items":[]}}`)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body), Request: r}, nil
			})}
			control := NewAdaptiveConcurrencyControl(1, false, true)
			page, err := fetchPage(t.Context(), "http://fixture.invalid", client, 2, nil, slog.New(slog.DiscardHandler), parseUserVideoPage, control)
			if tc.recover {
				if err != nil || page.Status != http.StatusOK {
					t.Fatalf("page=%+v error=%v", page, err)
				}
			} else if !errors.Is(err, tc.firstErr) {
				t.Fatalf("error=%v, want %v", err, tc.firstErr)
			}
			got := control.Snapshot()
			if attempts != 2 || got.Admission.Reserved != 0 || got.Metrics.Counters["retries"] != 1 {
				t.Fatalf("attempts=%d snapshot=%+v", attempts, got)
			}
		})
	}
}
