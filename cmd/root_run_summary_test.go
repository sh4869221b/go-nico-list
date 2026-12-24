package cmd

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestReportRunErrorPriority(t *testing.T) {
	fetchErr := errors.New("fetch error")
	readErr := errors.New("input error")
	writeErr := errors.New("stdout error")
	summaryErr := errors.New("stderr error")
	for _, tt := range []struct {
		name                           string
		strict, bestEffort             bool
		invalid                        int64
		outErr, inErr, stderrErr, want error
		wantStrict                     bool
	}{
		{name: "summary before everything", strict: true, bestEffort: true, invalid: 1, outErr: writeErr, inErr: readErr, stderrErr: summaryErr, want: summaryErr},
		{name: "output before input", strict: true, bestEffort: true, invalid: 1, outErr: writeErr, inErr: readErr, want: writeErr},
		{name: "input before strict", strict: true, bestEffort: true, invalid: 1, inErr: readErr, want: readErr},
		{name: "strict before best effort", strict: true, bestEffort: true, invalid: 1, wantStrict: true},
		{name: "best effort ignores only fetch errors", bestEffort: true},
		{name: "fetch failure", want: fetchErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newTestRootConfig()
			cfg.StrictInput, cfg.BestEffort = tt.strict, tt.bestEffort
			var stderr bytes.Buffer
			var out io.Writer = &stderr
			if tt.stderrErr != nil {
				out = errorWriter{err: tt.stderrErr}
			}
			err := reportRun(out, &cfg, newTestRootDeps(), jsonInputs{Total: 2 + tt.invalid, Valid: 2, Invalid: tt.invalid}, 2, fetchFailures{count: 1, first: fetchErr}, outputWriteResult{count: 3, err: tt.outErr}, tt.inErr)
			if tt.wantStrict {
				if err == nil || err.Error() != "invalid input detected" {
					t.Fatalf("strict input error = %v", err)
				}
			} else if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if tt.stderrErr == nil && !bytes.Contains(stderr.Bytes(), []byte("fetch_ok=1 fetch_err=1 output_count=3\n")) {
				t.Fatalf("missing summary: %q", stderr.String())
			}
		})
	}
}
