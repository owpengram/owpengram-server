package bots

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// @BotFather's /mybots: Telegram's inline bot menu. One message lists the
// owner's bots; every tap edits that message in place (servicebot_menu.go,
// the same machinery as @premiumbot's menu), and every page has a « Back.
//
// Callback data is "bf:v1:<action>[:<bot id>[:<0|1>]]". The bot id in it is
// never trusted: every tap re-checks that the tapping user owns the bot
// (OwnsBot, then the owner's own bot list). Toggles carry the value they set,
// not "flip", so a double tap or a tap on an old copy of the page is
// idempotent. The version segment lets a future layout recognise buttons of
// an older message and answer them with a refreshed list instead of guessing.
//
// Pages that need typed input (Edit Name, Edit Commands, the inline
// placeholder, ...) enter the very same value steps the slash commands use,
// through applyBotChoice, so the next message the user sends goes through the
// existing validation in handleSetValue. Such a step is marked as started by
// the menu (botFatherDraftVia); navigating anywhere else in the menu ends it.
const (
	botFatherCBPrefix = "bf:v1:"

	bfList           = "l"   // l:<page>
	bfBot            = "b"   // the bot's main page
	bfToken          = "tk"  // API Token
	bfRevoke         = "rv"  // revoke confirmation
	bfRevokeYes      = "rvy" // revoke
	bfEdit           = "e"   // Edit Bot
	bfEditName       = "en"
	bfEditDesc       = "ed"
	bfEditAbout      = "ea"
	bfEditCommands   = "ec"
	bfEditPic        = "ep"
	bfEditDescPic    = "edp"
	bfSettings       = "s" // Bot Settings
	bfInline         = "si"
	bfInlineSet      = "sis" // :<0|1>
	bfInlineText     = "sit"
	bfInlineGeoSet   = "sig" // :<0|1>
	bfGroups         = "sg"
	bfGroupsSet      = "sgs" // :<0|1>
	bfPrivacy        = "sp"
	bfPrivacySet     = "sps" // :<0|1>
	bfMenuButton     = "sm"
	bfMenuButtonEdit = "sme"
	bfMenuButtonOff  = "smr"
	bfLogin          = "sl"
	bfLoginEdit      = "slc"
	bfPayments       = "pay"
	bfTransfer       = "tr"
	bfDelete         = "d"
	bfDeleteSure     = "dy"
	bfDeleteYes      = "dyy"

	// botFatherListPageSize bots per list page (five rows of two).
	botFatherListPageSize = 10

	// botFatherDefaultInlinePlaceholder is set by "Turn on": on this server
	// inline mode is on exactly when the placeholder is non-empty.
	botFatherDefaultInlinePlaceholder = "Search..."

	botFatherNotAvailableText = "Not available on this server yet"
	botFatherBotGoneText      = "That bot is no longer available. Here is your current bot list."
	botFatherInternalText     = "Something went wrong on my side. Please try again later."
	botFatherNoBotsText       = "You have currently no bots. Use /newbot to create a new bot."
)

// botFatherBotActions maps every action that names a bot to its number of
// arguments (the bot id, plus the target value of a toggle).
var botFatherBotActions = map[string]int{
	bfBot: 1, bfToken: 1, bfRevoke: 1, bfRevokeYes: 1,
	bfEdit: 1, bfEditName: 1, bfEditDesc: 1, bfEditAbout: 1, bfEditCommands: 1, bfEditPic: 1, bfEditDescPic: 1,
	bfSettings: 1, bfInline: 1, bfInlineSet: 2, bfInlineText: 1, bfInlineGeoSet: 2,
	bfGroups: 1, bfGroupsSet: 2, bfPrivacy: 1, bfPrivacySet: 2,
	bfMenuButton: 1, bfMenuButtonEdit: 1, bfMenuButtonOff: 1, bfLogin: 1, bfLoginEdit: 1,
	bfPayments: 1, bfTransfer: 1, bfDelete: 1, bfDeleteSure: 1, bfDeleteYes: 1,
}

func bfData(action string, botID int64, extra ...string) string {
	return botFatherCBPrefix + strings.Join(append([]string{action, strconv.FormatInt(botID, 10)}, extra...), ":")
}

