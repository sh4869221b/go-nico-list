package niconico

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNextRetryDelayKeepsCapAtLargeAttempts(t *testing.T) {
	for _, attempt := range []int{10, 38, 64, 65, math.MaxInt} {
		if got := nextRetryDelay(0, attempt); got != retryMaxDelay {
			t.Errorf("attempt %d: delay = %v, want %v", attempt, got, retryMaxDelay)
		}
		if got := nextRetryDelay(time.Minute, attempt); got != time.Minute {
			t.Errorf("attempt %d: Retry-After delay = %v, want one minute", attempt, got)
		}
	}
}

func TestRetryAfterOverflowKeepsRequestPacing(t *testing.T) {
	for _, mode := range []string{"fixed", "adaptive"} {
		t.Run(mode, func(t *testing.T) {
			clock := useAdaptiveTestClock(t)
			started := clock.Now()
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if attempts.Add(1) == 1 {
					w.Header().Set("Retry-After", "9223372037")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				_, _ = io.WriteString(w, "ok")
			}))
			t.Cleanup(server.Close)
			control := NewHTTPControl(0, false)
			if mode == "adaptive" {
				control = NewAdaptiveConcurrencyControl(0, false, false)
			}
			res, err := retriesRequest(t.Context(), server.URL, newAPIClient(time.Second), 2, nil, control, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if elapsed := clock.Now().Sub(started); elapsed != time.Duration(math.MaxInt64) || attempts.Load() != 2 {
				t.Fatalf("retry after %v with %d attempts, want %v and 2 attempts", elapsed, attempts.Load(), time.Duration(math.MaxInt64))
			}
		})
	}
}

func TestRetryAfterDelay(t *testing.T) {
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	origNow := timeNow
	timeNow = func() time.Time { return base }
	t.Cleanup(func() { timeNow = origNow })

	tests := []struct {
		name   string
		res    *http.Response
		header string
		want   time.Duration
	}{
		{
			name: "nil response",
			res:  nil,
			want: 0,
		},
		{
			name: "non-429 ignored",
			res:  &http.Response{StatusCode: http.StatusInternalServerError, Header: make(http.Header)},
			want: 0,
		},
		{
			name: "empty header",
			res:  &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			want: 0,
		},
		{
			name:   "invalid header",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "invalid",
			want:   0,
		},
		{
			name:   "negative seconds",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "-5",
			want:   0,
		},
		{
			name:   "seconds header",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "120",
			want:   120 * time.Second,
		},
		{
			name:   "largest representable seconds",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "9223372036",
			want:   9223372036 * time.Second,
		},
		{
			name:   "seconds overflow duration",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "9223372037",
			want:   time.Duration(math.MaxInt64),
		},
		{
			name:   "seconds overflow uint64",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "184467440737095516160",
			want:   time.Duration(math.MaxInt64),
		},
		{
			name:   "malformed overflowing seconds",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: "184467440737095516160s",
		},
		{
			name:   "http date header",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: base.Add(90 * time.Second).UTC().Format(http.TimeFormat),
			want:   90 * time.Second,
		},
		{
			name:   "past date header",
			res:    &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header)},
			header: base.Add(-30 * time.Second).UTC().Format(http.TimeFormat),
			want:   0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.res != nil && tt.header != "" {
				tt.res.Header.Set("Retry-After", tt.header)
			}
			if got := retryAfterDelay(tt.res); got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}
