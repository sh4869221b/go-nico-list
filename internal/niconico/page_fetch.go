package niconico

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// maxPageBodyBytes allows generous metadata for a 100-item API page while
// bounding buffering even when Content-Length is absent or gzip is expanded.
const maxPageBodyBytes = 8 << 20

// Only retain buffers sized for ordinary pages after decoding.
const maxPooledPageBodyBytes = 128 << 10

// Leave room for bytes.Buffer.ReadFrom's last read without growing the buffer.
const pooledPageReadLimit = maxPooledPageBodyBytes - bytes.MinRead

var errPageBodyTooLarge = errors.New("response body exceeds 8 MiB limit")
var pageBodyBuffers = sync.Pool{New: func() any { return new(pageBodyBuffer) }}

type pageBodyBuffer struct {
	bytes.Buffer
	limited io.LimitedReader
}

type parsedPage struct {
	Items      []videoItem
	Status     int
	TotalCount *int
	NotFound   bool
}

// releaseItems consumes the page's owned item slice after callers finish using it.
func (p *parsedPage) releaseItems() {
	if len(p.Items) == pageSize {
		projectedPageItemPool.put((*[pageSize]videoItem)(p.Items))
	}
	p.Items = nil
}

// parsePageFunc decodes a page without retaining the input bytes on success.
type parsePageFunc func([]byte) (parsedPage, error)

// readPageBody reads at most one byte past the limit, reusing scratch space for typical pages.
// The returned byte count includes bytes received before a read error.
func readPageBody(r io.Reader, buffer *pageBodyBuffer) ([]byte, int, error) {
	body, err := buffer.read(r)
	if err != nil || len(body) < pooledPageReadLimit {
		return body, len(body), err
	}
	extra := pageBodyBuffers.Get().(*pageBodyBuffer)
	defer putPageBodyBuffer(extra)
	tail, err := extra.read(r)
	total := len(body) + len(tail)
	if err != nil {
		return nil, total, err
	}
	if len(tail) == 0 {
		return body, total, nil
	}
	if len(tail) < pooledPageReadLimit {
		return bytes.Join([][]byte{body, tail}, nil), total, nil
	}
	return readLargePageBody(r, body, tail, total)
}

func (b *pageBodyBuffer) read(r io.Reader) ([]byte, error) {
	b.limited = io.LimitedReader{R: r, N: pooledPageReadLimit}
	_, err := b.ReadFrom(&b.limited)
	b.limited.R = nil
	return b.Bytes(), err
}

// readLargePageBody assembles chunks only after EOF, avoiding a contiguous copy
// of an oversized body.
func readLargePageBody(r io.Reader, prefix, tail []byte, total int) ([]byte, int, error) {
	const maxChunkSize = 512 << 10
	chunks := make([][]byte, 2, 8)
	chunks[0], chunks[1] = prefix, tail
	chunk := make([]byte, 0, 16<<10)
	chunkSize := 64 << 10
	for {
		if len(chunk) == cap(chunk) {
			chunks = append(chunks, chunk)
			chunk = make([]byte, 0, min(chunkSize, maxPageBodyBytes+1-total))
			chunkSize = min(2*chunkSize, maxChunkSize)
		}
		n, err := r.Read(chunk[len(chunk):cap(chunk)])
		chunk = chunk[:len(chunk)+n]
		total += n
		if total > maxPageBodyBytes {
			return nil, total, errPageBodyTooLarge
		}
		if err == io.EOF {
			return bytes.Join(append(chunks, chunk), nil), total, nil
		}
		if err != nil {
			return nil, total, err
		}
	}
}

// putPageBodyBuffer resets reusable scratch space after the caller releases its contents.
func putPageBodyBuffer(buffer *pageBodyBuffer) {
	if buffer.Cap() <= maxPooledPageBodyBytes {
		buffer.Reset()
		pageBodyBuffers.Put(buffer)
	}
}

func fetchPage(
	ctx context.Context,
	url string,
	client *http.Client,
	retries int,
	limiter *RateLimiter,
	logger *slog.Logger,
	parsePage parsePageFunc,
	control *HTTPControl,
) (_ parsedPage, retErr error) {
	var metrics *HTTPMetrics
	if control != nil {
		metrics = control.metrics
	}
	metrics.addCounter("pages", 1)
	defer func() {
		if retErr != nil {
			metrics.addCounter("page_errors", 1)
		} else {
			metrics.addCounter("page_success", 1)
		}
	}()
	var page parsedPage
	res, err := retriesRequest(ctx, url, client, retries, limiter, control, func(res *http.Response, lastAttempt bool) (bool, error) {
		parsed, message, err := readPageResponse(res, parsePage, metrics)
		if err == nil {
			page = parsed
			if page.Status != http.StatusOK {
				logger.Warn("unexpected meta status", "status", page.Status)
			}
			return false, nil
		}
		if !lastAttempt && ctx.Err() == nil {
			netErr, ok := errors.AsType[net.Error](err)
			if errors.Is(err, io.ErrUnexpectedEOF) || (ok && netErr.Timeout()) {
				return true, err
			}
		}
		logger.Error(message, "error", err)
		return false, err
	})
	if err != nil {
		return parsedPage{}, err
	}
	if res != nil {
		_ = res.Body.Close()
		return parsedPage{NotFound: true}, nil
	}
	return page, nil
}

func readPageResponse(res *http.Response, parsePage parsePageFunc, metrics *HTTPMetrics) (parsedPage, string, error) {
	var started time.Time
	if metrics != nil {
		started = time.Now()
	}
	buffer := pageBodyBuffers.Get().(*pageBodyBuffer)
	body, bodyBytes, err := readPageBody(res.Body, buffer)
	if metrics != nil {
		metrics.observe("body_read", time.Since(started))
		metrics.addCounter("body_bytes", int64(bodyBytes))
		if err != nil {
			metrics.addCounter("body_errors", 1)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				metrics.addCounter("body_cancellations", 1)
			}
		}
	}
	_ = res.Body.Close()
	if err != nil {
		putPageBodyBuffer(buffer)
		return parsedPage{}, "failed to read response body", err
	}
	if metrics != nil {
		started = time.Now()
	}
	page, err := parsePage(body)
	if metrics != nil {
		metrics.observe("decode", time.Since(started))
		if err != nil {
			metrics.addCounter("decode_errors", 1)
		}
	}
	if err != nil {
		return parsedPage{}, "failed to unmarshal response body", err
	}
	putPageBodyBuffer(buffer)
	return page, "", nil
}
