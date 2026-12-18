package memory

import (
	"context"
	"math"
	"sort"
	"strings"

	"telesrv/internal/domain"
)

type feedPostFeedbackKey struct {
	userID int64
	key    domain.FeedPostKey
}

// forYouState keeps the For You state; served is keyed by user id, then by
// permanent auth key id (device).
type forYouState struct {
	interests   map[int64][]int
	feedback    map[feedPostFeedbackKey]domain.FeedFeedbackKind
	affinity    map[int64]map[int64]domain.FeedChannelAffinity
	served      map[int64]map[int64]map[domain.FeedPostKey]domain.ForYouServed
	initialized bool
}

func (s *FeedStore) forYouLocked() *forYouState {
	if !s.forYou.initialized {
		s.forYou = forYouState{
			interests:   make(map[int64][]int),
			feedback:    make(map[feedPostFeedbackKey]domain.FeedFeedbackKind),
			affinity:    make(map[int64]map[int64]domain.FeedChannelAffinity),
			served:      make(map[int64]map[int64]map[domain.FeedPostKey]domain.ForYouServed),
			initialized: true,
		}
	}
	return &s.forYou
}

func (s *FeedStore) ListForYouCandidates(_ context.Context, viewerUserID int64, req domain.ForYouCandidatesRequest) (domain.ForYouCandidates, error) {
	out := domain.ForYouCandidates{Channels: map[int64]domain.ForYouChannel{}}
	if s.channels == nil || viewerUserID == 0 {
		return out, nil
	}
	perChannel := req.PerChannel
	if perChannel <= 0 || perChannel > domain.MaxForYouPostsPerChannel {
		perChannel = domain.MaxForYouPostsPerChannel
	}
	maxChannels := req.MaxChannels
	if maxChannels <= 0 || maxChannels > domain.MaxForYouCandidateChannels {
		maxChannels = domain.MaxForYouCandidateChannels
	}
	query := strings.ToLower(strings.TrimSpace(req.Query))

	s.mu.Lock()
	hidden := make(map[int64]bool)
	for key := range s.hidden {
		if key.userID == viewerUserID {
			hidden[key.channelID] = true
		}
	}
	subscribed := make(map[int64]bool)
	for key := range s.subscriptions {
		if key.userID == viewerUserID {
			subscribed[key.channelID] = true
		}
	}
	disliked := make(map[domain.FeedPostKey]bool)
	for key, kind := range s.forYouLocked().feedback {
		if key.userID == viewerUserID && kind < 0 {
			disliked[key.key] = true
		}
	}
	excluded := make(map[int64]bool, len(s.feedExcluded))
	for id := range s.feedExcluded {
		excluded[id] = true
	}
	s.mu.Unlock()
	createdBefore := req.CreatedBefore
	if createdBefore <= 0 {
		createdBefore = math.MaxInt32
	}

	cs := s.channels
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	channels := make([]domain.Channel, 0, len(cs.channels))
	for _, ch := range cs.channels {
		if ch.Deleted || !ch.Broadcast || ch.Megagroup || ch.Scam || ch.Fake || ch.Username == "" || hidden[ch.ID] {
			continue
		}
		// Quality gates, as in the Postgres query (the memory store keeps no
		// account freezes, so the owner's standing is not checked here).
		if excluded[ch.ID] || ch.PhotoID == 0 || ch.Date > createdBefore ||
			(!ch.Verified && memoryOrdinaryMembers(cs.members[ch.ID]) < req.MinMembers) {
			continue
		}
		if member, ok := cs.members[ch.ID][viewerUserID]; ok &&
			(member.Status == domain.ChannelMemberKicked || member.BannedRights.ViewMessages) {
			continue
		}
		channels = append(channels, ch)
	}
	sort.Slice(channels, func(i, j int) bool {
		if channels[i].ParticipantsCount != channels[j].ParticipantsCount {
			return channels[i].ParticipantsCount > channels[j].ParticipantsCount
		}
		return channels[i].ID < channels[j].ID
	})
	if len(channels) > maxChannels {
		channels = channels[:maxChannels]
	}
	for _, ch := range channels {
		member, isMember := cs.members[ch.ID][viewerUserID]
		info := domain.ForYouChannel{
			ID:           ch.ID,
			Title:        ch.Title,
			About:        ch.About,
			Username:     ch.Username,
			Participants: ch.ParticipantsCount,
			Following:    subscribed[ch.ID] || (isMember && member.Status == domain.ChannelMemberActive),
		}
		msgs := cs.messages[ch.ID]
		taken := 0
		for i := len(msgs) - 1; i >= 0 && taken < perChannel; i-- {
			msg := msgs[i]
			if msg.Deleted || msg.Action != nil {
				continue
			}
			hasMedia := msg.Media != nil
			if msg.Body == "" && !hasMedia {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(msg.Body), query) && !strings.Contains(strings.ToLower(ch.Title), query) {
				continue
			}
			if disliked[domain.FeedPostKey{ChannelID: ch.ID, MsgID: msg.ID}] {
				continue
			}
			taken++
			if msg.Date < req.Since {
				continue
			}
			reactions := 0
			for _, list := range cs.reactions[ch.ID][msg.ID] {
				reactions += len(list)
			}
			out.Posts = append(out.Posts, domain.ForYouCandidate{
				ChannelID:  ch.ID,
				MsgID:      msg.ID,
				GroupedID:  msg.GroupedID,
				Date:       msg.Date,
				Views:      msg.ViewsCount,
				Reactions:  reactions,
				HasMedia:   hasMedia,
				TextLength: len([]rune(msg.Body)),
				Text:       truncateForYouText(msg.Body),
				MediaClass: domain.ForYouMediaClassOf(msg.Media),
			})
			out.Channels[ch.ID] = info
		}
	}
	return out, nil
}

