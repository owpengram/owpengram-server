package bots

import (
	"context"

	"go.uber.org/zap"
)

// wave5-managed: @BotFather's "Bot Management" page, the switch behind
// user.bot_can_manage_bots: with it on, users may create bots that this bot
// manages (a request_managed_bot button, a t.me/newbot link, a Mini App).
const (
	bfManage    = "smb"  // Bot Management page
	bfManageSet = "smbs" // :<0|1>
)

func init() {
	botFatherBotActions[bfManage] = 1
	botFatherBotActions[bfManageSet] = 2
}

func botFatherManagePage(bot ownedBot) botReply {
	id := bot.user.ID
	enabled := bot.profile.Managed.CanManageBots
	var t menuText
	t.plain("Bot Management is currently ")
	t.bold(onOff(enabled))
	t.plain(" for ")
	t.mention("@" + bot.user.Username)
	t.plain(".")
	if enabled {
		t.plain(" Users can create bots managed by this bot. The bot can get and replace their tokens and choose who may use them.")
	} else {
		t.plain("\n\nTurn it on to let users create their own bots that this bot manages.")
	}
	button := "Turn on"
	if enabled {
		button = "Turn off"
	}
	return t.reply(menuKeyboard(
		bfRow(bfButton(button, bfData(bfManageSet, id, bfFlag(!enabled)))),
		botFatherBackToSettings(id),
	))
}

// botFatherManageTap answers the two Bot Management actions.
func (s *Service) botFatherManageTap(ctx context.Context, userID int64, bot ownedBot, action string, flag bool) botReply {
	if action == bfManageSet && flag != bot.profile.Managed.CanManageBots {
		if err := s.SetCanManageBots(ctx, bot.user.ID, flag); err != nil {
			s.log.Error("botfather menu: set bot management", zap.Int64("bot_user_id", bot.user.ID), zap.Error(err))
			var t menuText
			t.plain(botFatherInternalText)
			return t.reply(menuKeyboard(botFatherBackToSettings(bot.user.ID)))
		}
		if fresh, _, found, err := s.botFatherMenuBot(ctx, userID, bot.user.ID); err == nil && found {
			bot = fresh
		}
	}
	return botFatherManagePage(bot)
}
