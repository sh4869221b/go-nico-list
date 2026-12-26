package niconico

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	retryBaseDelay = 100 * time.Millisecond
	retryMaxDelay  = 30 * time.Second
)

var (
	timeNow = time.Now
	sleepFn = sleepWithContext
)

var defaultTransport, _ = http.DefaultTransport.(*http.Transport)

// Concurrent pages share one API host. Reuse idle connections up to the
// existing global pool limit without modifying the process-wide transport.
var apiTransport = sync.OnceValue(func() *http.Transport {
	transport := defaultTransport.Clone()
	transport.MaxIdleConnsPerHost = transport.MaxIdleConns
	return transport
})

func newAPIClient(timeout time.Duration) *http.Client {
	client := &http.Client{Timeout: timeout}
	if defaultTransport != nil && http.DefaultTransport == defaultTransport {
		client.Transport = apiTransport()
	}
	return client
}

// nextRetryDelay calculates the next backoff delay, honoring Retry-After when larger.
func nextRetryDelay(retryAfter time.Duration, attempt int) time.Duration {
	wait := retryBaseDelay
	for i := 1; i < attempt && wait < retryMaxDelay; i++ {
		wait = min(wait*2, retryMaxDelay)
	}
	return max(retryAfter, wait)
}

// retriesRequest issues a GET request with retries and rate limiting. If provided,
// readOK owns each HTTP 200 body and can request another attempt.
func retriesRequest(ctx context.Context, url string, client *http.Client, retries int, limiter *RateLimiter, control *HTTPControl, readOK func(res *http.Response, lastAttempt bool) (retry bool, err error)) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Frontend-Id", "6")
	req.Header.Set("Accept", "*/*")
	adaptive := control != nil && control.adaptive != nil

	var lastErr error
	var delay time.Duration
	var adaptiveRetryAt time.Time
	for attempt := 1; attempt <= retries; attempt++ {
		var res *http.Response
		if adaptive {
			res, err = adaptiveHTTPAttempt(client, req, attempt, adaptiveRetryAt, limiter, control)
			adaptiveRetryAt = time.Time{}
		} else {
			if err := waitForHTTPAttempt(ctx, limiter, delay, control); err != nil {
				return nil, err
			}
			res, err = performHTTPAttempt(client, req, attempt, control, nil)
		}
		delay = 0
		if err != nil {
			// Client.Timeout can expire while the caller still has time to retry.
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return nil, err
			}
			lastErr = err
		} else {
			if body, ok := res.Body.(*controlledBody); ok && body.adaptive != nil {
				adaptiveRetryAt = body.adaptive.retryAt
			}
			switch res.StatusCode {
			case http.StatusOK:
				if readOK == nil {
					return res, nil
				}
				retry, err := readOK(res, attempt == retries)
				if !retry {
					return nil, err
				}
				lastErr = err
			case http.StatusNotFound:
				return res, nil
			default:
				delay = retryAfterDelay(res)
				_ = res.Body.Close()
				lastErr = fmt.Errorf("unexpected status: %d", res.StatusCode)
			}
		}

		if attempt == retries {
			return nil, lastErr
		}

		delay = nextRetryDelay(delay, attempt)
		if adaptive && adaptiveRetryAt.IsZero() {
			adaptiveRetryAt = timeNow().Add(delay)
		}
	}

	return nil, lastErr
}

// sleepWithContext waits for the duration or returns early on context cancellation.
func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// retryAfterDelay parses Retry-After for 429 responses and returns a delay.
func retryAfterDelay(res *http.Response) time.Duration {
	if res == nil || res.StatusCode != http.StatusTooManyRequests {
		return 0
	}
	value := strings.TrimSpace(res.Header.Get("Retry-After"))
	if value == "" {
		return 0
	}
	digits := strings.TrimPrefix(value, "+")
	if seconds, err := strconv.ParseUint(digits, 10, 64); err == nil {
		if seconds > uint64(math.MaxInt64/time.Second) {
			return time.Duration(math.MaxInt64)
		}
		return time.Duration(seconds) * time.Second
	} else if errors.Is(err, strconv.ErrRange) && strings.Trim(digits, "0123456789") == "" {
		return time.Duration(math.MaxInt64)
	}
	if parsed, err := http.ParseTime(value); err == nil {
		if delay := parsed.Sub(timeNow()); delay > 0 {
			return delay
		}
	}
	return 0
}
