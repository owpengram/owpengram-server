package rpc

import (
	"context"
	"errors"
	"strings"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-misc: the sticker set of a supergroup. channels.setStickers stores
// it (an administrator with change_info), channelFull shows it with
// can_set_stickers, and the Bot API offers setChatStickerSet /
// deleteChatStickerSet and getChat's sticker_set_name /
// can_set_sticker_set. Without the store the old behaviour stays: only the
// empty set is accepted.

// ChannelStickerSetService keeps one sticker set id per supergroup (0 =
// none).
type ChannelStickerSetService interface {
	ChannelStickerSet(ctx context.Context, channelID int64) (int64, error)
	SetChannelStickerSet(ctx context.Context, channelID, setID int64) error
}

// setChannelStickerSet stores the set channels.setStickers names; the
// caller already checked change_info and that the chat is a supergroup.
func (r *Router) setChannelStickerSet(ctx context.Context, channelID int64, input tg.InputStickerSetClass) error {
	if _, empty := input.(*tg.InputStickerSetEmpty); empty || input == nil {
		if err := r.deps.ChannelStickerSets.SetChannelStickerSet(ctx, channelID, 0); err != nil {
			return internalErr()
		}
		return nil
	}
	set, _, err := r.resolveInstallableStickerSet(ctx, input)
	if err != nil {
		return err
	}
	// Only a regular sticker set can be a group's sticker set (custom emoji
	// sets go through channels.setEmojiStickers, masks never).
	if set.Deleted || userStickerSetKind(set) != domain.StickerSetKindStickers {
		return stickersetInvalidErr()
	}
	if err := r.deps.ChannelStickerSets.SetChannelStickerSet(ctx, channelID, set.ID); err != nil {
		return internalErr()
	}
	return nil
}

// channelStickerSet resolves the supergroup's sticker set; found is false
// when there is none or it no longer exists.
func (r *Router) channelStickerSet(ctx context.Context, channelID int64) (domain.StickerSet, bool) {
	if r.deps.ChannelStickerSets == nil || r.deps.Files == nil || channelID <= 0 {
		return domain.StickerSet{}, false
	}
	setID, err := r.deps.ChannelStickerSets.ChannelStickerSet(ctx, channelID)
	if err != nil || setID == 0 {
		return domain.StickerSet{}, false
	}
	set, _, found, err := r.deps.Files.ResolveStickerSet(ctx, domain.StickerSetRef{Kind: domain.StickerSetRefByID, ID: setID})
	if err != nil || !found || set.ID != setID || set.Deleted {
		return domain.StickerSet{}, false
	}
	return set, true
}

// applyGroupStickerSetToChannelFull fills channelFull.stickerset and
// can_set_stickers. It runs after the projection cache, so a change shows at
// once.
func (r *Router) applyGroupStickerSetToChannelFull(ctx context.Context, channelID int64, megagroup, canChangeInfo bool, full *tg.ChannelFull) {
	if full == nil || !megagroup || r.deps.ChannelStickerSets == nil {
		return
	}
	full.CanSetStickers = canChangeInfo
	if set, ok := r.channelStickerSet(ctx, channelID); ok {
		full.SetStickerset(tgStickerSet(set))
	}
}

// channelFullChatIsMegagroup reports whether the projected channel object in
// chats is a supergroup.
func channelFullChatIsMegagroup(chats []tg.ChatClass, channelID int64) bool {
	for _, chat := range chats {
		if channel, ok := chat.(*tg.Channel); ok && channel.ID == channelID {
			return channel.Megagroup
		}
	}
	return false
}

// BotAPISetChatStickerSet implements setChatStickerSet (a set name) and
// deleteChatStickerSet (an empty name).
func (r *Router) BotAPISetChatStickerSet(ctx context.Context, botID, chatID int64, name string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrOnlySupergroups)
	if err != nil {
		return false, err
	}
	if !view.Channel.Megagroup {
		return false, errors.New(botAPIErrOnlySupergroups)
	}
	if !channelMemberCanChangeInfo(view.Self) {
		return false, errors.New("CHAT_ADMIN_REQUIRED")
	}
	if r.deps.ChannelStickerSets == nil {
		return false, errors.New("METHOD_NOT_FOUND")
	}
	var input tg.InputStickerSetClass = &tg.InputStickerSetEmpty{}
	if name = strings.TrimSpace(name); name != "" {
		input = &tg.InputStickerSetShortName{ShortName: name}
	}
	if _, err := r.onChannelsSetStickers(botAPIAdminContext(ctx, botID), &tg.ChannelsSetStickersRequest{
		Channel:    botAPIInputChannel(view.Channel.ID),
		Stickerset: input,
	}); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// botAPIGroupStickerSet fills getChat's sticker_set_name and
// can_set_sticker_set.
func (r *Router) botAPIGroupStickerSet(ctx context.Context, view domain.ChannelView, out *domain.BotAPIChatFullInfo) {
	if out == nil || !view.Channel.Megagroup || r.deps.ChannelStickerSets == nil {
		return
	}
	out.CanSetStickerSet = channelMemberCanChangeInfo(view.Self)
	if set, ok := r.channelStickerSet(ctx, view.Channel.ID); ok {
		out.StickerSetName = set.ShortName
	}
}
