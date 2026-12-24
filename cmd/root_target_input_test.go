package cmd

import (
	"io"
	"log/slog"
	"slices"
	"testing"
)

func TestTargetInputClassifiesAndCountsInStreamOrder(t *testing.T) {
	cfg := newTestRootConfig()
	cfg.JSONOutput = true
	stream := make(chan string, 4)
	for _, value := range []string{"invalid one", "nicovideo.jp/user/7", "invalid two", "nicovideo.jp/mylist/9"} {
		stream <- value
	}
	close(stream)
	output := newTargetOutput(io.Discard, &cfg, func() {})
	progress := 0
	input := targetInput{stream: stream, output: output, logger: slog.New(slog.DiscardHandler), addProgress: func() { progress++ }}
	first, ok := input.next(t.Context())
	if !ok || first.Type != targetTypeUser || first.ID != "7" || input.counts != (jsonInputs{Total: 2, Valid: 1, Invalid: 1}) {
		t.Fatalf("first target = %+v, counters = %+v", first, input.counts)
	}
	second, ok := input.next(t.Context())
	if !ok || second.Type != targetTypeMylist || second.ID != "9" || input.counts != (jsonInputs{Total: 4, Valid: 2, Invalid: 2}) {
		t.Fatalf("second target = %+v, counters = %+v", second, input.counts)
	}
	if _, ok := input.next(t.Context()); ok {
		t.Fatal("unexpected third valid target")
	}
	if progress != 2 || !slices.Equal(output.buffered.invalidInputs, []string{"invalid one", "invalid two"}) {
		t.Fatalf("progress=%d invalid=%v", progress, output.buffered.invalidInputs)
	}
}
