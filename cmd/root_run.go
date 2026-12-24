package cmd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"

	"github.com/sh4869221b/go-nico-list/internal/logfile"
	"github.com/sh4869221b/go-nico-list/internal/niconico"
	"github.com/spf13/cobra"
)

// runRootCmdWithConfig fetches the requested targets and reports the command result.
func runRootCmdWithConfig(cmd *cobra.Command, args []string, cfg *RootConfig, deps RootDeps) (retErr error) {
	if err := validateFlagsFor(cfg); err != nil {
		return err
	}
	afterDate, beforeDate, err := parseDateRange(cfg.DateAfter, cfg.DateBefore)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	var stdin io.Reader
	if cfg.ReadStdin {
		stdin = cmd.InOrStdin()
	}

	runLogger := deps.Logger
	var safeLog *guardedLog
	if cfg.LogFilePath != "" {
		stdinInfo := openFileInfo(stdin)
		if err := validateInputLogPaths(cfg.InputFilePath, cfg.LogFilePath, stdinInfo); err != nil {
			return err
		}
		var logFile io.WriteCloser
		var err error
		if usesOSOpener(deps.OpenLogFile, defaultOpenLogFile) {
			logFile, err = logfile.Open(ctx, cfg.LogFilePath, nil)
		} else {
			logFile, err = deps.OpenLogFile(cfg.LogFilePath)
		}
		if err != nil {
			if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
				var empty bufferedOutput
				result := empty.write(cmd.OutOrStdout(), jsonInputs{}, cfg)
				if err := writeRunSummary(cmd.ErrOrStderr(), jsonInputs{}, 0, 0, result.count); err != nil {
					return err
				}
				return result.err
			}
			return err
		}
		defer func() {
			if err := logFile.Close(); retErr == nil && err != nil {
				retErr = err
			}
		}()
		var logWriter io.Writer = logFile
		if cfg.InputFilePath != "" || stdinInfo != nil {
			safeLog = &guardedLog{writer: logFile, info: openFileInfo(logFile)}
			if err := safeLog.checkInput(stdinInfo); err != nil {
				return err
			}
			if cfg.InputFilePath != "" {
				// Opening a new log can resolve a previously dangling input link.
				info, _ := os.Stat(cfg.InputFilePath)
				if err := safeLog.checkInput(info); err != nil {
					return err
				}
			}
			logWriter = safeLog
		}
		runLogger = slog.New(slog.NewJSONHandler(logWriter, nil))
	}
	control, targetConcurrency, pageConcurrency := resolveConcurrency(cmd, cfg)
	if cfg.HTTPMetrics {
		defer func() { runLogger.Info("http_metrics", "http", control.Snapshot()) }()
	}

	fetcher := targetFetcher{
		cfg: cfg, afterDate: afterDate, beforeDate: beforeDate,
		control: control, targetGate: control.NewWorkerGate(targetConcurrency),
		pageConcurrency: pageConcurrency, logger: runLogger,
		limiter: niconico.NewRateLimiter(cfg.RateLimit, cfg.MinInterval),
	}
	return fetcher.runPipeline(ctx, cancel, args, stdin, safeLog, deps, cmd.OutOrStdout(), cmd.ErrOrStderr())
}
