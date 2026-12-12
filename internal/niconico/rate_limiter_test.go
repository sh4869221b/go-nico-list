package niconico

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestNewRateLimiterSaturatesOverflow(t *testing.T) {
	for _, rate := range []float64{1e-10, math.SmallestNonzeroFloat64, float64(time.Second) / float64(math.MaxInt64)} {
		limiter := NewRateLimiter(rate, 0)
		if limiter == nil {
			t.Fatalf("rate %g disabled the limiter", rate)
		}
		if limiter.interval != time.Duration(math.MaxInt64) {
			t.Fatalf("rate %g: interval = %v, want maximum duration", rate, limiter.interval)
		}
		if delay := limiter.reserveDelay(0); delay != 0 {
			t.Fatalf("first request delay = %v, want zero", delay)
		}
		if delay := limiter.reserveDelay(0); delay <= 0 {
			t.Fatalf("second request delay = %v, want positive", delay)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := limiter.Wait(ctx, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled rate wait: %v", err)
		}
	}
}

func TestNewRateLimiterInterval(t *testing.T) {
	tests := []struct {
		name        string
		rateLimit   float64
		minInterval time.Duration
		wantNil     bool
		want        time.Duration
	}{
		{
			name:        "disabled",
			rateLimit:   0,
			minInterval: 0,
			wantNil:     true,
		},
		{
			name:        "rate-limit only",
			rateLimit:   2.5,
			minInterval: 0,
			want:        time.Duration(float64(time.Second) / 2.5),
		},
		{
			name:        "min-interval only",
			rateLimit:   0,
			minInterval: 150 * time.Millisecond,
			want:        150 * time.Millisecond,
		},
		{
			name:        "min-interval dominates",
			rateLimit:   10,
			minInterval: 200 * time.Millisecond,
			want:        200 * time.Millisecond,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limiter := NewRateLimiter(tt.rateLimit, tt.minInterval)
			if tt.wantNil {
				if limiter != nil {
					t.Fatalf("expected nil limiter, got %+v", limiter)
				}
				return
			}
			if limiter == nil {
				t.Fatal("expected limiter, got nil")
			} else if limiter.interval != tt.want {
				t.Errorf("expected interval %v, got %v", tt.want, limiter.interval)
			}
		})
	}
}

func TestRateLimiterWaitSequence(t *testing.T) {
	for _, tc := range []struct {
		name            string
		delays, elapsed []time.Duration
	}{
		{name: "sequence", delays: []time.Duration{0, 0}, elapsed: []time.Duration{0, 50 * time.Millisecond}},
		{name: "minimum delay", delays: []time.Duration{120 * time.Millisecond}, elapsed: []time.Duration{120 * time.Millisecond}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origNow, origSleep := timeNow, sleepFn
			base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
			current := base
			timeNow = func() time.Time { return current }
			sleepFn = func(ctx context.Context, d time.Duration) error {
				current = current.Add(d)
				return nil
			}
			t.Cleanup(func() { timeNow, sleepFn = origNow, origSleep })
			limiter := &RateLimiter{interval: 50 * time.Millisecond}
			for i, delay := range tc.delays {
				if err := limiter.Wait(context.Background(), delay); err != nil {
					t.Fatal(err)
				}
				if got := current.Sub(base); got != tc.elapsed[i] {
					t.Fatalf("wait %d: elapsed %v, want %v", i, got, tc.elapsed[i])
				}
			}
		})
	}
}

func TestRateLimiterWaitConcurrent(t *testing.T) {
	origNow := timeNow
	origSleep := sleepFn
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	timeNow = func() time.Time { return base }
	var mu sync.Mutex
	delays := make([]time.Duration, 0, 5)
	sleepFn = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		delays = append(delays, d)
		mu.Unlock()
		return nil
	}
	t.Cleanup(func() {
		timeNow = origNow
		sleepFn = origSleep
	})

	limiter := &RateLimiter{interval: 10 * time.Millisecond}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := limiter.Wait(context.Background(), 0); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if len(delays) != 5 {
		t.Fatalf("expected 5 delays, got %d", len(delays))
	}
	slices.Sort(delays)
	for i, d := range delays {
		want := time.Duration(i) * 10 * time.Millisecond
		if d != want {
			t.Fatalf("expected delay %v, got %v", want, d)
		}
	}
}