func (s *FeedStore) ListFeedPostsByPicks(_ context.Context, viewerUserID int64, picks []domain.ForYouPick) (domain.ChannelHistory, error) {
	if s.channels == nil || viewerUserID == 0 || len(picks) == 0 {
		return domain.ChannelHistory{}, nil
	}
	cs := s.channels
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	out := domain.ChannelHistory{}
	seen := make(map[domain.FeedPostKey]struct{})
	channelSeen := make(map[int64]struct{})
	for _, pick := range picks {
		for _, msg := range cs.messages[pick.ChannelID] {
			if msg.Deleted {
				continue
			}
			if msg.ID != pick.MsgID && (pick.GroupedID == 0 || msg.GroupedID != pick.GroupedID) {
				continue
			}
			key := domain.FeedPostKey{ChannelID: msg.ChannelID, MsgID: msg.ID}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out.Messages = append(out.Messages, cloneChannelMessage(msg))
			if _, ok := channelSeen[msg.ChannelID]; !ok {
				channelSeen[msg.ChannelID] = struct{}{}
				out.Channels = append(out.Channels, cloneChannel(cs.channels[msg.ChannelID]))
			}
		}
	}
	out.Count = len(out.Messages)
	cs.populateChannelMessagesReactionsLocked(viewerUserID, out.Channels, out.Messages)
	return out, nil
}

func (s *FeedStore) GetFeedInterests(_ context.Context, userID int64) ([]int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, ok := s.forYouLocked().interests[userID]
	return append([]int(nil), ids...), ok, nil
}

func (s *FeedStore) SetFeedInterests(_ context.Context, userID int64, categoryIDs []int, _ int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forYouLocked().interests[userID] = append([]int{}, categoryIDs...)
	return nil
}

func (s *FeedStore) SetFeedPostFeedback(_ context.Context, userID int64, key domain.FeedPostKey, kind domain.FeedFeedbackKind, _ int) (domain.FeedFeedbackKind, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.forYouLocked()
	fk := feedPostFeedbackKey{userID: userID, key: key}
	prev := state.feedback[fk]
	state.feedback[fk] = kind
	return prev, nil
}

func (s *FeedStore) ListFeedChannelAffinity(_ context.Context, userID int64) (map[int64]domain.FeedChannelAffinity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int64]domain.FeedChannelAffinity)
	for id, a := range s.forYouLocked().affinity[userID] {
		out[id] = a
	}
	return out, nil
}

func (s *FeedStore) AddFeedChannelAffinity(_ context.Context, userID int64, deltas map[int64]float64, now int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.forYouLocked()
	byChannel := state.affinity[userID]
	if byChannel == nil {
		byChannel = make(map[int64]domain.FeedChannelAffinity)
		state.affinity[userID] = byChannel
	}
	for id, delta := range deltas {
		cur := byChannel[id]
		updated := cur.UpdatedAt
		if now > updated {
			updated = now
		}
		byChannel[id] = domain.FeedChannelAffinity{Score: domain.DecayedFeedAffinity(cur, now) + delta, UpdatedAt: updated}
	}
	return nil
}

func (s *FeedStore) ListForYouServed(_ context.Context, userID, authKeyID int64, since int) ([]domain.ForYouServed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.ForYouServed
	for _, item := range s.forYouLocked().served[userID][authKeyID] {
		if item.ServedAt >= since {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ServedAt != out[j].ServedAt {
			return out[i].ServedAt > out[j].ServedAt
		}
		return out[i].SessionID > out[j].SessionID
	})
	return out, nil
}

func (s *FeedStore) RecordForYouServed(_ context.Context, userID, authKeyID, sessionID int64, keys []domain.FeedPostKey, now int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.forYouLocked()
	devices := state.served[userID]
	if devices == nil {
		devices = make(map[int64]map[domain.FeedPostKey]domain.ForYouServed)
		state.served[userID] = devices
	}
	// Pruned per account (every device), like the Postgres store.
	for device, served := range devices {
		for key, item := range served {
			if item.ServedAt < now-domain.ForYouServedRetentionSeconds {
				delete(served, key)
			}
		}
		if len(served) == 0 {
			delete(devices, device)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	served := devices[authKeyID]
	if served == nil {
		served = make(map[domain.FeedPostKey]domain.ForYouServed)
		devices[authKeyID] = served
	}
	for _, key := range keys {
		served[key] = domain.ForYouServed{Key: key, SessionID: sessionID, ServedAt: now}
	}
	return nil
}

func memoryOrdinaryMembers(members map[int64]domain.ChannelMember) int {
	n := 0
	for _, m := range members {
		if m.Status == domain.ChannelMemberActive && m.Role == domain.ChannelRoleMember {
			n++
		}
	}
	return n
}

func truncateForYouText(body string) string {
	runes := []rune(body)
	if len(runes) > domain.ForYouCandidateTextRunes {
		runes = runes[:domain.ForYouCandidateTextRunes]
	}
	return string(runes)
}

func (s *FeedStore) SetChannelFeedExcluded(_ context.Context, channelID int64, excluded bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.feedExcluded[channelID] == excluded {
		return false, nil
	}
	if excluded {
		if s.feedExcluded == nil {
			s.feedExcluded = make(map[int64]bool)
		}
		s.feedExcluded[channelID] = true
	} else {
		delete(s.feedExcluded, channelID)
	}
	return true, nil
}

func (s *FeedStore) ChannelFeedExcluded(_ context.Context, channelID int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.feedExcluded[channelID], nil
}
