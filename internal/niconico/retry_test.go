package niconico

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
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
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(done)
	}))
	t.Cleanup(server.Close)

	timeout := 50 * time.Millisecond
	res, err := retriesRequest(context.Background(), server.URL, newAPIClient(timeout), 3, nil, nil, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline exceeded, got %v", err)
	}
	if res != nil {
		_ = res.Body.Close()
		t.Errorf("expected nil response, got %v", res)
	}

	waitTimeout := time.Second
	if deadline, ok := t.Deadline(); ok {
		if remaining := time.Until(deadline) / 2; remaining > 0 {
			waitTimeout = remaining
		}
	}

	select {
	case <-done:
	case <-time.After(waitTimeout):
		t.Fatal("expected handler to observe timeout")
	}
}
