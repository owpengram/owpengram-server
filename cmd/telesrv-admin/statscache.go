package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// The overview and Storage pages open on aggregate queries that scan every
// stored file (StorageStats, the per-account usage list). On a real server
// those take seconds, and the pages used to sit on skeletons for all of it.
//
// swrCache answers from the last result and refreshes it in the background
// once it is older than `fresh` (stale-while-revalidate). Only the very first
// call, before anything was ever loaded, waits for the query -- and main warms
// the caches at start-up, so normally not even that one does.
//
// Serving stale is only right while "stale" means seconds or minutes. When
// nobody has opened the panel for hours, the cached value can be from another
// day (the overview once showed "Messages today: 1" in the afternoon, from a
// value cached just after midnight UTC). Past maxStale the read waits for a
// fresh load instead, and falls back to the old value only if that fails.
type swrCache[T any] struct {
	name     string
	fresh    time.Duration
	maxStale time.Duration // 0 = always serve stale
	load     func(context.Context) (T, error)

	mu         sync.Mutex
	value      T
	loaded     bool
	at         time.Time
	refreshing bool

	// flight makes every load of this cache share one query: the warm-up, a
	// page view while nothing is cached yet and the background refresh. A
	// storage scan can take minutes on a real server, and before this each of
	// them started its own, piling up until the panel's pool was exhausted and
	// even the sign-in check hung.
	flight singleflight.Group
}

func newSWRCache[T any](name string, fresh time.Duration, load func(context.Context) (T, error)) *swrCache[T] {
	return &swrCache[T]{name: name, fresh: fresh, load: load}
}

// refreshTimeout bounds a shared load; it runs detached from the request that
// triggered it (other callers may be waiting on it too), so it needs a
// deadline of its own. Generous: a whole-storage scan on a busy server can take
// minutes, and a deadline it never makes would rerun it forever.
const refreshTimeout = 10 * time.Minute

// loadShared runs the cache's query once for every concurrent caller and
// stores the result. A caller whose own context ends stops waiting; the query
// carries on for the others and for the cache.
func (c *swrCache[T]) loadShared(ctx context.Context) (T, error) {
	ch := c.flight.DoChan("load", func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
		defer cancel()
		value, err := c.load(loadCtx)
		if err != nil {
			return value, err
		}
		c.store(value)
		return value, nil
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			var zero T
			return zero, res.Err
		}
		return res.Val.(T), nil
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// withMaxStale sets how old a cached value may be and still be served without
// waiting; see the type comment.
func (c *swrCache[T]) withMaxStale(d time.Duration) *swrCache[T] {
	c.maxStale = d
	return c
}

func (c *swrCache[T]) Get(ctx context.Context) (T, error) {
	c.mu.Lock()
	if c.loaded {
		value := c.value
		age := time.Since(c.at)
		// Too old to show: load now -- unless a load is already running, in
		// which case this caller gets the old value rather than a second query.
		if c.maxStale > 0 && age > c.maxStale && !c.refreshing {
			c.refreshing = true
			c.mu.Unlock()
			fresh, err := c.loadShared(ctx)
			c.mu.Lock()
			c.refreshing = false
			c.mu.Unlock()
			if err != nil {
				log.Printf("admin: reloading stale %s failed: %v", c.name, err)
				return value, nil
			}
			return fresh, nil
		}
		if age > c.fresh && !c.refreshing {
			c.refreshing = true
			go c.refresh()
		}
		c.mu.Unlock()
		return value, nil
	}
	c.mu.Unlock()

	// Nothing cached yet: this caller waits for the one shared load, whose
	// result seeds the cache.
	return c.loadShared(ctx)
}

func (c *swrCache[T]) refresh() {
	_, err := c.loadShared(context.Background())
	c.mu.Lock()
	c.refreshing = false
	c.mu.Unlock()
	if err != nil {
		// The previous value keeps being served; the next read retries.
		log.Printf("admin: refreshing %s failed: %v", c.name, err)
	}
}

func (c *swrCache[T]) store(value T) {
	c.mu.Lock()
	c.value = value
	c.loaded = true
	c.at = time.Now()
	c.mu.Unlock()
}

// Invalidate makes the next read refresh in the background (still answering
// from the old value), e.g. right after an action that changed the numbers.
func (c *swrCache[T]) Invalidate() {
	c.mu.Lock()
	// Just past fresh, not the zero time: stale enough to refresh in the
	// background, not so old that the next read would wait (maxStale).
	if c.loaded {
		c.at = time.Now().Add(-c.fresh - time.Nanosecond)
	}
	c.mu.Unlock()
}

// warmAttempts/warmBackoff: the panel can start before the database it reads
// (owpengram-ctl brings the embedded PostgreSQL up alongside it), so warming
// retries, waiting a little longer each time, for about two minutes in all.
const (
	warmAttempts = 12
	warmBackoff  = 2 * time.Second
)

// Warm loads the value ahead of the first page view, retrying while the
// database is not up yet. A page view that comes first simply loads it itself.
func (c *swrCache[T]) Warm(ctx context.Context) {
	var err error
	for attempt := 1; attempt <= warmAttempts; attempt++ {
		c.mu.Lock()
		loaded := c.loaded
		c.mu.Unlock()
		if loaded {
			return
		}
		if _, err = c.loadShared(ctx); err == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(attempt) * warmBackoff):
		}
	}
	log.Printf("admin: warming %s failed: %v", c.name, err)
}

