package cmd

import (
	"context"
	"log/slog"
)

// targetInput classifies the input stream and records diagnostics and input counts on one goroutine.
type targetInput struct {
	stream      <-chan string
	output      *targetOutput
	logger      *slog.Logger
	addProgress func()
	counts      jsonInputs
}

// next reads until a valid target, exhaustion or cancellation, reporting invalid inputs in order.
func (i *targetInput) next(ctx context.Context) (inputTarget, bool) {
	for {
		var input string
		var ok bool
		select {
		case <-ctx.Done():
			return inputTarget{}, false
		case input, ok = <-i.stream:
		}
		if !ok {
			return inputTarget{}, false
		}
		i.counts.Total++
		target, ok := parseInputTarget(input)
		if !ok {
			i.counts.Invalid++
			i.output.addInvalid(input)
			i.logger.Warn("invalid input", "input", input)
			i.addProgress()
			continue
		}
		i.counts.Valid++
		return target, true
	}
}