func bfListData(page int) string {
	return botFatherCBPrefix + bfList + ":" + strconv.Itoa(page)
}

func bfFlag(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func bfButton(text, data string) domain.MarkupButton { return menuCallbackButton(text, data) }

func bfRow(buttons ...domain.MarkupButton) []domain.MarkupButton { return buttons }

// botFatherAfterEditKeyboard follows a successful edit that the menu started.
func botFatherAfterEditKeyboard(botID int64) *domain.MessageReplyMarkup {
	return menuKeyboard(bfRow(
		bfButton("« Back to Bot", bfData(bfBot, botID)),
		bfButton("« Back to Bot List", bfListData(0)),
	))
}

// ---------------------------------------------------------------------------
// Callback entry point
// ---------------------------------------------------------------------------

// onBotFatherCallback answers one tap on a /mybots menu button. It runs under
// the same per-user lock as the chat flow, so a tap and a typed message never
// interleave their chat-state read-modify-writes.
func (s *Service) onBotFatherCallback(ctx context.Context, query domain.BotCallbackQuery) (domain.BotCallbackAnswer, bool, error) {
	userID := query.UserID
	mu := s.serviceBotReplyLock(domain.BotFatherUserID, userID)
	mu.Lock()
	defer mu.Unlock()

	if allowed, retryAfter := s.allowServiceBotMenu(ctx, domain.BotFatherUserID, userID); !allowed {
		return domain.BotCallbackAnswer{Message: verifyFloodText(retryAfter)}, true, nil
	}
	// The page is written on a context detached from the caller's RPC: the
	// answer unblocks the click, and the edit must survive the client hanging
	// up immediately afterwards.
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	answer, page, show := s.botFatherMenuTap(sendCtx, userID, string(query.Data))
	if show {
		s.showServiceBotMenuPage(sendCtx, domain.BotFatherUserID, userID, query.MessageID, page)
	}
	return answer, true, nil
}

func parseBotFatherCallback(data string) (string, []string, bool) {
	rest, ok := strings.CutPrefix(data, botFatherCBPrefix)
	if !ok || rest == "" {
		return "", nil, false
	}
	parts := strings.Split(rest, ":")
	return parts[0], parts[1:], true
}

// botFatherMenuTap resolves one tap into the toast to answer with and,
// when show is set, the page to put into the tapped message.
func (s *Service) botFatherMenuTap(ctx context.Context, userID int64, data string) (domain.BotCallbackAnswer, botReply, bool) {
	toast := func(text string) (domain.BotCallbackAnswer, botReply, bool) {
		return domain.BotCallbackAnswer{Message: text}, botReply{}, false
	}
	stale := func() (domain.BotCallbackAnswer, botReply, bool) {
		s.endBotFatherMenuStep(ctx, userID)
		return domain.BotCallbackAnswer{Message: serviceBotMenuStaleText}, s.botFatherListPage(ctx, userID, 0), true
	}
	page := func(r botReply) (domain.BotCallbackAnswer, botReply, bool) {
		return domain.BotCallbackAnswer{}, r, true
	}

	action, args, ok := parseBotFatherCallback(data)
	if !ok {
		return stale()
	}
	if action == bfList {
		if len(args) != 1 {
			return stale()
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 0 {
			return stale()
		}
		s.endBotFatherMenuStep(ctx, userID)
		return page(s.botFatherListPage(ctx, userID, n))
	}
	want, known := botFatherBotActions[action]
	if !known || len(args) != want {
		return stale()
	}
	botID, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || botID <= 0 {
		return stale()
	}
	var flag bool
	if want == 2 {
		switch args[1] {
		case "1":
			flag = true
		case "0":
		default:
			return stale()
		}
	}
	// Never trust the bot id of the callback data: the tapping user must own
	// the bot right now.
	bot, listPage, found, err := s.botFatherMenuBot(ctx, userID, botID)
	if err != nil {
		s.log.Error("botfather menu: load bot", zap.Int64("user_id", userID), zap.Int64("bot_user_id", botID), zap.Error(err))
		return toast(botFatherInternalText)
	}
	if !found {
		s.endBotFatherMenuStep(ctx, userID)
		return domain.BotCallbackAnswer{Message: botFatherBotGoneText}, s.botFatherListPage(ctx, userID, 0), true
	}

	// Things this server cannot do: say so, change nothing.
	switch action {
	case bfPayments, bfTransfer, bfEditPic, bfEditDescPic:
		return toast(botFatherNotAvailableText)
	case bfLogin, bfLoginEdit:
		if s.telegramLogin == nil {
			return toast(botFatherNotAvailableText)
		}
	}

	// Pages that wait for typed input: the chat flow's value steps.
	switch action {
	case bfEditName:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdSetName, "« Back to Edit Bot", bfData(bfEdit, botID)))
	case bfEditDesc:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdSetDescription, "« Back to Edit Bot", bfData(bfEdit, botID)))
	case bfEditAbout:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdSetAbout, "« Back to Edit Bot", bfData(bfEdit, botID)))
	case bfEditCommands:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdSetCommands, "« Back to Edit Bot", bfData(bfEdit, botID)))
	case bfInlineText:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdSetInline, "« Back to Inline Mode", bfData(bfInline, botID)))
	case bfMenuButtonEdit:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdMenuButton, "« Back to Menu Button", bfData(bfMenuButton, botID)))
	case bfLoginEdit:
		return page(s.botFatherMenuInput(ctx, userID, bot, botFatherCmdSetLogin, "« Back to Bot Settings", bfData(bfSettings, botID)))
	}

	// Everything else is a plain page: leaving an input prompt the menu
	// opened ends that step, so the next typed message is not taken as a
	// value nobody is asking for any more.
	s.endBotFatherMenuStep(ctx, userID)

	// reload re-reads the bot after a setting changed, for the page to show
	// the new state.
	reload := func() (ownedBot, bool) {
		fresh, _, found, err := s.botFatherMenuBot(ctx, userID, botID)
		if err != nil || !found {
			if err != nil {
				s.log.Error("botfather menu: reload bot", zap.Int64("bot_user_id", botID), zap.Error(err))
			}
			return ownedBot{}, false
		}
		return fresh, true
	}
	set := func(what string, err error, render func(ownedBot) botReply) (domain.BotCallbackAnswer, botReply, bool) {
		if err != nil {
			s.log.Error("botfather menu: "+what, zap.Int64("bot_user_id", botID), zap.Error(err))
			return toast(botFatherInternalText)
		}
		fresh, ok := reload()
		if !ok {
			return toast(botFatherInternalText)
		}
		return page(render(fresh))
	}

	switch action {
	case bfBot:
		return page(botFatherBotPage(bot, listPage))
	case bfToken:
		return s.botFatherTokenTap(ctx, userID, bot)
	case bfRevoke:
		return page(botFatherRevokePage(bot))
	case bfRevokeYes:
		return s.botFatherRevokeTap(ctx, userID, bot)
	case bfEdit:
		return page(botFatherEditPage(bot))
	case bfSettings:
		return page(s.botFatherSettingsPage(bot))
	case bfInline:
		return page(botFatherInlinePage(bot))
	case bfInlineSet:
		placeholder := ""
		if flag {
			placeholder = bot.profile.InlinePlaceholder
			if placeholder == "" {
				placeholder = botFatherDefaultInlinePlaceholder
			}
		}
		_, err := s.SetInlinePlaceholder(ctx, botID, placeholder)
		return set("set inline mode", err, botFatherInlinePage)
	case bfInlineGeoSet:
		_, err := s.SetInlineGeo(ctx, botID, flag)
		return set("set inline geo", err, botFatherInlinePage)
	case bfGroups:
		return page(botFatherGroupsPage(bot))
	case bfGroupsSet:
		_, err := s.SetJoinGroups(ctx, botID, flag)
		return set("set join groups", err, botFatherGroupsPage)
	case bfPrivacy:
		return page(botFatherPrivacyPage(bot))
	case bfPrivacySet:
		_, err := s.SetPrivacy(ctx, botID, flag)
		return set("set privacy", err, botFatherPrivacyPage)
	case bfMenuButton:
		return page(botFatherMenuButtonPage(bot))
	case bfMenuButtonOff:
		var err error
		if bot.profile.MenuButton.Type != domain.BotMenuButtonDefault {
			_, err = s.SetBotMenuButton(ctx, botID, domain.BotMenuButton{Type: domain.BotMenuButtonDefault})
		}
		return set("reset menu button", err, botFatherMenuButtonPage)
	case bfLogin:
		return s.botFatherLoginTap(ctx, bot)
	case bfManage, bfManageSet: // wave5-managed
		return page(s.botFatherManageTap(ctx, userID, bot, action, flag))
	case bfAffiliate, bfAffiliateSet, bfAffiliateEnd, bfAffiliateEndYes: // wave3-affiliate
		return s.botFatherAffiliateTap(ctx, bot, action, args)
	case bfDelete:
		return page(botFatherDeletePage(bot))
	case bfDeleteSure:
		return page(botFatherDeleteSurePage(bot))
	case bfDeleteYes:
		return s.botFatherDeleteTap(ctx, userID, bot, listPage)
	}
	return stale()
}

