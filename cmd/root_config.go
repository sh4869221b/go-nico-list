package cmd

import (
	"context"
	"io"
	"log/slog"
	"os"
	"reflect"
	"time"

	"github.com/schollz/progressbar/v3"
	"github.com/sh4869221b/go-nico-list/internal/logfile"
)

const (
	defaultUserBaseURL   = "https://nvapi.nicovideo.jp/v3"
	defaultMylistBaseURL = "https://nvapi.nicovideo.jp/v2"
)

// RootConfig contains all root command flag values and runtime defaults.
type RootConfig struct {
	Comment             int
	DateAfter           string
	DateBefore          string
	URL                 bool
	Concurrency         int
	PageConcurrency     int
	AdaptiveConcurrency bool
	HTTPConcurrency     int
	HTTPMetrics         bool
	Retries             int
	HTTPClientTimeout   time.Duration
	InputFilePath       string
	ReadStdin           bool
	LogFilePath         string
	ForceProgress       bool
	NoProgress          bool
	StrictInput         bool
	BestEffort          bool
	DedupeOutput        bool
	NoSortOutput        bool
	JSONOutput          bool
	RateLimit           float64
	MinInterval         time.Duration
	BaseURL             string
	Version             string
}

// RootDeps contains external dependencies used by the root command.
// Default file openers use the command context when passed to NewRootCommand.
type RootDeps struct {
	Stdout         io.Writer
	Stderr         io.Writer
	Logger         *slog.Logger
	OpenLogFile    func(string) (io.WriteCloser, error)
	ProgressBarNew func(int64, io.Writer, bool) *progressbar.ProgressBar
	OpenInputFile  func(string) (io.ReadCloser, error)
	IsTerminal     func(io.Writer) bool
}

// DefaultConfig returns the CLI's default root command configuration.
func DefaultConfig() RootConfig {
	return RootConfig{
		DateAfter:         "10000101",
		DateBefore:        "99991231",
		Concurrency:       3,
		PageConcurrency:   1,
		Retries:           10,
		HTTPClientTimeout: 10 * time.Second,
		BaseURL:           defaultUserBaseURL,
		Version:           Version,
	}
}

// DefaultDeps returns the root command's default OS-backed dependencies.
func DefaultDeps() RootDeps {
	return RootDeps{
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Logger:      slog.New(slog.NewJSONHandler(os.Stderr, nil)),
		OpenLogFile: defaultOpenLogFile,
		ProgressBarNew: func(max int64, writer io.Writer, visible bool) *progressbar.ProgressBar {
			return progressbar.NewOptions64(
				max,
				progressbar.OptionSetWriter(writer),
				progressbar.OptionSetVisibility(visible),
			)
		},
		OpenInputFile: defaultOpenInputFile,
		IsTerminal:    defaultIsTerminal,
	}
}

// defaultOpenLogFile opens a log for callers using DefaultDeps directly.
func defaultOpenLogFile(path string) (io.WriteCloser, error) {
	return logfile.OpenFile(path)
}

// defaultOpenInputFile opens an input without a command context.
func defaultOpenInputFile(path string) (io.ReadCloser, error) {
	return openOSInputFile(context.Background(), path, func() {})
}

// usesOSOpener recognizes defaults so the command can use context-aware I/O
// without replacing callbacks supplied by callers of DefaultDeps.
func usesOSOpener[T any](opener, defaultOpener func(string) (T, error)) bool {
	return opener == nil || reflect.ValueOf(opener).Pointer() == reflect.ValueOf(defaultOpener).Pointer()
}

// normalizeRootConfig fills omitted defaults before Cobra parses explicit flags.
func normalizeRootConfig(cfg RootConfig) RootConfig {
	defaults := DefaultConfig()
	if cfg.DateAfter == "" {
		cfg.DateAfter = defaults.DateAfter
	}
	if cfg.DateBefore == "" {
		cfg.DateBefore = defaults.DateBefore
	}
	if cfg.Concurrency == 0 {
		cfg.Concurrency = defaults.Concurrency
	}
	if cfg.PageConcurrency == 0 {
		cfg.PageConcurrency = defaults.PageConcurrency
	}
	if cfg.Retries == 0 {
		cfg.Retries = defaults.Retries
	}
	if cfg.HTTPClientTimeout == 0 {
		cfg.HTTPClientTimeout = defaults.HTTPClientTimeout
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaults.BaseURL
	}
	if cfg.Version == "" {
		cfg.Version = defaults.Version
	}
	return cfg
}

// normalizeRootDeps supplies missing dependencies, leaving file openers for the command context.
func normalizeRootDeps(deps RootDeps) RootDeps {
	defaults := DefaultDeps()
	if deps.Stdout == nil {
		deps.Stdout = defaults.Stdout
	}
	if deps.Stderr == nil {
		deps.Stderr = defaults.Stderr
	}
	if deps.Logger == nil {
		deps.Logger = defaults.Logger
	}
	if deps.ProgressBarNew == nil {
		deps.ProgressBarNew = defaults.ProgressBarNew
	}
	if deps.IsTerminal == nil {
		deps.IsTerminal = defaults.IsTerminal
	}
	return deps
}
