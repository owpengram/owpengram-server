package rpc

import (
	"context"
	"sync"
	"time"

	"telesrv/internal/domain"
)

// deletedChannelTombstoneInterval bounds how often one user is re-sent the
// tombstone of one deleted channel. Android answers updateChannel with a
// channels.getFullChannel, which fails again with CHANNEL_PRIVATE; without the
// bound that would loop.
const deletedChannelTombstoneInterval = 10 * time.Minute

// deletedChannelTombstoneMaxEntries caps the limiter's memory. Past the cap the
// expired entries are dropped first; if it is still full it starts over, which
// at worst repeats one tombstone push per user and channel.
const deletedChannelTombstoneMaxEntries = 100_000

type deletedChannelTombstoneKey struct {
	userID    int64
	channelID int64
}

// deletedChannelTombstoneLimiter remembers when a deleted channel's tombstone
// was last pushed to a user. The zero value is ready to use.
type deletedChannelTombstoneLimiter struct {
	mu   sync.Mutex
	sent map[deletedChannelTombstoneKey]time.Time
}

func (l *deletedChannelTombstoneLimiter) allow(userID, channelID int64, now time.Time) bool {
	key := deletedChannelTombstoneKey{userID: userID, channelID: channelID}
	l.mu.Lock()
	defer l.mu.Unlock()
	if last, ok := l.sent[key]; ok && now.Sub(last) < deletedChannelTombstoneInterval {
		return false
	}
	if l.sent == nil {
		l.sent = make(map[deletedChannelTombstoneKey]time.Time)
	}
	if len(l.sent) >= deletedChannelTombstoneMaxEntries {
		for k, at := range l.sent {
			if now.Sub(at) >= deletedChannelTombstoneInterval {
				delete(l.sent, k)
			}
		}
		if len(l.sent) >= deletedChannelTombstoneMaxEntries {
			l.sent = make(map[deletedChannelTombstoneKey]time.Time)
		}
	}
	l.sent[key] = now
	return true
}

// channelLookupErr maps a failed channel lookup to its RPC error. A deleted
// channel answers CHANNEL_PRIVATE (see channelInvalidErr); in addition, when
// the caller proved it knows the channel (matching access_hash), the channel's
// tombstone is pushed to it: updateChannel with channelForbidden in chats, the
// same update channels.deleteChannel fans out. Channels deleted outside that
// RPC (moderation SQL, or members offline at the time) thereby still reach the
// state Telegram clients act on: Android deletes the dialog on updateChannel
// with a forbidden chat, tdesktop/iOS/Web K drop it on channelForbidden.
func (r *Router) channelLookupErr(ctx context.Context, userID int64, ref channelInputRef, err error) error {
	r.pushDeletedChannelTombstone(ctx, userID, ref, err)
	return channelInvalidErr(err)
}

func (r *Router) pushDeletedChannelTombstone(ctx context.Context, userID int64, ref channelInputRef, err error) {
	channel, ok := domain.DeletedChannelFromError(err)
	if !ok || userID == 0 || channel.ID != ref.ID {
		return
	}
	// Only to a caller that already holds the access hash: the tombstone
	// carries it and the title, which must not leak to id probing.
	if !ref.CheckAccessHash || ref.AccessHash != channel.AccessHash {
		return
	}
	if !r.deletedChannelTombstones.allow(userID, channel.ID, r.clock.Now()) {
		return
	}
	// pushUserMessage skips the calling session, which is the one retrying,
	// so it gets its own copy.
	r.pushCurrentSessionMessage(ctx, "push deleted channel tombstone", r.channelStateUpdates(userID, channel))
	r.pushUserUpdates(ctx, userID, r.channelStateUpdates(userID, channel))
}

// deletedChannelForbiddenView returns the channelForbidden projection of a
// deleted channel for channels.getChannels, which Telegram answers with
// channelForbidden rather than omitting the chat. Only for a caller that
// presents the channel's access hash.
func (r *Router) deletedChannelForbiddenView(ctx context.Context, userID int64, ref channelInputRef) (domain.ChannelView, bool) {
	if r.deps.Channels == nil || !ref.CheckAccessHash {
		return domain.ChannelView{}, false
	}
	_, err := r.deps.Channels.GetJoinableChannel(ctx, userID, ref.ID)
	channel, ok := domain.DeletedChannelFromError(err)
	if !ok || channel.ID != ref.ID || channel.AccessHash != ref.AccessHash {
		return domain.ChannelView{}, false
	}
	// A chat object alone does not make Android drop the dialog.
	r.pushDeletedChannelTombstone(ctx, userID, ref, err)
	return domain.ChannelView{Channel: channel, Forbidden: true}, true
}
