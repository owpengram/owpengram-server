package memory

import (
	"context"
	"sort"
	"sync"

	"telesrv/internal/domain"
)

type feedUserChannelKey struct {
	userID    int64
	channelID int64
}

type feedReadKey struct {
	userID   int64
	filterID int
}

// FeedStore is the in-memory store.FeedStore used by rpc tests and local runs.
// Post queries read the channel store it was built with.
type FeedStore struct {
	mu            sync.Mutex
	channels      *ChannelStore
	subscriptions map[feedUserChannelKey]int
	settings      map[int64]domain.FeedSettings
	reads         map[feedReadKey]domain.FeedPosition
	hidden        map[feedUserChannelKey]int
	forYou        forYouState
	// feedExcluded: channels an operator took out of For You.
	feedExcluded map[int64]bool
}

// NewFeedStore creates a FeedStore over channels (may be nil: post queries then
// return nothing).
func NewFeedStore(channels *ChannelStore) *FeedStore {
	return &FeedStore{
		channels:      channels,
		subscriptions: make(map[feedUserChannelKey]int),
		settings:      make(map[int64]domain.FeedSettings),
		reads:         make(map[feedReadKey]domain.FeedPosition),
		hidden:        make(map[feedUserChannelKey]int),
		feedExcluded:  make(map[int64]bool),
	}
}

func (s *FeedStore) AddNewsSubscription(_ context.Context, userID, channelID int64, date int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := feedUserChannelKey{userID: userID, channelID: channelID}
	if _, ok := s.subscriptions[key]; ok {
		return false, nil
	}
	s.subscriptions[key] = date
	return true, nil
}

func (s *FeedStore) RemoveNewsSubscription(_ context.Context, userID, channelID int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := feedUserChannelKey{userID: userID, channelID: channelID}
	if _, ok := s.subscriptions[key]; !ok {
		return false, nil
	}
	delete(s.subscriptions, key)
	return true, nil
}

func (s *FeedStore) GetNewsSubscription(_ context.Context, userID, channelID int64) (domain.FeedNewsSubscription, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	date, ok := s.subscriptions[feedUserChannelKey{userID: userID, channelID: channelID}]
	if !ok {
		return domain.FeedNewsSubscription{}, false, nil
	}
	return domain.FeedNewsSubscription{ChannelID: channelID, SubscribedAt: date}, true, nil
}

func (s *FeedStore) ListNewsSubscriptions(_ context.Context, userID int64) ([]domain.FeedNewsSubscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.FeedNewsSubscription
	for key, date := range s.subscriptions {
		if key.userID == userID {
			out = append(out, domain.FeedNewsSubscription{ChannelID: key.channelID, SubscribedAt: date})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChannelID < out[j].ChannelID })
	if len(out) > domain.MaxFeedSourceChannels {
		out = out[:domain.MaxFeedSourceChannels]
	}
	return out, nil
}

func (s *FeedStore) NewsSubscribedChannels(_ context.Context, userID int64, channelIDs []int64) (map[int64]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int64]bool)
	for _, id := range channelIDs {
		if _, ok := s.subscriptions[feedUserChannelKey{userID: userID, channelID: id}]; ok {
			out[id] = true
		}
	}
	return out, nil
}

func (s *FeedStore) GetFeedSettings(_ context.Context, userID int64) (domain.FeedSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings[userID].Clone(), nil
}

func (s *FeedStore) SaveFeedSettings(_ context.Context, userID int64, settings domain.FeedSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[userID] = settings.Clone()
	return nil
}

func (s *FeedStore) GetFeedReadPosition(_ context.Context, userID int64, filterID int) (domain.FeedPosition, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pos, ok := s.reads[feedReadKey{userID: userID, filterID: filterID}]
	return pos, ok, nil
}

func (s *FeedStore) AdvanceFeedReadPosition(_ context.Context, userID int64, filterID int, pos domain.FeedPosition) (domain.FeedPosition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := feedReadKey{userID: userID, filterID: filterID}
	if cur, ok := s.reads[key]; ok && domain.CompareFeedPositions(pos, cur) <= 0 {
		return cur, nil
	}
	s.reads[key] = pos
	return pos, nil
}

func (s *FeedStore) SetChannelHidden(_ context.Context, userID, channelID int64, hidden bool, date int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := feedUserChannelKey{userID: userID, channelID: channelID}
	if hidden {
		s.hidden[key] = date
	} else {
		delete(s.hidden, key)
	}
	return nil
}

func (s *FeedStore) ListHiddenChannels(_ context.Context, userID int64, offset, limit int) ([]domain.FeedHiddenChannel, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []domain.FeedHiddenChannel
	for key, date := range s.hidden {
		if key.userID == userID {
			all = append(all, domain.FeedHiddenChannel{ChannelID: key.channelID, HiddenAt: date})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].HiddenAt != all[j].HiddenAt {
			return all[i].HiddenAt > all[j].HiddenAt
		}
		return all[i].ChannelID > all[j].ChannelID
	})
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > domain.MaxFeedHiddenChannelsLimit {
		limit = domain.MaxFeedHiddenChannelsLimit
	}
	if offset >= len(all) {
		return nil, total, nil
	}
	all = all[offset:]
	if len(all) > limit {
		all = all[:limit]
	}
	return all, total, nil
}

