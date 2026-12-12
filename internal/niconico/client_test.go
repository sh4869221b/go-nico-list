package niconico

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGetVideoList(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		logger := slog.New(slog.DiscardHandler)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			page := r.URL.Query().Get("page")
			var resp string
			switch page {
			case "1":
				resp = `{"data":{"items":[{"essential":{"id":"sm1","registeredAt":"2024-01-01T00:00:00Z","count":{"comment":10}}},{"essential":{"id":"sm2","registeredAt":"2024-01-15T00:00:00Z","count":{"comment":5}}}]}}`
			case "2":
				resp = `{"data":{"items":[{"essential":{"id":"sm3","registeredAt":"2024-04-30T00:00:00Z","count":{"comment":20}}},{"essential":{"id":"sm4","registeredAt":"2024-05-01T00:00:00Z","count":{"comment":30}}}]}}`
			default:
				resp = `{"data":{"items":[]}}`
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(resp))
		})
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)

		after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

		got, err := GetVideoList(context.Background(), "12345", 5, after, before, server.URL, 1, time.Second, nil, 1, logger, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		expected := []string{"sm1", "sm3"}
		if !slices.Equal(got, expected) {
			t.Errorf("expected %v, got %v", expected, got)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		logger := slog.New(slog.DiscardHandler)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "invalid")
		})
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)

		after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

		_, err := GetVideoList(context.Background(), "12345", 5, after, before, server.URL, 1, time.Second, nil, 1, logger, nil)
		if err == nil {
			t.Fatalf("expected error, got nil")
		}
	})
}

func TestGetVideoListContextCanceled(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

	got, err := GetVideoList(ctx, "12345", 0, after, before, "http://fixture.invalid", 1, time.Second, nil, 1, logger, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty result, got %v", got)
	}
}

func TestGetVideoListHandleNotFound(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	count := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"data":{"items":[]}}`)
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

	got, err := GetVideoList(context.Background(), "12345", 0, after, before, server.URL, 1, time.Second, nil, 1, logger, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty result, got %v", got)
	}
	if count != 1 {
		t.Errorf("expected 1 attempt, got %d", count)
	}
}

func TestGetVideoListHandleServerError(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	count := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"data":{"items":[]}}`)
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

	_, err := GetVideoList(context.Background(), "12345", 0, after, before, server.URL, 2, time.Second, nil, 1, logger, nil)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if count != 2 {
		t.Errorf("expected 2 attempts, got %d", count)
	}
}

func TestGetVideoListPartialOnError(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case "1":
			_, _ = io.WriteString(w, `{"data":{"items":[{"essential":{"id":"sm1","registeredAt":"2024-01-10T00:00:00Z","count":{"comment":10}}}]}}`)
		case "2":
			// A populated page with no qualifying videos does not end pagination.
			_, _ = io.WriteString(w, `{"data":{"items":[{"essential":{"id":"sm2","registeredAt":"2024-01-10T00:00:00Z","count":{"comment":0}}}]}}`)
		case "3":
			_, _ = io.WriteString(w, `{"data":{"items":[{"essential":{"id":"sm3","registeredAt":"2024-01-10T00:00:00Z","count":{"comment":1}}}]}}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "invalid")
		}
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

	got, err := GetVideoList(context.Background(), "12345", 0, after, before, server.URL, 1, time.Second, nil, 1, logger, nil)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if !slices.Equal(got, []string{"sm1", "sm3"}) {
		t.Errorf("expected partial result, got %v", got)
	}
}

func TestGetVideoListPageConcurrencyReturnsPartialIDsOnFetchError(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			_, _ = io.WriteString(w, `{"meta":{"status":200},"data":{"totalCount":300,"items":[{"essential":{"id":"sm1","registeredAt":"2024-01-10T00:00:00Z","count":{"comment":10}}}]}}`)
		case "2":
			_, _ = io.WriteString(w, `{"meta":{"status":200},"data":{"totalCount":300,"items":[{"essential":{"id":"sm2","registeredAt":"2024-01-11T00:00:00Z","count":{"comment":10}}}]}}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "invalid")
		}
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	after := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2024, 4, 30, 0, 0, 0, 0, time.UTC)

	got, err := GetVideoList(context.Background(), "12345", 0, after, before, server.URL, 1, time.Second, nil, 2, logger, nil)
	if err == nil {
		t.Fatalf("expected error")
	}
	if !slices.Equal(got, []string{"sm1", "sm2"}) {
		t.Fatalf("unexpected partial ids: %v", got)
	}
}

func TestGetMylistVideoList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/mylists/847130") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("page") != "1" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"meta":{"status":200},"data":{"mylist":{"items":[]}}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"meta":{"status":200},"data":{"mylist":{"items":[{"video":{"id":"sm9","registeredAt":"2025-01-02T03:04:05Z","count":{"comment":12}}}]}}}`)
	}))
	t.Cleanup(server.Close)

	ids, err := GetMylistVideoList(
		context.Background(),
		"847130",
		0,
		time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC),
		server.URL,
		1,
		time.Second, nil, 1, slog.New(slog.DiscardHandler), nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(ids, []string{"sm9"}) {
		t.Fatalf("unexpected ids: %v", ids)
	}
}