// storageUsagePage is one cached page of the per-account storage list.
type storageUsagePage struct {
	rows    []AccountStorageRow
	hasMore bool
}

// statsCaches holds the cached aggregates. Only the unfiltered first page of
// the per-account list is cached, per sort order: that is what the Storage
// page opens on; searches and later pages always query live.
type statsCaches struct {
	read      *readStore
	storage   *swrCache[StorageStatsRow]
	dashboard *swrCache[DashboardCounts]
	activity  *swrCache[DashboardActivity]
	online    *swrCache[OnlineCurve]

	mu        sync.Mutex
	usageList map[string]*swrCache[storageUsagePage]
	// activityRanges holds the history for ranges other than the default 30
	// days, made when first asked for.
	activityRanges map[int]*swrCache[DashboardActivity]
}

const (
	storageStatsFresh   = 60 * time.Second
	dashboardCountFresh = 15 * time.Second
	storageListFresh    = 60 * time.Second
	storageListPageSize = 50
	// The history is read from the stats tables (cheap); a minute keeps the
	// "peak today" next to Online now current.
	activityFresh = time.Minute
	onlineFresh   = time.Minute

	// Older than this, a value is reloaded before it is shown (see swrCache).
	dashboardCountMaxStale = 2 * time.Minute
	activityMaxStale       = 15 * time.Minute
	storageMaxStale        = 10 * time.Minute
)

func newStatsCaches(read *readStore) *statsCaches {
	if read == nil {
		return nil
	}
	return &statsCaches{
		read:      read,
		storage:   newSWRCache("storage stats", storageStatsFresh, read.StorageStats).withMaxStale(storageMaxStale),
		dashboard: newSWRCache("dashboard counts", dashboardCountFresh, read.DashboardCounts).withMaxStale(dashboardCountMaxStale),
		activity: newSWRCache("dashboard activity", activityFresh, func(ctx context.Context) (DashboardActivity, error) {
			return read.DashboardActivityRange(ctx, activityDays)
		}).withMaxStale(activityMaxStale),
		online:         newSWRCache("dashboard online", onlineFresh, read.OnlineCurve).withMaxStale(activityMaxStale),
		usageList:      map[string]*swrCache[storageUsagePage]{},
		activityRanges: map[int]*swrCache[DashboardActivity]{},
	}
}

// activityFor is the history cache for the last `days` days (0 = all).
func (c *statsCaches) activityFor(days int) *swrCache[DashboardActivity] {
	if days == activityDays {
		return c.activity
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cache, ok := c.activityRanges[days]; ok {
		return cache
	}
	cache := newSWRCache(fmt.Sprintf("dashboard activity %dd", days), activityFresh, func(ctx context.Context) (DashboardActivity, error) {
		return c.read.DashboardActivityRange(ctx, days)
	}).withMaxStale(activityMaxStale)
	c.activityRanges[days] = cache
	return cache
}

func (c *statsCaches) storageList(sortBy string, sortDesc bool) *swrCache[storageUsagePage] {
	key := sortBy
	if sortDesc {
		key += ":desc"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cache, ok := c.usageList[key]; ok {
		return cache
	}
	cache := newSWRCache("storage list "+key, storageListFresh, func(ctx context.Context) (storageUsagePage, error) {
		rows, hasMore, err := c.read.ListAccountStorageUsage(ctx, "", sortBy, sortDesc, 0, storageListPageSize)
		return storageUsagePage{rows: rows, hasMore: hasMore}, err
	}).withMaxStale(storageMaxStale)
	c.usageList[key] = cache
	return cache
}

// invalidateStorage is called after anything that changes stored bytes.
func (c *statsCaches) invalidateStorage() {
	if c == nil {
		return
	}
	c.storage.Invalidate()
	c.mu.Lock()
	for _, cache := range c.usageList {
		cache.Invalidate()
	}
	c.mu.Unlock()
}

// warm fills the caches the overview and Storage pages open on.
func (c *statsCaches) warm(ctx context.Context) {
	if c == nil {
		return
	}
	var wg sync.WaitGroup
	for _, fn := range []func(context.Context){
		c.dashboard.Warm,
		c.activity.Warm,
		c.storage.Warm,
		c.storageList("bytes", true).Warm,
	} {
		wg.Add(1)
		go func(warm func(context.Context)) {
			defer wg.Done()
			warm(ctx)
		}(fn)
	}
	wg.Wait()
}
