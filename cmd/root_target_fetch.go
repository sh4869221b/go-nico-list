package cmd

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/sh4869221b/go-nico-list/internal/niconico"
)

// targetFetcher holds the command-wide fetch settings and shared admission controller.
type targetFetcher struct {
	cfg                   *RootConfig
	afterDate, beforeDate time.Time
	control               *niconico.HTTPControl
	targetGate            *niconico.WorkerGate
	pageConcurrency       int
	logger                *slog.Logger
	limiter               *niconico.RateLimiter
}

// fetch selects the appropriate API for a parsed target, sharing retry and concurrency controls.
func (f targetFetcher) fetch(ctx context.Context, target inputTarget) ([]string, error) {
	fetch := niconico.GetVideoList
	baseURL := f.cfg.BaseURL
	if target.Type == targetTypeMylist {
		fetch = niconico.GetMylistVideoList
		if baseURL == defaultUserBaseURL {
			baseURL = defaultMylistBaseURL
		}
	}
	return fetch(ctx, target.ID, f.cfg.Comment, f.afterDate, f.beforeDate, baseURL, f.cfg.Retries, f.cfg.HTTPClientTimeout, f.limiter, f.pageConcurrency, f.logger, f.control)
}

// runPipeline joins input, fetch, diagnostic and output phases in ownership order.
func (f targetFetcher) runPipeline(ctx context.Context, cancel context.CancelFunc, args []string, stdin io.Reader, safeLog *guardedLog, deps RootDeps, out, errWriter io.Writer) error {
	stream := streamInputsWithConfig(ctx, cancel, args, f.cfg.InputFilePath, stdin, deps, safeLog)
	bar := newInputProgress(stream.progressTotal, errWriter, f.cfg, deps)
	output := newTargetOutput(out, f.cfg, cancel)
	input := targetInput{
		stream: stream.inputs, output: output, logger: f.logger,
		addProgress: func() { _ = bar.Add(1) },
	}
	fetchErrors := make(chan error, 1)
	fetchLogDone := logFetchErrors(f.logger, fetchErrors)
	reported := f.schedule(ctx, &input, output, fetchErrors)

	// Command-owned work has to finish; externally supplied readers and
	// openers may remain blocked after cancellation.
	<-stream.ownedDone
	output.closeBatches()
	close(fetchErrors)
	failures := <-fetchLogDone
	output.awaitWriter()
	var inputErr error
	select {
	case inputErr = <-stream.errs:
	default:
	}
	result := output.finish(f.logger, input.counts)
	return reportRun(errWriter, f.cfg, deps, input.counts, reported, failures, result, inputErr)
}

// schedule dispatches valid targets, joins all admitted workers and keeps result ordering contiguous.
func (f targetFetcher) schedule(ctx context.Context, input *targetInput, output *targetOutput, fetchErrors chan<- error) int64 {
	var wg sync.WaitGroup
	var reportedTargets int64
	for {
		target, ok := input.next(ctx)
		if !ok {
			break
		}
		targetOrder := int(reportedTargets)
		if err := f.targetGate.Acquire(ctx); err != nil {
			if !output.streaming() {
				// Account for the already-read target in buffered modes without starting HTTP.
				reportedTargets++
				output.recordBuffered(target, targetOrder, nil, nil)
				input.addProgress()
			}
			break
		}
		reportedTargets++
		wg.Add(1)
		go func(target inputTarget, targetOrder int) {
			defer wg.Done()
			defer f.targetGate.Release()
			defer input.addProgress()
			items, err := f.fetch(ctx, target)
			output.recordBuffered(target, targetOrder, items, err)
			if err != nil {
				fetchErrors <- err
			}
			output.sendBatch(items)
		}(target, targetOrder)
	}
	wg.Wait()
	return reportedTargets
}