// botFatherMenuBot re-checks ownership of botID and returns it together with
// the list page it is on. found=false covers a stranger's bot, a deleted bot
// and BotFather itself alike.
func (s *Service) botFatherMenuBot(ctx context.Context, userID, botID int64) (ownedBot, int, bool, error) {
	owns, err := s.OwnsBot(ctx, userID, botID)
	if err != nil || !owns {
		return ownedBot{}, 0, false, err
	}
	owned, err := s.ownedBots(ctx, userID)
	if err != nil {
		return ownedBot{}, 0, false, err
	}
	for i, b := range botFatherListedBots(owned) {
		if b.user.ID == botID && b.profile.OwnerUserID == userID {
			return b, i / botFatherListPageSize, true, nil
		}
	}
	return ownedBot{}, 0, false, nil
}

// botFatherListedBots are the bots /mybots shows: those with a username (the
// same rule as the @username picker of the slash commands).
func botFatherListedBots(owned []ownedBot) []ownedBot {
	out := make([]ownedBot, 0, len(owned))
	for _, b := range owned {
		if b.user.Username != "" {
			out = append(out, b)
		}
	}
	return out
}

// endBotFatherMenuStep ends a value step the menu started. Steps typed slash
// commands started are left alone: a menu tap is not a new command.
func (s *Service) endBotFatherMenuStep(ctx context.Context, userID int64) {
	state, found, err := s.bots.GetBotChatState(ctx, domain.BotFatherUserID, userID)
	if err != nil || !found || state.Draft[botFatherDraftVia] != botFatherDraftViaMenu {
		return
	}
	s.clearState(ctx, userID)
}