func (s *FeedStore) ListMemberBroadcastChannels(_ context.Context, userID int64) ([]domain.FeedMemberChannel, error) {
	if s.channels == nil {
		return nil, nil
	}
	cs := s.channels
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	var out []domain.FeedMemberChannel
	for channelID, channel := range cs.channels {
		if channel.Deleted || !channel.Broadcast || channel.Megagroup {
			continue
		}
		member, ok := cs.members[channelID][userID]
		if !ok || member.Status != domain.ChannelMemberActive || member.BannedRights.ViewMessages {
			continue
		}
		item := domain.FeedMemberChannel{
			ChannelID:      channelID,
			ReadInboxMaxID: member.ReadInboxMaxID,
			Creator:        member.Role == domain.ChannelRoleCreator,
		}
		if dialog, ok := cs.dialogs[userID][channelID]; ok {
			item.FolderID = dialog.FolderID
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChannelID < out[j].ChannelID })
	if len(out) > domain.MaxFeedSourceChannels {
		out = out[:domain.MaxFeedSourceChannels]
	}
	return out, nil
}

// feedMessageVisibleLocked mirrors the PostgreSQL feed filter: a removed or
// view-banned viewer sees nothing; an active member does not see posts before
// its available_min_id.
func (cs *ChannelStore) feedMessageVisibleLocked(viewerUserID int64, msg domain.ChannelMessage) bool {
	if msg.Deleted || msg.Action != nil {
		return false
	}
	member, ok := cs.members[msg.ChannelID][viewerUserID]
	if !ok {
		return true
	}
	if member.Status == domain.ChannelMemberKicked || member.BannedRights.ViewMessages {
		return false
	}
	if member.Status == domain.ChannelMemberActive && member.AvailableMinID > 0 && msg.ID <= member.AvailableMinID {
		return false
	}
	return true
}

func (s *FeedStore) ListFeedMessages(_ context.Context, viewerUserID int64, req domain.FeedMessagesRequest) (domain.ChannelHistory, error) {
	if s.channels == nil || viewerUserID == 0 || len(req.ChannelIDs) == 0 {
		return domain.ChannelHistory{}, nil
	}
	limit := req.Limit
	if limit <= 0 || limit > domain.MaxFeedLimit {
		limit = domain.MaxFeedLimit
	}
	cs := s.channels
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	var msgs []domain.ChannelMessage
	seen := make(map[int64]struct{}, len(req.ChannelIDs))
	for _, channelID := range req.ChannelIDs {
		if _, ok := seen[channelID]; ok {
			continue
		}
		seen[channelID] = struct{}{}
		channel, ok := cs.channels[channelID]
		if !ok || channel.Deleted || !channel.Broadcast || channel.Megagroup {
			continue
		}
		// A news-only subscriber reads through the public preview: once the
		// channel turns private only members keep seeing its posts.
		if member, ok := cs.members[channelID][viewerUserID]; channel.Username == "" && (!ok || member.Status != domain.ChannelMemberActive) {
			continue
		}
		for _, msg := range cs.messages[channelID] {
			if !cs.feedMessageVisibleLocked(viewerUserID, msg) {
				continue
			}
			pos := domain.FeedPositionOf(msg)
			if !req.Offset.IsZero() && domain.CompareFeedPositions(pos, req.Offset) >= 0 {
				continue
			}
			if !req.MaxPosition.IsZero() && domain.CompareFeedPositions(pos, req.MaxPosition) > 0 {
				continue
			}
			if !req.MinPosition.IsZero() && domain.CompareFeedPositions(pos, req.MinPosition) <= 0 {
				continue
			}
			msgs = append(msgs, msg)
		}
	}
	sort.Slice(msgs, func(i, j int) bool {
		return domain.CompareFeedPositions(domain.FeedPositionOf(msgs[i]), domain.FeedPositionOf(msgs[j])) > 0
	})
	if len(msgs) > limit {
		msgs = msgs[:limit]
	}
	out := domain.ChannelHistory{Count: len(msgs)}
	channelSeen := make(map[int64]struct{})
	for _, msg := range msgs {
		out.Messages = append(out.Messages, cloneChannelMessage(msg))
		if _, ok := channelSeen[msg.ChannelID]; ok {
			continue
		}
		channelSeen[msg.ChannelID] = struct{}{}
		out.Channels = append(out.Channels, cloneChannel(cs.channels[msg.ChannelID]))
	}
	cs.populateChannelMessagesReactionsLocked(viewerUserID, out.Channels, out.Messages)
	return out, nil
}

func (s *FeedStore) FeedChannelReadMaxIDs(_ context.Context, channelIDs []int64, pos domain.FeedPosition) (map[int64]int, error) {
	if s.channels == nil || len(channelIDs) == 0 || pos.IsZero() {
		return nil, nil
	}
	cs := s.channels
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	out := make(map[int64]int)
	for _, channelID := range channelIDs {
		for _, msg := range cs.messages[channelID] {
			if msg.Deleted || domain.CompareFeedPositions(domain.FeedPositionOf(msg), pos) > 0 {
				continue
			}
			if msg.ID > out[channelID] {
				out[channelID] = msg.ID
			}
		}
	}
	return out, nil
}
