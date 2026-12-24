package cmd

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// reportRun writes the summary and resolves errors in the command's established priority order.
func reportRun(errWriter io.Writer, cfg *RootConfig, deps RootDeps, inputs jsonInputs, reportedTargets int64, failures fetchFailures, outputResult outputWriteResult, inputErr error) error {
	if shouldShowProgressWithConfig(errWriter, cfg, deps) {
		if _, err := fmt.Fprintln(errWriter); err != nil {
			return err
		}
	}
	if err := writeRunSummary(errWriter, inputs, reportedTargets-failures.count, failures.count, outputResult.count); err != nil {
		return err
	}
	if outputResult.err != nil {
		return outputResult.err
	}
	if inputErr != nil {
		return inputErr
	}
	if cfg.StrictInput && inputs.Invalid > 0 {
		return errors.New("invalid input detected")
	}
	if cfg.BestEffort {
		return nil
	}
	return failures.first
}

// writeRunSummary writes the stable stderr summary consumed by CLI callers.
func writeRunSummary(out io.Writer, inputs jsonInputs, fetchOK, fetchErr int64, outputCount int) error {
	_, err := fmt.Fprintf(out, "summary inputs=%d valid=%d invalid=%d fetch_ok=%d fetch_err=%d output_count=%d\n",
		inputs.Total, inputs.Valid, inputs.Invalid, fetchOK, fetchErr, outputCount)
	return err
}

// fetchFailures records the number of failed targets and the first error reported.
type fetchFailures struct {
	count int64
	first error
}

// logFetchErrors logs target failures as they arrive and reports the final count and first error.
func logFetchErrors(logger *slog.Logger, fetchErrors <-chan error) <-chan fetchFailures {
	done := make(chan fetchFailures, 1)
	go func() {
		var failures fetchFailures
		for err := range fetchErrors {
			logger.Error("failed to get video list", "error", err)
			failures.count++
			if failures.first == nil {
				failures.first = err
			}
		}
		done <- failures
	}()
	return done
}
