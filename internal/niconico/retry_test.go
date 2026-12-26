package niconico

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetriesRequest(t *testing.T) {
	retries := 3
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Frontend-Id"); got != "6" {
			t.Errorf("unexpected X-Frontend-Id header: %q", got)
		}
		if got := r.Header.Get("Accept"); got != "*/*" {
			t.Errorf("unexpected Accept header: %q", got)
		}
		count++
		if count < 3 {
			w.WriteHeader(http.StatusInternalServerError)
		} else {
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(server.Close)

	res, err := retriesRequest(context.Background(), server.URL, newAPIClient(time.Second), retries, nil, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", res.StatusCode)
	}
	if count != 3 {
		t.Errorf("expected 3 attempts, got %d", count)
	}
	_ = res.Body.Close()
}

func TestRetriesRequestExhaustedReturnsError(t *testing.T) {
	retries := 1
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	res, err := retriesRequest(context.Background(), server.URL, newAPIClient(time.Second), retries, nil, nil, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if res != nil {
		_ = res.Body.Close()
		t.Errorf("expected nil response, got %v", res)
	}
	if count != retries {
		t.Errorf("expected %d attempts, got %d", retries, count)
	}
}

func TestRetriesRequestBackoffCanceled(t *testing.T) {
	retries := 3
	count := 0
	handled := make(chan struct{})
	var handledOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(http.StatusInternalServerError)
		handledOnce.Do(func() { close(handled) })
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		res, err := retriesRequest(ctx, server.URL, newAPIClient(time.Second), retries, nil, nil, nil)
		if res != nil {
			_ = res.Body.Close()
		}
		errCh <- err
	}()

	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("expected request to be handled")
	}

	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("expected retriesRequest to return after cancel")
	}
	if count != 1 {
		t.Errorf("expected 1 attempt, got %d", count)
	}
}

func TestRetriesRequestContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := retriesRequest(ctx, "http://example.com", newAPIClient(time.Second), 3, nil, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if res != nil {
		_ = res.Body.Close()
		t.Errorf("expected nil response, got %v", res)
	}
}

func TestRetriesRequestTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		recover bool
	}{
		{"exhausted", false},
		{"recovered", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useAdaptiveTestClock(t)
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if attempts.Add(1) == 2 && tc.recover {
					w.WriteHeader(http.StatusOK)
					return
				}
				<-r.Context().Done()
			}))
			t.Cleanup(server.Close)

			res, err := retriesRequest(t.Context(), server.URL, newAPIClient(200*time.Millisecond), 2, nil, nil, nil)
			if res != nil {
				_ = res.Body.Close()
			}
			if tc.recover {
				if err != nil || res == nil || res.StatusCode != http.StatusOK {
					t.Fatalf("response=%v, error=%v", res, err)
				}
			} else if !errors.Is(err, context.DeadlineExceeded) || res != nil {
				t.Fatalf("response=%v, error=%v, want deadline exceeded", res, err)
			}
			if got := attempts.Load(); got != 2 {
				t.Fatalf("attempts=%d, want 2", got)
			}
		})
	}
}

func TestRetriesRequestCallerDeadline(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	res, err := retriesRequest(ctx, server.URL, newAPIClient(5*time.Second), 3, nil, nil, nil)
	if res != nil {
		_ = res.Body.Close()
	}
	if res != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("response=%v, error=%v, want caller deadline exceeded", res, err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts=%d, want 1", got)
	}
}
