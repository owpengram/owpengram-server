package memory

import (
	"context"
	"sync"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

var _ store.BotProfileLocalizedStore = (*BotStore)(nil)

// botProfileExtras holds the localized texts and default admin rights of one
// memory BotStore. It lives beside the store (keyed by the store pointer)
// instead of in the BotStore struct so this feature stays in its own file.
type botProfileExtras struct {
	mu          sync.Mutex
	localized   map[int64]map[string]domain.BotLocalizedInfo
	adminRights map[[2]int64]domain.ChannelAdminRights // {bot, forChannels 0/1}
}

var botProfileExtrasByStore sync.Map // *BotStore -> *botProfileExtras

func (s *BotStore) profileExtras() *botProfileExtras {
	if extras, ok := botProfileExtrasByStore.Load(s); ok {
		return extras.(*botProfileExtras)
	}
	extras, _ := botProfileExtrasByStore.LoadOrStore(s, &botProfileExtras{
		localized:   make(map[int64]map[string]domain.BotLocalizedInfo),
		adminRights: make(map[[2]int64]domain.ChannelAdminRights),
	})
	return extras.(*botProfileExtras)
}

func (s *BotStore) SetBotLocalizedInfo(_ context.Context, botUserID int64, langCode string, upd domain.BotInfoUpdate) (int, error) {
	if _, ok := s.GetBotProfile(botUserID); !ok {
		return 0, domain.ErrBotNotFound
	}
	if langCode == "" {
		return 0, domain.ErrBotInfoInvalid
	}
	extras := s.profileExtras()
	extras.mu.Lock()
	byLang := extras.localized[botUserID]
	current := byLang[langCode]
	current.LangCode = langCode
	next := current.Apply(upd)
	switch {
	case next.IsZero():
		delete(byLang, langCode)
	case byLang == nil:
		extras.localized[botUserID] = map[string]domain.BotLocalizedInfo{langCode: next}
	default:
		if _, exists := byLang[langCode]; !exists && len(byLang) >= domain.MaxBotLocalizedLanguages {
			extras.mu.Unlock()
			return 0, domain.ErrBotLocalizedLimit
		}
		byLang[langCode] = next
	}
	extras.mu.Unlock()
	ver, ok := s.users.bumpBotInfoVersion(botUserID)
	if !ok {
		return 0, domain.ErrBotNotFound
	}
	return ver, nil
}

func (s *BotStore) GetBotLocalizedInfo(_ context.Context, botUserID int64, langCode string) (domain.BotLocalizedInfo, bool, error) {
	extras := s.profileExtras()
	extras.mu.Lock()
	defer extras.mu.Unlock()
	info, ok := extras.localized[botUserID][langCode]
	return info, ok, nil
}

func (s *BotStore) SetBotDefaultAdminRights(_ context.Context, botUserID int64, forChannels bool, rights domain.ChannelAdminRights) (int, error) {
	if _, ok := s.GetBotProfile(botUserID); !ok {
		return 0, domain.ErrBotNotFound
	}
	key := [2]int64{botUserID, 0}
	if forChannels {
		key[1] = 1
	}
	extras := s.profileExtras()
	extras.mu.Lock()
	if rights == (domain.ChannelAdminRights{}) {
		delete(extras.adminRights, key)
	} else {
		extras.adminRights[key] = rights
	}
	extras.mu.Unlock()
	ver, ok := s.users.bumpBotInfoVersion(botUserID)
	if !ok {
		return 0, domain.ErrBotNotFound
	}
	return ver, nil
}

func (s *BotStore) GetBotDefaultAdminRights(_ context.Context, botUserID int64, forChannels bool) (domain.ChannelAdminRights, bool, error) {
	key := [2]int64{botUserID, 0}
	if forChannels {
		key[1] = 1
	}
	extras := s.profileExtras()
	extras.mu.Lock()
	defer extras.mu.Unlock()
	rights, ok := extras.adminRights[key]
	return rights, ok, nil
}
