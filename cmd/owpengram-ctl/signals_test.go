package main

import (
	"os"
	"os/signal"
	"slices"
	"syscall"
	"testing"
)

func TestStopSignalsHandleSIGHUPUnlessIgnored(t *testing.T) {
	if !slices.Contains(stopSignals(), os.Signal(syscall.SIGHUP)) {
		t.Fatal("SIGHUP (terminal closed) does not stop ctl cleanly")
	}
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	if slices.Contains(stopSignals(), os.Signal(syscall.SIGHUP)) {
		t.Fatal("SIGHUP is handled although it was ignored (nohup)")
	}
}