// botFatherMenuInput enters cmd's value step for bot exactly as picking the
// bot after the slash command would, and turns the prompt into a menu page
// whose only button leads back (and so ends the step).
func (s *Service) botFatherMenuInput(ctx context.Context, userID int64, bot ownedBot, cmd, backText, backData string) botReply {
	reply := s.applyBotChoice(ctx, domain.BotChatState{
		BotUserID: domain.BotFatherUserID,
		UserID:    userID,
		Command:   cmd,
		Step:      botFatherStepChoose,
		Draft:     map[string]string{botFatherDraftVia: botFatherDraftViaMenu},
	}, bot.user)
	reply.ReplyMarkup = menuKeyboard(bfRow(bfButton(backText, backData)))
	return reply
}

// ---------------------------------------------------------------------------
// Pages
// ---------------------------------------------------------------------------

func botFatherBotName(t *menuText, bot ownedBot) {
	if name := strings.TrimSpace(bot.user.FirstName); name != "" {
		t.plain(name + " ")
	}
	t.mention("@" + bot.user.Username)
}

// botFatherListPage is what /mybots answers: the owner's bots as a two-column
// grid of @username buttons, paginated with « / ».
func (s *Service) botFatherListPage(ctx context.Context, userID int64, pageNo int) botReply {
	owned, err := s.ownedBots(ctx, userID)
	if err != nil {
		s.log.Error("botfather: list bots", zap.Int64("user_id", userID), zap.Error(err))
		return internalReply()
	}
	listed := botFatherListedBots(owned)
	if len(listed) == 0 {
		return botReply{Text: botFatherNoBotsText}
	}
	pages := (len(listed) + botFatherListPageSize - 1) / botFatherListPageSize
	pageNo = max(0, min(pageNo, pages-1))
	shown := listed[pageNo*botFatherListPageSize : min(len(listed), (pageNo+1)*botFatherListPageSize)]

	rows := make([][]domain.MarkupButton, 0, (len(shown)+1)/2+1)
	for i := 0; i < len(shown); i += 2 {
		row := bfRow(bfButton("@"+shown[i].user.Username, bfData(bfBot, shown[i].user.ID)))
		if i+1 < len(shown) {
			row = append(row, bfButton("@"+shown[i+1].user.Username, bfData(bfBot, shown[i+1].user.ID)))
		}
		rows = append(rows, row)
	}
	var nav []domain.MarkupButton
	if pageNo > 0 {
		nav = append(nav, bfButton("«", bfListData(pageNo-1)))
	}
	if pageNo < pages-1 {
		nav = append(nav, bfButton("»", bfListData(pageNo+1)))
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	return botReply{Text: "Choose a bot from the list below:", ReplyMarkup: menuKeyboard(rows...)}
}

func botFatherBotPage(bot ownedBot, listPage int) botReply {
	id := bot.user.ID
	var t menuText
	t.plain("Here it is: ")
	botFatherBotName(&t, bot)
	t.plain(".\nWhat do you want to do with the bot?")
	return t.reply(menuKeyboard(
		bfRow(bfButton("API Token", bfData(bfToken, id)), bfButton("Edit Bot", bfData(bfEdit, id))),
		bfRow(bfButton("Bot Settings", bfData(bfSettings, id)), bfButton("Payments", bfData(bfPayments, id))),
		bfRow(bfButton("Transfer Ownership", bfData(bfTransfer, id)), bfButton("Delete Bot", bfData(bfDelete, id))),
		bfRow(bfButton("« Back to Bot List", bfListData(listPage))),
	))
}

func botFatherTokenKeyboard(botID int64) *domain.MessageReplyMarkup {
	return menuKeyboard(
		bfRow(bfButton("Revoke current token", bfData(bfRevoke, botID))),
		bfRow(bfButton("« Back to Bot", bfData(bfBot, botID))),
	)
}

const botFatherKeepTokenSafeText = "\n\nKeep your token secure and store it safely, it can be used by anyone to control your bot."

func (s *Service) botFatherTokenTap(ctx context.Context, userID int64, bot ownedBot) (domain.BotCallbackAnswer, botReply, bool) {
	token, err := s.ExportBotToken(ctx, userID, bot.user.ID, false)
	if err != nil {
		s.log.Error("botfather menu: export token", zap.Int64("bot_user_id", bot.user.ID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: botFatherInternalText}, botReply{}, false
	}
	var t menuText
	t.plain("Here is the token for bot ")
	botFatherBotName(&t, bot)
	t.plain(":\n\n")
	t.code(token)
	t.plain(botFatherKeepTokenSafeText + s.botAPIHint())
	return domain.BotCallbackAnswer{}, t.reply(botFatherTokenKeyboard(bot.user.ID)), true
}

func botFatherRevokePage(bot ownedBot) botReply {
	id := bot.user.ID
	var t menuText
	t.plain("Are you sure you want to revoke the token of ")
	botFatherBotName(&t, bot)
	t.plain("?\n\nThe current token will stop working immediately, and every session logged in with it will be terminated.")
	return t.reply(menuKeyboard(
		bfRow(bfButton("Yes, revoke the token", bfData(bfRevokeYes, id)), bfButton("Nope, nevermind", bfData(bfToken, id))),
	))
}

// botFatherRevokeTap is /revoke behind a confirmation: the same
// RevokeBotToken, with the same honest wording when sessions survived.
func (s *Service) botFatherRevokeTap(ctx context.Context, userID int64, bot ownedBot) (domain.BotCallbackAnswer, botReply, bool) {
	token, err := s.RevokeBotToken(ctx, userID, bot.user.ID)
	var t menuText
	switch {
	case errors.Is(err, domain.ErrBotSessionsNotRevoked):
		t.plain("The token of ")
		botFatherBotName(&t, bot)
		t.plain(" has been changed, so the old token can no longer log in. But I couldn't terminate sessions that are already logged in — please revoke the token again to make sure they're cut off. New token:\n\n")
		t.code(token)
		t.plain(botFatherKeepTokenSafeText)
		return domain.BotCallbackAnswer{}, t.reply(botFatherTokenKeyboard(bot.user.ID)), true
	case errors.Is(err, domain.ErrBotNotFound):
		return domain.BotCallbackAnswer{Message: botFatherBotGoneText}, s.botFatherListPage(ctx, userID, 0), true
	case err != nil:
		s.log.Error("botfather menu: revoke token", zap.Int64("bot_user_id", bot.user.ID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: botFatherInternalText}, botReply{}, false
	}
	t.plain("Token for the bot ")
	botFatherBotName(&t, bot)
	t.plain(" has been revoked. The old token stopped working. New token is:\n\n")
	t.code(token)
	t.plain(botFatherKeepTokenSafeText)
	return domain.BotCallbackAnswer{Message: "Token revoked"}, t.reply(botFatherTokenKeyboard(bot.user.ID)), true
}

// botFatherEditPageMaxCommands bounds the command list on the Edit Bot page
// (a bot may have up to domain.MaxBotCommands; the page must stay readable).
const botFatherEditPageMaxCommands = 10

func botFatherEditPage(bot ownedBot) botReply {
	id := bot.user.ID
	orNone := func(v string) string {
		if strings.TrimSpace(v) == "" {
			return "🚫"
		}
		return v
	}
	var t menuText
	t.plain("Edit ")
	t.mention("@" + bot.user.Username)
	t.plain(" info.\n\n")
	t.bold("Name:")
	t.plain(" " + orNone(bot.user.FirstName) + "\n")
	t.bold("About:")
	t.plain(" " + orNone(bot.user.About) + "\n")
	t.bold("Description:")
	t.plain(" " + orNone(bot.profile.Description) + "\n")
	t.bold("Commands:")
	if len(bot.profile.Commands) == 0 {
		t.plain(" no commands yet")
	} else {
		// Without the slash: a /command here would turn into a link that
		// sends the command to BotFather.
		for i, c := range bot.profile.Commands {
			if i == botFatherEditPageMaxCommands {
				t.plain(fmt.Sprintf("\n…and %d more", len(bot.profile.Commands)-i))
				break
			}
			t.plain("\n" + c.Command + " - " + c.Description)
		}
	}
	return t.reply(menuKeyboard(
		bfRow(bfButton("Edit Name", bfData(bfEditName, id)), bfButton("Edit Description", bfData(bfEditDesc, id))),
		bfRow(bfButton("Edit About", bfData(bfEditAbout, id)), bfButton("Edit Botpic", bfData(bfEditPic, id))),
		bfRow(bfButton("Edit Description Picture", bfData(bfEditDescPic, id)), bfButton("Edit Commands", bfData(bfEditCommands, id))),
		bfRow(bfButton("« Back to Bot", bfData(bfBot, id))),
	))
}

func (s *Service) botFatherSettingsPage(bot ownedBot) botReply {
	id := bot.user.ID
	var t menuText
	t.plain("Settings for ")
	botFatherBotName(&t, bot)
	t.plain(".\nWhat would you like to change?")
	rows := [][]domain.MarkupButton{
		bfRow(bfButton("Inline Mode", bfData(bfInline, id)), bfButton("Allow Groups?", bfData(bfGroups, id))),
		bfRow(bfButton("Group Privacy", bfData(bfPrivacy, id)), bfButton("Menu Button", bfData(bfMenuButton, id))),
	}
	if s.telegramLogin != nil {
		rows = append(rows, bfRow(bfButton("Domain & Telegram Login", bfData(bfLogin, id))))
	}
	// wave5-managed
	rows = append(rows, bfRow(bfButton("Bot Management", bfData(bfManage, id))))
	if s.starRefMenuPrograms() != nil { // wave3-affiliate, wave4-misc
		rows = append(rows, bfRow(bfButton("Affiliate Program", bfData(bfAffiliate, id))))
	}
	rows = append(rows, bfRow(bfButton("« Back to Bot", bfData(bfBot, id))))
	return t.reply(menuKeyboard(rows...))
}

func botFatherBackToSettings(botID int64) []domain.MarkupButton {
	return bfRow(bfButton("« Back to Bot Settings", bfData(bfSettings, botID)))
}

func onOff(v bool) string {
	if v {
		return "enabled"
	}
	return "disabled"
}

func botFatherInlinePage(bot ownedBot) botReply {
	id := bot.user.ID
	enabled := bot.profile.InlinePlaceholder != ""
	var t menuText
	t.plain("Inline mode is currently ")
	t.bold(onOff(enabled))
	t.plain(" for ")
	t.mention("@" + bot.user.Username)
	t.plain(".")
	if !enabled {
		t.plain("\n\nWith inline mode on, people can use the bot in any chat by typing its username in the message field.")
		return t.reply(menuKeyboard(
			bfRow(bfButton("Turn on", bfData(bfInlineSet, id, "1"))),
			botFatherBackToSettings(id),
		))
	}
	t.plain("\n\n")
	t.bold("Placeholder:")
	t.plain(" " + bot.profile.InlinePlaceholder + "\n")
	t.bold("Inline location data:")
	t.plain(" " + onOff(bot.profile.InlineGeo))
	geo := "Turn location data on"
	if bot.profile.InlineGeo {
		geo = "Turn location data off"
	}
	return t.reply(menuKeyboard(
		bfRow(bfButton("Turn off", bfData(bfInlineSet, id, "0")), bfButton("Edit inline placeholder", bfData(bfInlineText, id))),
		bfRow(bfButton(geo, bfData(bfInlineGeoSet, id, bfFlag(!bot.profile.InlineGeo)))),
		botFatherBackToSettings(id),
	))
}

func botFatherGroupsPage(bot ownedBot) botReply {
	id := bot.user.ID
	allowed := !bot.profile.Nochats
	var t menuText
	t.plain("Allow Groups?\n\nGroups are currently ")
	t.bold(onOff(allowed))
	t.plain(" for ")
	t.mention("@" + bot.user.Username)
	t.plain(".")
	if allowed {
		t.plain(" The bot can be added to groups.")
	} else {
		t.plain(" Group invitations are blocked: the bot can't be added to groups.")
	}
	button := "Turn groups off"
	if !allowed {
		button = "Turn groups on"
	}
	return t.reply(menuKeyboard(
		bfRow(bfButton(button, bfData(bfGroupsSet, id, bfFlag(!allowed)))),
		botFatherBackToSettings(id),
	))
}

func botFatherPrivacyPage(bot ownedBot) botReply {
	id := bot.user.ID
	// Privacy mode on = the bot only sees commands and mentions, i.e.
	// profile.ChatHistory=false (SetPrivacy's mapping).
	privacy := !bot.profile.ChatHistory
	var t menuText
	t.plain("Privacy mode is ")
	t.bold(onOff(privacy))
	t.plain(" for ")
	t.mention("@" + bot.user.Username)
	t.plain(".\n\n")
	button := "Turn off"
	if privacy {
		t.plain("The bot will only receive messages that either start with the '/' symbol or mention the bot by username.")
	} else {
		t.plain("The bot will receive all messages that people send to groups.")
		button = "Turn on"
	}
	return t.reply(menuKeyboard(
		bfRow(bfButton(button, bfData(bfPrivacySet, id, bfFlag(!privacy)))),
		botFatherBackToSettings(id),
	))
}

func botFatherMenuButtonPage(bot ownedBot) botReply {
	id := bot.user.ID
	mb := bot.profile.MenuButton
	var t menuText
	t.plain("Menu button of ")
	t.mention("@" + bot.user.Username)
	t.plain(":\n\n")
	rows := [][]domain.MarkupButton{bfRow(bfButton("Configure menu button", bfData(bfMenuButtonEdit, id)))}
	if mb.Type == domain.BotMenuButtonWebView {
		t.plain("Opens the Mini App ")
		t.plain(mb.URL)
		t.plain(" with the title ")
		t.bold(mb.Text)
		t.plain(".")
		rows = append(rows, bfRow(bfButton("Remove menu button", bfData(bfMenuButtonOff, id))))
	} else {
		t.plain("Default: the button opens the list of the bot's commands.")
	}
	rows = append(rows, botFatherBackToSettings(id))
	return t.reply(menuKeyboard(rows...))
}

func (s *Service) botFatherLoginTap(ctx context.Context, bot ownedBot) (domain.BotCallbackAnswer, botReply, bool) {
	id := bot.user.ID
	configuration, found, err := s.telegramLogin.ClientConfiguration(ctx, id)
	if err != nil {
		s.log.Error("botfather menu: get telegram login configuration", zap.Int64("bot_user_id", id), zap.Error(err))
		return domain.BotCallbackAnswer{Message: botFatherInternalText}, botReply{}, false
	}
	var t menuText
	if found {
		t.plain(formatTelegramLoginConfiguration(bot.user.Username, configuration))
	} else {
		t.plain("Telegram Login is not configured for ")
		t.mention("@" + bot.user.Username)
		t.plain(".\n\nConfigure it to let websites and apps sign people in with the bot: the allowed origins (the Login Widget domains), OIDC redirect URLs and native apps.")
	}
	return domain.BotCallbackAnswer{}, t.reply(menuKeyboard(
		bfRow(bfButton("Configure Telegram Login", bfData(bfLoginEdit, id))),
		botFatherBackToSettings(id),
	)), true
}

func botFatherDeletePage(bot ownedBot) botReply {
	id := bot.user.ID
	var t menuText
	t.plain("You are about to delete your bot ")
	botFatherBotName(&t, bot)
	t.plain(". Is that correct?")
	return t.reply(menuKeyboard(
		bfRow(bfButton("Yes, delete the bot", bfData(bfDeleteSure, id)), bfButton("Nope, nevermind", bfData(bfBot, id))),
	))
}

func botFatherDeleteSurePage(bot ownedBot) botReply {
	id := bot.user.ID
	var t menuText
	t.plain("Are you totally sure you want to delete ")
	t.mention("@" + bot.user.Username)
	t.plain("?\n\nThis cannot be undone: the token stops working and every session of the bot is terminated.")
	return t.reply(menuKeyboard(
		bfRow(bfButton("Yes, I am totally sure", bfData(bfDeleteYes, id)), bfButton("Nope, nevermind", bfData(bfBot, id))),
	))
}

// botFatherDeleteTap is /deletebot's confirmed step: the same DeleteBot, with
// the same refusal to claim success when nothing was deleted.
func (s *Service) botFatherDeleteTap(ctx context.Context, userID int64, bot ownedBot, listPage int) (domain.BotCallbackAnswer, botReply, bool) {
	id := bot.user.ID
	var t menuText
	if _, err := s.DeleteBot(ctx, id); err != nil {
		switch {
		case errors.Is(err, domain.ErrBotSessionsNotRevoked):
			t.plain("I couldn't delete ")
			t.mention("@" + bot.user.Username)
			t.plain(" because I couldn't terminate the sessions it is already logged into. Nothing was deleted — please try again in a moment.")
			return domain.BotCallbackAnswer{}, t.reply(menuKeyboard(
				bfRow(bfButton("Try again", bfData(bfDeleteYes, id)), bfButton("« Back to Bot", bfData(bfBot, id))),
			)), true
		case errors.Is(err, domain.ErrBotDeletionUnsupported):
			return domain.BotCallbackAnswer{Message: botFatherNotAvailableText}, botFatherBotPage(bot, listPage), true
		case errors.Is(err, domain.ErrBotNotFound):
			return domain.BotCallbackAnswer{Message: botFatherBotGoneText}, s.botFatherListPage(ctx, userID, 0), true
		default:
			s.log.Error("botfather menu: delete bot", zap.Int64("bot_user_id", id), zap.Error(err))
			return domain.BotCallbackAnswer{Message: botFatherInternalText}, botReply{}, false
		}
	}
	t.plain("Done! The bot ")
	t.mention("@" + bot.user.Username)
	t.plain(" is gone. Its token no longer works and all of its sessions have been terminated.")
	return domain.BotCallbackAnswer{}, t.reply(menuKeyboard(bfRow(bfButton("« Back to Bot List", bfListData(0))))), true
}
