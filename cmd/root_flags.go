/*
Copyright (c) 2024 sh4869221b <sh4869221b@gmail.com>
*/
package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var Version = "unset"

// ExecuteContext runs the default CLI and exits on error.
func ExecuteContext(ctx context.Context) {
	cmd := NewRootCommand(RootConfig{}, RootDeps{})
	cobra.CheckErr(cmd.ExecuteContext(ctx))
}

// NewRootCommand creates a fresh root command with flags bound to local config.
func NewRootCommand(cfg RootConfig, deps RootDeps) *cobra.Command {
	cfg = normalizeRootConfig(cfg)
	deps = normalizeRootDeps(deps)

	cmd := &cobra.Command{
		Use:           "go-nico-list",
		Short:         "niconico {user}/video url get video list",
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       cfg.Version,
	}
	cmd.SetOut(deps.Stdout)
	cmd.SetErr(deps.Stderr)

	flags := cmd.Flags()
	flags.IntVarP(&cfg.Comment, "comment", "c", cfg.Comment, "lower comment limit `number`")
	flags.StringVarP(&cfg.DateAfter, "dateafter", "a", cfg.DateAfter, "date `YYYYMMDD` after")
	flags.StringVarP(&cfg.DateBefore, "datebefore", "b", cfg.DateBefore, "date `YYYYMMDD` before")
	flags.BoolVarP(&cfg.URL, "url", "u", cfg.URL, "output id add url")

	flags.IntVarP(&cfg.Concurrency, "concurrency-targets", "T", cfg.Concurrency, "number of concurrent input targets")
	flags.IntVarP(&cfg.PageConcurrency, "concurrency-pages", "P", cfg.PageConcurrency, "number of concurrent page requests per target when totalCount is known")
	flags.IntVarP(&cfg.HTTPConcurrency, "concurrency-http", "H", cfg.HTTPConcurrency, "maximum command-wide HTTP requests (0 means no additional maximum)")
	flags.BoolVarP(&cfg.AdaptiveConcurrency, "concurrency-adaptive", "A", cfg.AdaptiveConcurrency, "automatically adjust target, page, and HTTP concurrency; explicit --concurrency-targets, --concurrency-pages, and --concurrency-http values fix their layer")
	flags.BoolVar(&cfg.HTTPMetrics, "http-metrics", cfg.HTTPMetrics, "log aggregate HTTP performance metrics")
	flags.DurationVar(&cfg.HTTPClientTimeout, "timeout", cfg.HTTPClientTimeout, "HTTP client timeout")
	flags.IntVar(&cfg.Retries, "retries", cfg.Retries, "maximum attempts per page, including the first (at least 1)")
	flags.Float64Var(&cfg.RateLimit, "rate-limit", cfg.RateLimit, "maximum requests per second (0 disables)")
	flags.DurationVar(&cfg.MinInterval, "min-interval", cfg.MinInterval, "minimum interval between requests (0 disables)")

	flags.StringVar(&cfg.InputFilePath, "input-file", cfg.InputFilePath, "read inputs from file (newline-separated)")
	flags.BoolVar(&cfg.ReadStdin, "stdin", cfg.ReadStdin, "read inputs from stdin (newline-separated)")
	flags.StringVar(&cfg.LogFilePath, "logfile", cfg.LogFilePath, "log output file path")
	flags.BoolVar(&cfg.ForceProgress, "progress", cfg.ForceProgress, "force enable progress output")
	flags.BoolVar(&cfg.NoProgress, "no-progress", cfg.NoProgress, "disable progress output")
	flags.BoolVar(&cfg.StrictInput, "strict", cfg.StrictInput, "return non-zero if any input is invalid")
	flags.BoolVar(&cfg.BestEffort, "best-effort", cfg.BestEffort, "ignore only fetch errors when setting the exit status")
	flags.BoolVar(&cfg.DedupeOutput, "dedupe", cfg.DedupeOutput, "remove duplicate output IDs before output")
	flags.BoolVar(&cfg.NoSortOutput, "no-sort", cfg.NoSortOutput, "skip sorting output IDs for faster output")
	flags.BoolVar(&cfg.JSONOutput, "json", cfg.JSONOutput, "emit JSON output to stdout")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return runRootCmdWithConfig(cmd, args, &cfg, deps)
	}
	return cmd
}
