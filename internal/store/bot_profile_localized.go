package store

import (
	"context"

	"telesrv/internal/domain"
)

// BotProfileLocalizedStore keeps the per-language bot texts and the default
// administrator rights a bot asks for (Bot API setMyName/setMyDescription/
// setMyShortDescription with language_code, setMyDefaultAdministratorRights).
// Both bump the bot's bot_info_version so clients refetch the bot info.
type BotProfileLocalizedStore interface {
	// SetBotLocalizedInfo applies upd to one language (never ""); a language
	// left with no override is deleted.
	SetBotLocalizedInfo(ctx context.Context, botUserID int64, langCode string, upd domain.BotInfoUpdate) (newVersion int, err error)
	GetBotLocalizedInfo(ctx context.Context, botUserID int64, langCode string) (domain.BotLocalizedInfo, bool, error)
	// SetBotDefaultAdminRights stores the rights for groups or channels; zero
	// rights delete them.
	SetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool, rights domain.ChannelAdminRights) (newVersion int, err error)
	GetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool) (domain.ChannelAdminRights, bool, error)
}
