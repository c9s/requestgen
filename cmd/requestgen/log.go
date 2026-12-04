package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
)

// Diagnostics go to the default log/slog logger, which writes to stderr at
// slog.LevelInfo and above. -debug lowers the level to slog.LevelDebug; the
// requestgen package logs through the same logger.

func debugEnabled() bool {
	return slog.Default().Enabled(context.Background(), slog.LevelDebug)
}

// debugf formats only when debug logging is on: some messages print whole
// packages with %#v.
func debugf(format string, args ...any) {
	if debugEnabled() {
		slog.Debug(fmt.Sprintf(format, args...)) //nolint:gosec // CLI diagnostics on the user's own stderr
	}
}

func warnf(format string, args ...any) {
	slog.Warn(fmt.Sprintf(format, args...))
}

func errorf(format string, args ...any) {
	slog.Error(fmt.Sprintf(format, args...))
}

// fatalf prints the error to stderr and exits with status 1.
func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "requestgen: "+format+"\n", args...)
	os.Exit(1)
}
