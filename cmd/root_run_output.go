package cmd

import (
	"context"
	"io"
	"log/slog"
)

// targetOutput owns the buffered result collector or bounded streaming writer for one command.
type targetOutput struct {
	cfg      *RootConfig
	out      io.Writer
	buffered bufferedOutput
	batches  chan []string
	done     chan struct{}
	result   outputWriteResult
}

// newTargetOutput starts the streaming writer only when no sorting or JSON is requested.
func newTargetOutput(out io.Writer, cfg *RootConfig, cancel context.CancelFunc) *targetOutput {
	output := &targetOutput{out: out, cfg: cfg}
	if cfg.NoSortOutput && !cfg.JSONOutput {
		// Queue storage stays bounded independently of worker concurrency.
		output.batches = make(chan []string, 1)
		output.done = make(chan struct{})
		go func() {
			output.result = writeUnorderedOutput(out, output.batches, cfg, cancel)
			close(output.done)
		}()
	}
	return output
}

// streaming reports whether completed target batches go directly to the writer.
func (o *targetOutput) streaming() bool { return o.batches != nil }

// addInvalid records invalid inputs for JSON output; only the input consumer calls it.
func (o *targetOutput) addInvalid(input string) {
	if o.cfg.JSONOutput {
		o.buffered.invalidInputs = append(o.buffered.invalidInputs, input)
	}
}

// recordBuffered stores target results in buffered modes, preserving partial results.
func (o *targetOutput) recordBuffered(target inputTarget, order int, items []string, err error) {
	if !o.streaming() {
		o.buffered.addTarget(target, order, items, err, o.cfg.JSONOutput)
	}
}

// sendBatch transfers completed items even after input cancellation, unless the writer already exited.
func (o *targetOutput) sendBatch(items []string) {
	if o.streaming() && len(items) > 0 {
		select {
		case o.batches <- items:
		case <-o.done:
		}
	}
}

// closeBatches closes the producer side after the scheduler has joined every worker.
func (o *targetOutput) closeBatches() {
	if o.streaming() {
		close(o.batches)
	}
}

// awaitWriter joins the command-owned streaming writer before reading its result.
func (o *targetOutput) awaitWriter() {
	if o.streaming() {
		<-o.done
	}
}

// finish logs the output count and completes formatting after all producers have joined.
func (o *targetOutput) finish(logger *slog.Logger, inputs jsonInputs) outputWriteResult {
	if o.streaming() {
		logger.Info("video list", "count", o.result.count)
		return o.result
	}
	logger.Info("video list", "count", o.buffered.itemCount)
	return o.buffered.write(o.out, inputs, o.cfg)
}
