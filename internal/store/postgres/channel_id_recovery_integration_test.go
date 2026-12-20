package postgres

import (
	"context"
	"sync/atomic"
	"testing"

	"telesrv/internal/domain"
)

// staleChannelIDAllocator 模拟落后的 channel id 计数器：从 start 起按 1
// 步进，必然撞上已存在的 channel 主键。
type staleChannelIDAllocator struct {
	next    atomic.Int64
	atLeast atomic.Int64 // 记录 NextChannelIDAtLeast 被调用时的 floor
}

func (a *staleChannelIDAllocator) NextChannelID(_ context.Context) (int64, error) {
	return a.next.Add(1), nil
}

func (a *staleChannelIDAllocator) CurrentChannelID(_ context.Context) (int64, error) {
	return a.next.Load(), nil
}

func (a *staleChannelIDAllocator) NextChannelIDAtLeast(_ context.Context, floor int64) (int64, error) {
	a.atLeast.Store(floor)
	for {
		cur := a.next.Load()
		if cur < floor {
			if !a.next.CompareAndSwap(cur, floor) {
				continue
			}
		}
		return a.next.Add(1), nil
	}
}

// TestChannelStoreCreateChannelRecoversFromStaleIDCounter 验证计数器落后
// （Redis 快照回退 / 测试 fallback 分配器绕过 Redis 直写同一库）时，
// CreateChannel 经预检自愈拿到空闲 id，而非撞主键 500。
func TestChannelStoreCreateChannelRecoversFromStaleIDCounter(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	users := NewUserStore(pool)
	creator, err := users.Create(ctx, domain.User{AccessHash: 91, Phone: "+1673" + suffix + "01", FirstName: "StaleIDCreator"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	var channelIDs []int64
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = ANY($1::bigint[])", channelIDs)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", creator.ID)
	})

	// 先用默认 PG fallback 分配器造一个真实 channel（占住 max id）。
	seedStore := NewChannelStore(pool)
	seed, err := seedStore.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: creator.ID,
		Title:         "StaleSeed " + suffix,
		Megagroup:     true,
		Date:          1700000700,
	})
	if err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	channelIDs = append(channelIDs, seed.Channel.ID)

	// 落后计数器（模拟回退）的首次分配正好是 seed id，必撞；ids below it may
	// be free after other tests' cleanup, so starting further back is not a
	// guaranteed collision.
	stale := &staleChannelIDAllocator{}
	stale.next.Store(seed.Channel.ID - 1)
	staleStore := NewChannelStore(pool, WithChannelAllocators(stale, nil))
	// msgIDs 传 nil 会被 fallback 覆盖；channel pts 由 PG 事务直接维护。
	created, err := staleStore.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: creator.ID,
		Title:         "StaleRecovered " + suffix,
		Megagroup:     true,
		Date:          1700000701,
	})
	if err != nil {
		t.Fatalf("create channel with stale counter: %v", err)
	}
	channelIDs = append(channelIDs, created.Channel.ID)
	if created.Channel.ID <= seed.Channel.ID {
		t.Fatalf("recovered channel id = %d, want > seed id %d", created.Channel.ID, seed.Channel.ID)
	}
	if stale.atLeast.Load() < seed.Channel.ID {
		t.Fatalf("NextChannelIDAtLeast floor = %d, want >= seed id %d（应按表内最大 id 对账）", stale.atLeast.Load(), seed.Channel.ID)
	}
}

// TestChannelStoreCreateChannelNeverUsesNonPositiveID: a counter that hands
// out 0 (or less) must be reconciled like a collision; channel 0 used to be
// created and then broke retention ("channel 0 retention isolated").
func TestChannelStoreCreateChannelNeverUsesNonPositiveID(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	creator, err := NewUserStore(pool).Create(ctx, domain.User{AccessHash: 92, Phone: "+1673" + suffix + "02", FirstName: "ZeroIDCreator"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	var channelID int64
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", creator.ID)
	})

	zero := &staleChannelIDAllocator{}
	zero.next.Store(-1) // first NextChannelID returns 0
	created, err := NewChannelStore(pool, WithChannelAllocators(zero, nil)).CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: creator.ID,
		Title:         "ZeroID " + suffix,
		Megagroup:     true,
		Date:          1700000702,
	})
	if err != nil {
		t.Fatalf("create channel with zero counter: %v", err)
	}
	channelID = created.Channel.ID
	if created.Channel.ID <= 0 {
		t.Fatalf("created channel id = %d, want a positive id", created.Channel.ID)
	}
	var zeroRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM channels WHERE id <= 0`).Scan(&zeroRows); err != nil {
		t.Fatalf("count non-positive channel ids: %v", err)
	}
	if zeroRows != 0 {
		t.Fatalf("channels with id <= 0 = %d, want 0", zeroRows)
	}
}
