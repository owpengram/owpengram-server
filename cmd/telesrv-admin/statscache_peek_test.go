package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Peek is what the overview's 5-second poll reads storage through: it must
// never wait for the load, only start one, and then serve what it loaded.
func TestSWRCachePeekNeverWaits(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	cache := newSWRCache("test", time.Minute, func(ctx context.Context) (int, error) {
		<-release
		return int(calls.Add(1)), nil
	})

	done := make(chan bool, 1)
	go func() {
		_, _, ok := cache.Peek()
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("Peek reported a value before anything was loaded")
		}
	case <-time.After(time.Second):
		t.Fatal("Peek waited for the load")
	}
	// A second Peek while the load runs must not start another one.
	if _, _, ok := cache.Peek(); ok {
		t.Fatal("Peek reported a value while the first load was still running")
	}
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for {
		v, at, ok := cache.Peek()
		if ok {
			if v != 1 || at.IsZero() {
				t.Fatalf("Peek = %d at %v, want 1 with a load time", v, at)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Peek never served the background load")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("loads = %d, want 1", n)
	}
}

// A stale value comes back from Peek at once, with its own (old) time, while
// the refresh runs behind it.
func TestSWRCachePeekServesStaleAndRefreshes(t *testing.T) {
	var calls atomic.Int32
	cache := newSWRCache("test", time.Millisecond, func(ctx context.Context) (int, error) {
		return int(calls.Add(1)), nil
	})
	_, firstAt, err := cache.GetAt(context.Background())
	if err != nil || firstAt.IsZero() {
		t.Fatalf("GetAt = %v, %v", firstAt, err)
	}
	time.Sleep(5 * time.Millisecond)
	v, at, ok := cache.Peek()
	if !ok || v != 1 || !at.Equal(firstAt) {
		t.Fatalf("stale Peek = %d at %v ok=%v, want 1 at %v", v, at, ok, firstAt)
	}
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("stale Peek did not start a refresh")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// GetAt reports when the value it returns was loaded, so the page's
// "updated N min ago" is about that value and not about the request.
func TestSWRCacheGetAtReportsLoadTime(t *testing.T) {
	cache := newSWRCache("test", time.Hour, func(ctx context.Context) (int, error) {
		return 7, nil
	})
	before := time.Now()
	v, at, err := cache.GetAt(context.Background())
	if err != nil || v != 7 || at.Before(before) || at.After(time.Now()) {
		t.Fatalf("GetAt = %d at %v, %v", v, at, err)
	}
	time.Sleep(5 * time.Millisecond)
	_, again, _ := cache.GetAt(context.Background())
	if !again.Equal(at) {
		t.Fatalf("cached GetAt time moved: %v -> %v", at, again)
	}
}

// The stats caches must query through the capped pool, and nothing else may.
func TestReadStoreForStatsUsesStatsPool(t *testing.T) {
	mainPool, stats := &pgxpool.Pool{}, &pgxpool.Pool{}
	read := &readStore{pool: mainPool, blobBackendKind: "s3", statsPool: stats}
	got := read.forStats()
	if got.pool != stats || got.blobBackendKind != "s3" || got.statsPool != nil {
		t.Fatalf("forStats = %+v", got)
	}
	if read.pool != mainPool {
		t.Fatal("forStats changed the original store")
	}
	plain := &readStore{pool: mainPool}
	if plain.forStats() != plain {
		t.Fatal("forStats without a stats pool should be the store itself")
	}
	if caches := newStatsCaches(read); caches.read.pool != stats {
		t.Fatal("stats caches do not use the stats pool")
	}
}

// The stats pool carries the server-side statement cap and a small size.
func TestNewStatsPoolConfig(t *testing.T) {
	pool, err := newStatsPool(context.Background(), "postgres://u:p@127.0.0.1:1/owpg_test?sslmode=disable")
	if err != nil {
		t.Fatalf("newStatsPool: %v", err)
	}
	defer pool.Close()
	cfg := pool.Config()
	if cfg.MaxConns != statsPoolMaxConns {
		t.Fatalf("MaxConns = %d", cfg.MaxConns)
	}
	if got := cfg.ConnConfig.RuntimeParams["statement_timeout"]; got != "20000" {
		t.Fatalf("statement_timeout = %q", got)
	}
}
