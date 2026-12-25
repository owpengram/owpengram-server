package main

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// Issue #10: a failing decorative seed must not end startup; the server
// logs a WARN and goes on.
func TestDecorativeSeedFailedIsAWarning(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	err := decorativeSeedFailed(context.Background(), zap.New(core), "seed media", errors.New("import default set: broken file"), zap.String("dir", "data/sticker-seed"))
	if err != nil {
		t.Fatalf("decorativeSeedFailed = %v, want nil (startup goes on)", err)
	}
	entries := logs.All()
	if len(entries) != 1 || entries[0].Level != zapcore.WarnLevel {
		t.Fatalf("log entries = %+v, want one WARN", entries)
	}
	fields := entries[0].ContextMap()
	if fields["dir"] != "data/sticker-seed" || fields["error"] != "import default set: broken file" {
		t.Fatalf("warn fields = %v", fields)
	}
}

// A stop request during the seed still ends startup, as a clean stop rather
// than a failure.
func TestDecorativeSeedFailedStopsOnShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	core, logs := observer.New(zapcore.DebugLevel)
	err := decorativeSeedFailed(ctx, zap.New(core), "seed media", context.Canceled)
	if !errors.Is(err, errStoppedDuringStartup) {
		t.Fatalf("decorativeSeedFailed = %v, want errStoppedDuringStartup", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("a stop logged %d entries, want none", logs.Len())
	}
}
