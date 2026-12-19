package memory

import (
	"context"
	"sort"
	"sync"

	"telesrv/internal/domain"
)

// wave3-small: channels banned as message senders, kept beside the store
// (keyed by store) so the shared ChannelStore struct stays untouched.
var memorySenderChatBans sync.Map // *ChannelStore -> map[int64]map[int64]domain.ChannelBannedSenderChat

func (s *ChannelStore) senderChatBansLocked() map[int64]map[int64]domain.ChannelBannedSenderChat {
	v, _ := memorySenderChatBans.LoadOrStore(s, map[int64]map[int64]domain.ChannelBannedSenderChat{})
	return v.(map[int64]map[int64]domain.ChannelBannedSenderChat)
}

func (s *ChannelStore) SetChannelSenderChatBanned(_ context.Context, req domain.SetChannelSenderChatBanRequest) (domain.SetChannelSenderChatBanResult, error) {
	if req.UserID == 0 || req.ChannelID == 0 || req.SenderChatID == 0 {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	channel, member, err := s.channelAndMemberLocked(req.UserID, req.ChannelID)
	if err != nil {
		return domain.SetChannelSenderChatBanResult{}, err
	}
	if !domain.CanBanChannelMembers(member) {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelAdminRequired
	}
	if sender, ok := s.channels[req.SenderChatID]; !ok || sender.Deleted || req.SenderChatID == req.ChannelID {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	all := s.senderChatBansLocked()
	prev, wasBanned := all[req.ChannelID][req.SenderChatID]
	left := domain.ChannelMember{ChannelID: req.ChannelID, SenderChatID: req.SenderChatID, Status: domain.ChannelMemberLeft}
	out := domain.SetChannelSenderChatBanResult{Channel: channel, Previous: left}
	if wasBanned {
		out.Previous = domain.BannedSenderChatMember(prev)
	}
	if wasBanned == req.Banned {
		out.Current = out.Previous
		return out, nil
	}
	logType := domain.ChannelAdminLogParticipantUnban
	if req.Banned {
		ban := domain.ChannelBannedSenderChat{ChannelID: req.ChannelID, SenderChatID: req.SenderChatID, KickedBy: req.UserID, Date: req.Date}
		if all[req.ChannelID] == nil {
			all[req.ChannelID] = map[int64]domain.ChannelBannedSenderChat{}
		}
		all[req.ChannelID][req.SenderChatID] = ban
		out.Current = domain.BannedSenderChatMember(ban)
		logType = domain.ChannelAdminLogParticipantBan
	} else {
		delete(all[req.ChannelID], req.SenderChatID)
		out.Current = left
	}
	prevLog, curLog := out.Previous, out.Current
	s.appendChannelAdminLogLocked(domain.ChannelAdminLogEvent{
		ChannelID: req.ChannelID, UserID: req.UserID, Date: req.Date, Type: logType,
		PrevParticipant: &prevLog, NewParticipant: &curLog,
	})
	out.Changed = true
	return out, nil
}

func (s *ChannelStore) ChannelSenderChatBanned(_ context.Context, channelID, senderChatID int64) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.senderChatBansLocked()[channelID][senderChatID]
	return ok, nil
}

func (s *ChannelStore) ListChannelBannedSenderChats(_ context.Context, channelID int64, limit int) ([]domain.ChannelBannedSenderChat, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.ChannelBannedSenderChat, 0)
	for _, ban := range s.senderChatBansLocked()[channelID] {
		out = append(out, ban)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date > out[j].Date
		}
		return out[i].SenderChatID > out[j].SenderChatID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *ChannelStore) SenderChatChannels(_ context.Context, ids []int64) ([]domain.Channel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Channel, 0, len(ids))
	for _, id := range ids {
		if ch, ok := s.channels[id]; ok && !ch.Deleted {
			out = append(out, cloneChannel(ch))
		}
	}
	return out, nil
}
