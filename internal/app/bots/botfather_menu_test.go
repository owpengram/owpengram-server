package bots

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type botFatherMenuFixture struct {
	svc      *Service
	users    *memory.UserStore
	store    *countingBotStore
	messages *memory.MessageStore
	rev      *captureRevoker
	owner    domain.User
	now      time.Time
}

func newBotFatherMenuFixture(t *testing.T) *botFatherMenuFixture {
	t.Helper()
	users := memory.NewUserStore()
	f := &botFatherMenuFixture{
		users:    users,
		store:    &countingBotStore{BotStore: memory.NewBotStore(users)},
		messages: memory.NewMessageStore(memory.NewDialogStore()),
		rev:      &captureRevoker{},
		now:      time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
	}
	f.svc = NewService(users, f.store, f.messages, WithNow(func() time.Time { return f.now }))
	f.svc.SetRouterHooks(f.rev)
	f.owner = newOwner(t, users, "+3100")
	return f
}

func (f *botFatherMenuFixture) bot(t *testing.T, name, username string) domain.User {
	t.Helper()
	return makeBot(t, f.svc, f.owner, name, username)
}

// botMessages are BotFather's own (bot-box) messages to the owner, oldest
// first; callback queries name a message by its bot-box id.
func (f *botFatherMenuFixture) botMessages(t *testing.T) []domain.Message {
	t.Helper()
	list, err := f.messages.ListByUser(context.Background(), domain.BotFatherUserID, domain.MessageFilter{
		HasPeer: true,
		Peer:    domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID},
		Limit:   200,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := append([]domain.Message(nil), list.Messages...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (f *botFatherMenuFixture) send(t *testing.T, text string) domain.Message {
	t.Helper()
	f.svc.respondAsBotFather(f.owner.ID, text)
	msgs := f.botMessages(t)
	if len(msgs) == 0 {
		t.Fatalf("no reply to %q", text)
	}
	return msgs[len(msgs)-1]
}

func (f *botFatherMenuFixture) reload(t *testing.T, msg domain.Message) domain.Message {
	t.Helper()
	for _, m := range f.botMessages(t) {
		if m.ID == msg.ID {
			return m
		}
	}
	t.Fatalf("message %d vanished", msg.ID)
	return domain.Message{}
}

func (f *botFatherMenuFixture) pressData(t *testing.T, msg domain.Message, data string) domain.BotCallbackAnswer {
	t.Helper()
	answer, handled, err := f.svc.OnCallbackQuery(context.Background(), domain.BotCallbackQuery{
		ID: 1, BotUserID: domain.BotFatherUserID, UserID: f.owner.ID,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: f.owner.ID}, MessageID: msg.ID,
		Data: []byte(data),
	})
	if err != nil || !handled {
		t.Fatalf("callback %q: handled=%v err=%v", data, handled, err)
	}
	return answer
}

// press taps the button labelled exactly label and returns the answer and the
// re-read tapped message.
func (f *botFatherMenuFixture) press(t *testing.T, msg domain.Message, label string) (domain.BotCallbackAnswer, domain.Message) {
	t.Helper()
	button, ok := botFatherMenuButton(msg, label)
	if !ok {
		t.Fatalf("button %q not in %q: %q", label, msg.Body, rowTexts(msg))
	}
	answer := f.pressData(t, msg, string(button.Data))
	page := f.reload(t, msg)
	assertBotFatherKeyboard(t, page)
	return answer, page
}

func botFatherMenuButton(msg domain.Message, label string) (domain.MarkupButton, bool) {
	if msg.ReplyMarkup == nil {
		return domain.MarkupButton{}, false
	}
	for _, row := range msg.ReplyMarkup.Inline {
		for _, b := range row {
			if b.Text == label {
				return b, true
			}
		}
	}
	return domain.MarkupButton{}, false
}

func assertBotFatherKeyboard(t *testing.T, msg domain.Message) {
	t.Helper()
	if err := domain.ValidateReplyMarkup(msg.ReplyMarkup); err != nil {
		t.Fatalf("markup invalid: %v", err)
	}
	if msg.ReplyMarkup == nil {
		return
	}
	for _, row := range msg.ReplyMarkup.Inline {
		for _, b := range row {
			if b.Type != domain.MarkupButtonCallback {
				t.Fatalf("button %q is %s, not callback", b.Text, b.Type)
			}
			if !strings.HasPrefix(string(b.Data), botFatherCBPrefix) || len(b.Data) > domain.MaxCallbackDataLen {
				t.Fatalf("button %q has bad callback data %q", b.Text, b.Data)
			}
		}
	}
}

func (f *botFatherMenuFixture) profile(t *testing.T, botID int64) domain.BotProfile {
	t.Helper()
	p, found, err := f.store.GetBot(context.Background(), botID)
	if err != nil || !found {
		t.Fatalf("bot %d: found=%v err=%v", botID, found, err)
	}
	return p
}

func (f *botFatherMenuFixture) token(t *testing.T, botID int64) string {
	t.Helper()
	token, err := f.svc.ExportBotToken(context.Background(), f.owner.ID, botID, false)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (f *botFatherMenuFixture) chatState(t *testing.T) (domain.BotChatState, bool) {
	t.Helper()
	state, found, err := f.store.GetBotChatState(context.Background(), domain.BotFatherUserID, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	return state, found
}

// openBot sends /mybots and taps the bot, returning its bot page.
func (f *botFatherMenuFixture) openBot(t *testing.T, username string) domain.Message {
	t.Helper()
	list := f.send(t, "/mybots")
	assertBotFatherKeyboard(t, list)
	_, page := f.press(t, list, "@"+username)
	return page
}

func TestBotFatherMyBotsEmpty(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	msg := f.send(t, "/mybots")
	if msg.Body != botFatherNoBotsText || msg.ReplyMarkup != nil {
		t.Fatalf("empty /mybots = %q %+v", msg.Body, msg.ReplyMarkup)
	}
	if !strings.Contains(msg.Body, "/newbot") {
		t.Fatal("empty list must point to /newbot")
	}
}

func TestBotFatherMyBotsListAndPagination(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	for i := 0; i < 12; i++ {
		f.bot(t, fmt.Sprintf("Bot %02d", i), fmt.Sprintf("page%02d_bot", i))
	}
	list := f.send(t, "/mybots")
	assertBotFatherKeyboard(t, list)
	if list.Body != "Choose a bot from the list below:" {
		t.Fatalf("list body = %q", list.Body)
	}
	rows := rowTexts(list)
	if len(rows) != 6 {
		t.Fatalf("page 1 rows = %q, want 5 bot rows + nav", rows)
	}
	for i := 0; i < 5; i++ {
		if len(rows[i]) != 2 || rows[i][0] != fmt.Sprintf("@page%02d_bot", 2*i) || rows[i][1] != fmt.Sprintf("@page%02d_bot", 2*i+1) {
			t.Fatalf("row %d = %q", i, rows[i])
		}
	}
	if len(rows[5]) != 1 || rows[5][0] != "»" {
		t.Fatalf("page 1 nav = %q", rows[5])
	}

	_, page2 := f.press(t, list, "»")
	rows = rowTexts(page2)
	if len(rows) != 2 || len(rows[0]) != 2 || rows[0][0] != "@page10_bot" || rows[0][1] != "@page11_bot" || len(rows[1]) != 1 || rows[1][0] != "«" {
		t.Fatalf("page 2 rows = %q", rows)
	}
	// Back from a bot on page 2 returns to page 2.
	_, botPage := f.press(t, page2, "@page11_bot")
	_, back := f.press(t, botPage, "« Back to Bot List")
	if got := rowTexts(back); len(got) != 2 || got[0][0] != "@page10_bot" {
		t.Fatalf("back to list = %q, want page 2", got)
	}
	_, page1 := f.press(t, back, "«")
	if got := rowTexts(page1); len(got) != 6 || got[0][0] != "@page00_bot" {
		t.Fatalf("« = %q", got)
	}
	// An out-of-range page (the list shrank) clamps to the last one.
	f.pressData(t, page1, bfListData(9))
	if got := rowTexts(f.reload(t, page1)); got[0][0] != "@page10_bot" {
		t.Fatalf("clamped page = %q", got)
	}
	if n := len(f.botMessages(t)); n != 1 {
		t.Fatalf("navigation posted %d messages, want the list edited in place", n)
	}
	if m := f.reload(t, list); !m.HideEdited || m.EditDate == 0 {
		t.Fatalf("edit flags = hide %v date %d", m.HideEdited, m.EditDate)
	}
}

func TestBotFatherMyBotsBotPage(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "OwpenGram TG Bot", "owpg_menu_bot")
	page := f.openBot(t, "owpg_menu_bot")
	want := "Here it is: OwpenGram TG Bot @owpg_menu_bot.\nWhat do you want to do with the bot?"
	if page.Body != want {
		t.Fatalf("bot page = %q", page.Body)
	}
	var mention bool
	for _, e := range page.Entities {
		if e.Type == domain.MessageEntityMention && e.Offset == len("Here it is: OwpenGram TG Bot ") && e.Length == len("@owpg_menu_bot") {
			mention = true
		}
	}
	if !mention {
		t.Fatalf("entities = %+v, want a mention of the bot", page.Entities)
	}
	rows := rowTexts(page)
	wantRows := [][]string{
		{"API Token", "Edit Bot"},
		{"Bot Settings", "Payments"},
		{"Transfer Ownership", "Delete Bot"},
		{"« Back to Bot List"},
	}
	if fmt.Sprint(rows) != fmt.Sprint(wantRows) {
		t.Fatalf("bot page rows = %q", rows)
	}
	if b, _ := botFatherMenuButton(page, "API Token"); string(b.Data) != fmt.Sprintf("bf:v1:tk:%d", bot.ID) {
		t.Fatalf("API Token data = %q", b.Data)
	}
}

func TestBotFatherMyBotsTokenAndRevoke(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Token Bot", "menu_token_bot")
	page := f.openBot(t, "menu_token_bot")
	oldToken := f.token(t, bot.ID)

	_, tokenPage := f.press(t, page, "API Token")
	if !strings.Contains(tokenPage.Body, "Here is the token for bot Token Bot @menu_token_bot") || !strings.Contains(tokenPage.Body, oldToken) {
		t.Fatal("token page does not show the bot's token")
	}
	var code bool
	for _, e := range tokenPage.Entities {
		if e.Type == domain.MessageEntityCode && e.Length == len(oldToken) {
			code = true
		}
	}
	if !code {
		t.Fatalf("token is not shown as code: %+v", tokenPage.Entities)
	}

	_, confirm := f.press(t, tokenPage, "Revoke current token")
	if !strings.HasPrefix(confirm.Body, "Are you sure you want to revoke the token of Token Bot @menu_token_bot?") {
		t.Fatalf("revoke confirm = %q", confirm.Body)
	}
	if f.rev.botUserID != 0 || f.token(t, bot.ID) != oldToken {
		t.Fatal("the confirmation page must not revoke anything")
	}
	_, back := f.press(t, confirm, "Nope, nevermind")
	if !strings.Contains(back.Body, oldToken) {
		t.Fatal("nevermind must lead back to the unchanged token page")
	}

	_, confirm = f.press(t, back, "Revoke current token")
	answer, revoked := f.press(t, confirm, "Yes, revoke the token")
	newToken := f.token(t, bot.ID)
	if newToken == oldToken {
		t.Fatal("token not rotated")
	}
	if answer.Message != "Token revoked" || f.rev.botUserID != bot.ID {
		t.Fatalf("answer = %+v, revoked sessions of %d", answer, f.rev.botUserID)
	}
	if !strings.Contains(revoked.Body, "has been revoked") || !strings.Contains(revoked.Body, newToken) || strings.Contains(revoked.Body, oldToken) {
		t.Fatal("revoked page must show the new token only")
	}
	_, botPage := f.press(t, revoked, "« Back to Bot")
	if !strings.HasPrefix(botPage.Body, "Here it is:") {
		t.Fatalf("back to bot = %q", botPage.Body)
	}
}

func TestBotFatherMyBotsEditNameEntersInputState(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Old Name", "menu_name_bot")
	page := f.openBot(t, "menu_name_bot")

	_, edit := f.press(t, page, "Edit Bot")
	for _, want := range []string{"Edit @menu_name_bot info.", "Name: Old Name", "About: 🚫", "Description: 🚫", "Commands: no commands yet"} {
		if !strings.Contains(edit.Body, want) {
			t.Fatalf("edit page %q lacks %q", edit.Body, want)
		}
	}
	wantRows := [][]string{
		{"Edit Name", "Edit Description"},
		{"Edit About", "Edit Botpic"},
		{"Edit Description Picture", "Edit Commands"},
		{"« Back to Bot"},
	}
	if fmt.Sprint(rowTexts(edit)) != fmt.Sprint(wantRows) {
		t.Fatalf("edit rows = %q", rowTexts(edit))
	}

	_, prompt := f.press(t, edit, "Edit Name")
	if prompt.Body != "OK. Send me the new name for your bot." {
		t.Fatalf("prompt = %q", prompt.Body)
	}
	state, found := f.chatState(t)
	if !found || state.Command != botFatherCmdSetName || state.Step != botFatherStepValue ||
		state.Draft[botFatherDraftBotID] != fmt.Sprint(bot.ID) || state.Draft[botFatherDraftVia] != botFatherDraftViaMenu {
		t.Fatalf("state = %+v found=%v", state, found)
	}

	// The next message is the new name, through the chat flow's validation.
	tooLong := strings.Repeat("x", domain.MaxBotNameLength+1)
	if reply := f.send(t, tooLong); !strings.Contains(reply.Body, "invalid") {
		t.Fatalf("too long name reply = %q", reply.Body)
	}
	reply := f.send(t, "New Name")
	if reply.Body != "Success! Name updated. /help" {
		t.Fatalf("success reply = %q", reply.Body)
	}
	if rows := rowTexts(reply); fmt.Sprint(rows) != fmt.Sprint([][]string{{"« Back to Bot", "« Back to Bot List"}}) {
		t.Fatalf("success buttons = %q", rows)
	}
	if u, _, _ := f.users.ByID(context.Background(), bot.ID); u.FirstName != "New Name" {
		t.Fatalf("name = %q", u.FirstName)
	}
	if _, found := f.chatState(t); found {
		t.Fatal("state must be cleared after success")
	}
	_, botPage := f.press(t, reply, "« Back to Bot")
	if !strings.HasPrefix(botPage.Body, "Here it is: New Name @menu_name_bot.") {
		t.Fatalf("back to bot = %q", botPage.Body)
	}
}

func TestBotFatherMyBotsEditBackEndsInputState(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.bot(t, "Keep Name", "menu_keep_bot")
	page := f.openBot(t, "menu_keep_bot")
	_, edit := f.press(t, page, "Edit Bot")
	_, prompt := f.press(t, edit, "Edit About")
	if !strings.HasPrefix(prompt.Body, "OK. Send me the new 'About' text.") {
		t.Fatalf("about prompt = %q", prompt.Body)
	}
	_, back := f.press(t, prompt, "« Back to Edit Bot")
	if !strings.HasPrefix(back.Body, "Edit @menu_keep_bot info.") {
		t.Fatalf("back = %q", back.Body)
	}
	if _, found := f.chatState(t); found {
		t.Fatal("Back must end the input step")
	}
	if reply := f.send(t, "just chatting"); !strings.Contains(reply.Body, "I can only help you") {
		t.Fatalf("text after Back = %q", reply.Body)
	}
}

func TestBotFatherMyBotsEditCommandsReusesValidation(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Cmd Bot", "menu_cmd_bot")
	page := f.openBot(t, "menu_cmd_bot")
	_, edit := f.press(t, page, "Edit Bot")
	f.press(t, edit, "Edit Commands")
	if reply := f.send(t, "no dash here"); !strings.Contains(reply.Body, "the list of commands is invalid") {
		t.Fatalf("invalid list reply = %q", reply.Body)
	}
	if _, found := f.chatState(t); !found {
		t.Fatal("an invalid value must keep the step for a retry")
	}
	if reply := f.send(t, "/begin - Begin\nhelp - Show help"); reply.Body != "Success! Command list updated. /help" {
		t.Fatalf("commands reply = %q", reply.Body)
	}
	if cmds := f.profile(t, bot.ID).Commands; len(cmds) != 2 || cmds[0].Command != "begin" {
		t.Fatalf("commands = %+v", cmds)
	}
	_, edit = f.press(t, f.openBot(t, "menu_cmd_bot"), "Edit Bot")
	if !strings.Contains(edit.Body, "begin - Begin") || strings.Contains(edit.Body, "/begin") {
		t.Fatalf("edit page commands = %q", edit.Body)
	}
}

func TestBotFatherMyBotsNotAvailableToasts(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.bot(t, "Toast Bot", "menu_toast_bot")
	page := f.openBot(t, "menu_toast_bot")
	for _, label := range []string{"Payments", "Transfer Ownership"} {
		answer, after := f.press(t, page, label)
		if answer.Message != botFatherNotAvailableText || answer.Alert {
			t.Fatalf("%s answer = %+v", label, answer)
		}
		if after.Body != page.Body {
			t.Fatalf("%s changed the page to %q", label, after.Body)
		}
	}
	_, edit := f.press(t, page, "Edit Bot")
	for _, label := range []string{"Edit Botpic", "Edit Description Picture"} {
		answer, after := f.press(t, edit, label)
		if answer.Message != botFatherNotAvailableText || after.Body != edit.Body {
			t.Fatalf("%s answer = %+v page = %q", label, answer, after.Body)
		}
		if _, found := f.chatState(t); found {
			t.Fatalf("%s left a chat state", label)
		}
	}
}

func TestBotFatherMyBotsSettingsToggles(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Settings Bot", "menu_settings_bot")
	page := f.openBot(t, "menu_settings_bot")
	_, settings := f.press(t, page, "Bot Settings")
	wantRows := [][]string{{"Inline Mode", "Allow Groups?"}, {"Group Privacy", "Menu Button"}, {"Bot Management"}, {"« Back to Bot"}}
	if fmt.Sprint(rowTexts(settings)) != fmt.Sprint(wantRows) {
		t.Fatalf("settings rows = %q", rowTexts(settings))
	}

	// Allow Groups?
	_, groups := f.press(t, settings, "Allow Groups?")
	if !strings.Contains(groups.Body, "Groups are currently enabled for @menu_settings_bot") {
		t.Fatalf("groups page = %q", groups.Body)
	}
	_, groups = f.press(t, groups, "Turn groups off")
	if !f.profile(t, bot.ID).Nochats || !strings.Contains(groups.Body, "currently disabled") {
		t.Fatalf("groups off: nochats=%v page=%q", f.profile(t, bot.ID).Nochats, groups.Body)
	}
	// Toggles carry the value they set: a repeated tap is idempotent.
	f.pressData(t, groups, bfData(bfGroupsSet, bot.ID, "0"))
	if !f.profile(t, bot.ID).Nochats {
		t.Fatal("repeated 'off' turned groups back on")
	}
	_, groups = f.press(t, f.reload(t, groups), "Turn groups on")
	if f.profile(t, bot.ID).Nochats || !strings.Contains(groups.Body, "currently enabled") {
		t.Fatal("groups on failed")
	}
	_, settings = f.press(t, groups, "« Back to Bot Settings")

	// Group Privacy (on by default).
	_, privacy := f.press(t, settings, "Group Privacy")
	if !strings.Contains(privacy.Body, "Privacy mode is enabled for @menu_settings_bot") {
		t.Fatalf("privacy page = %q", privacy.Body)
	}
	_, privacy = f.press(t, privacy, "Turn off")
	if !f.profile(t, bot.ID).ChatHistory || !strings.Contains(privacy.Body, "Privacy mode is disabled") {
		t.Fatalf("privacy off: page=%q", privacy.Body)
	}
	_, privacy = f.press(t, privacy, "Turn on")
	if f.profile(t, bot.ID).ChatHistory || !strings.Contains(privacy.Body, "Privacy mode is enabled") {
		t.Fatal("privacy on failed")
	}
	_, settings = f.press(t, privacy, "« Back to Bot Settings")

	// wave5-managed: Bot Management (user.bot_can_manage_bots), off by default.
	_, manage := f.press(t, settings, "Bot Management")
	if !strings.Contains(manage.Body, "Bot Management is currently disabled for @menu_settings_bot") {
		t.Fatalf("manage page = %q", manage.Body)
	}
	_, manage = f.press(t, manage, "Turn on")
	if !f.profile(t, bot.ID).Managed.CanManageBots || !strings.Contains(manage.Body, "currently enabled") {
		t.Fatalf("manage on: page=%q", manage.Body)
	}
	f.pressData(t, manage, bfData(bfManageSet, bot.ID, "1"))
	if !f.profile(t, bot.ID).Managed.CanManageBots {
		t.Fatal("repeated 'on' turned bot management off")
	}
	_, manage = f.press(t, f.reload(t, manage), "Turn off")
	if f.profile(t, bot.ID).Managed.CanManageBots || !strings.Contains(manage.Body, "currently disabled") {
		t.Fatal("manage off failed")
	}
	_, settings = f.press(t, manage, "« Back to Bot Settings")

	// Inline Mode.
	_, inline := f.press(t, settings, "Inline Mode")
	if !strings.Contains(inline.Body, "Inline mode is currently disabled") {
		t.Fatalf("inline page = %q", inline.Body)
	}
	_, inline = f.press(t, inline, "Turn on")
	if p := f.profile(t, bot.ID); p.InlinePlaceholder != botFatherDefaultInlinePlaceholder {
		t.Fatalf("placeholder = %q", p.InlinePlaceholder)
	}
	if !strings.Contains(inline.Body, "Inline mode is currently enabled") || !strings.Contains(inline.Body, "Inline location data: disabled") {
		t.Fatalf("inline on page = %q", inline.Body)
	}
	_, inline = f.press(t, inline, "Turn location data on")
	if !f.profile(t, bot.ID).InlineGeo || !strings.Contains(inline.Body, "Inline location data: enabled") {
		t.Fatalf("geo on: page = %q", inline.Body)
	}
	_, prompt := f.press(t, inline, "Edit inline placeholder")
	if !strings.Contains(prompt.Body, "send me the placeholder message") {
		t.Fatalf("placeholder prompt = %q", prompt.Body)
	}
	if reply := f.send(t, "Find GIFs..."); reply.Body != "Success! Inline settings updated. /help" {
		t.Fatalf("placeholder reply = %q", reply.Body)
	}
	if p := f.profile(t, bot.ID); p.InlinePlaceholder != "Find GIFs..." {
		t.Fatalf("placeholder = %q", p.InlinePlaceholder)
	}
	_, inline = f.press(t, f.reload(t, prompt), "« Back to Inline Mode")
	if !strings.Contains(inline.Body, "Placeholder: Find GIFs...") {
		t.Fatalf("inline page = %q", inline.Body)
	}
	_, inline = f.press(t, inline, "Turn off")
	if p := f.profile(t, bot.ID); p.InlinePlaceholder != "" || !strings.Contains(inline.Body, "currently disabled") {
		t.Fatalf("inline off: placeholder=%q", p.InlinePlaceholder)
	}
}

func TestBotFatherMyBotsMenuButton(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "App Bot", "menu_app_bot")
	_, settings := f.press(t, f.openBot(t, "menu_app_bot"), "Bot Settings")
	_, mb := f.press(t, settings, "Menu Button")
	if !strings.Contains(mb.Body, "Default") {
		t.Fatalf("menu button page = %q", mb.Body)
	}
	if _, ok := botFatherMenuButton(mb, "Remove menu button"); ok {
		t.Fatal("nothing to remove yet")
	}
	_, prompt := f.press(t, mb, "Configure menu button")
	if !strings.Contains(prompt.Body, "Send me the URL") {
		t.Fatalf("prompt = %q", prompt.Body)
	}
	if reply := f.send(t, "https://app.example.com/start"); reply.Body != menuButtonTitlePrompt() {
		t.Fatalf("after URL = %q", reply.Body)
	}
	if reply := f.send(t, "Open App"); !strings.HasPrefix(reply.Body, "Success! The menu button \"Open App\" now opens https://app.example.com/start") {
		t.Fatalf("after title = %q", reply.Body)
	}
	want := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: "Open App", URL: "https://app.example.com/start"}
	if got := f.profile(t, bot.ID).MenuButton; got != want {
		t.Fatalf("menu button = %+v", got)
	}

	// An invalid URL is rejected by SetBotMenuButton and the step restarts.
	_, mb = f.press(t, f.reload(t, prompt), "« Back to Menu Button")
	f.press(t, mb, "Configure menu button")
	f.send(t, "http://insecure.example.com")
	if reply := f.send(t, "Open"); !strings.Contains(reply.Body, "menu button is invalid") {
		t.Fatalf("invalid reply = %q", reply.Body)
	}
	if state, found := f.chatState(t); !found || state.Draft[botFatherDraftMenuURL] != "" {
		t.Fatalf("state after invalid = %+v %v", state, found)
	}
	if got := f.profile(t, bot.ID).MenuButton; got != want {
		t.Fatalf("invalid input changed the button: %+v", got)
	}

	_, mb = f.press(t, f.reload(t, mb), "« Back to Menu Button")
	if !strings.Contains(mb.Body, "Opens the Mini App https://app.example.com/start") {
		t.Fatalf("menu button page = %q", mb.Body)
	}
	_, mb = f.press(t, mb, "Remove menu button")
	if got := f.profile(t, bot.ID).MenuButton; got.Type != domain.BotMenuButtonDefault {
		t.Fatalf("after remove = %+v", got)
	}
	if !strings.Contains(mb.Body, "Default") {
		t.Fatalf("page after remove = %q", mb.Body)
	}
}

func TestBotFatherMyBotsDeleteConfirm(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Doomed Bot", "menu_doomed_bot")
	page := f.openBot(t, "menu_doomed_bot")

	_, confirm := f.press(t, page, "Delete Bot")
	if confirm.Body != "You are about to delete your bot Doomed Bot @menu_doomed_bot. Is that correct?" {
		t.Fatalf("confirm = %q", confirm.Body)
	}
	_, back := f.press(t, confirm, "Nope, nevermind")
	if !strings.HasPrefix(back.Body, "Here it is:") {
		t.Fatalf("nevermind = %q", back.Body)
	}
	_, confirm = f.press(t, back, "Delete Bot")
	_, sure := f.press(t, confirm, "Yes, delete the bot")
	if !strings.HasPrefix(sure.Body, "Are you totally sure you want to delete @menu_doomed_bot?") {
		t.Fatalf("second confirm = %q", sure.Body)
	}
	if f.store.deleteCalls != 0 || f.rev.botUserID != 0 {
		t.Fatal("nothing may be deleted before the final confirmation")
	}
	_, done := f.press(t, sure, "Yes, I am totally sure")
	if f.store.deleteCalls != 1 || f.rev.botUserID != bot.ID {
		t.Fatalf("deleteCalls=%d revoked=%d", f.store.deleteCalls, f.rev.botUserID)
	}
	if !strings.HasPrefix(done.Body, "Done! The bot @menu_doomed_bot is gone.") {
		t.Fatalf("done = %q", done.Body)
	}
	if fmt.Sprint(rowTexts(done)) != fmt.Sprint([][]string{{"« Back to Bot List"}}) {
		t.Fatalf("done rows = %q", rowTexts(done))
	}
}

func TestBotFatherMyBotsDeleteUnsupportedStore(t *testing.T) {
	svc, users, _, messages := newTestService(t) // plain memory store: no DeleteBotAccount
	owner := newOwner(t, users, "+3101")
	bot := makeBot(t, svc, owner, "Sticky Bot", "menu_sticky_bot")
	// MessageID 0: no menu message to edit, so the page is posted anew.
	answer, _, err := svc.OnCallbackQuery(context.Background(), domain.BotCallbackQuery{
		BotUserID: domain.BotFatherUserID, UserID: owner.ID, MessageID: 0,
		Data: []byte(bfData(bfDeleteYes, bot.ID)),
	})
	if err != nil || answer.Message != botFatherNotAvailableText {
		t.Fatalf("answer = %+v err = %v", answer, err)
	}
	if after := lastBotFatherReply(t, messages, owner.ID); !strings.HasPrefix(after.Body, "Here it is: Sticky Bot") {
		t.Fatalf("page after unsupported delete = %q", after.Body)
	}
}

func TestBotFatherMyBotsBackOnEveryPage(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.bot(t, "Back Bot", "menu_back_bot")
	cases := []struct {
		path   []string
		back   string
		parent string
	}{
		{nil, "« Back to Bot List", "Choose a bot from the list below:"},
		{[]string{"API Token"}, "« Back to Bot", "Here it is:"},
		{[]string{"API Token", "Revoke current token"}, "Nope, nevermind", "Here is the token"},
		{[]string{"Edit Bot"}, "« Back to Bot", "Here it is:"},
		{[]string{"Edit Bot", "Edit Name"}, "« Back to Edit Bot", "Edit @menu_back_bot info."},
		{[]string{"Edit Bot", "Edit Description"}, "« Back to Edit Bot", "Edit @menu_back_bot info."},
		{[]string{"Edit Bot", "Edit About"}, "« Back to Edit Bot", "Edit @menu_back_bot info."},
		{[]string{"Edit Bot", "Edit Commands"}, "« Back to Edit Bot", "Edit @menu_back_bot info."},
		{[]string{"Bot Settings"}, "« Back to Bot", "Here it is:"},
		{[]string{"Bot Settings", "Inline Mode"}, "« Back to Bot Settings", "Settings for"},
		{[]string{"Bot Settings", "Inline Mode", "Turn on", "Edit inline placeholder"}, "« Back to Inline Mode", "Inline mode is currently"},
		{[]string{"Bot Settings", "Allow Groups?"}, "« Back to Bot Settings", "Settings for"},
		{[]string{"Bot Settings", "Group Privacy"}, "« Back to Bot Settings", "Settings for"},
		{[]string{"Bot Settings", "Menu Button"}, "« Back to Bot Settings", "Settings for"},
		{[]string{"Bot Settings", "Menu Button", "Configure menu button"}, "« Back to Menu Button", "Menu button of"},
		{[]string{"Delete Bot"}, "Nope, nevermind", "Here it is:"},
		{[]string{"Delete Bot", "Yes, delete the bot"}, "Nope, nevermind", "Here it is:"},
	}
	for _, c := range cases {
		msg := f.openBot(t, "menu_back_bot")
		for _, label := range c.path {
			_, msg = f.press(t, msg, label)
		}
		_, parent := f.press(t, msg, c.back)
		if !strings.HasPrefix(parent.Body, c.parent) {
			t.Fatalf("%v → %q gave %q, want %q…", c.path, c.back, parent.Body, c.parent)
		}
		if _, found := f.chatState(t); found {
			t.Fatalf("%v → %q left a chat state", c.path, c.back)
		}
	}
}

func TestBotFatherMyBotsRejectsStrangersBot(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.bot(t, "Mine", "menu_mine_bot")
	stranger := newOwner(t, f.users, "+3102")
	theirs := makeBot(t, f.svc, stranger, "Theirs", "menu_theirs_bot")
	theirToken, err := f.svc.ExportBotToken(context.Background(), stranger.ID, theirs.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	list := f.send(t, "/mybots")
	if _, ok := botFatherMenuButton(list, "@menu_theirs_bot"); ok {
		t.Fatal("a stranger's bot is listed")
	}
	for _, data := range []string{
		bfData(bfBot, theirs.ID),
		bfData(bfToken, theirs.ID),
		bfData(bfRevokeYes, theirs.ID),
		bfData(bfGroupsSet, theirs.ID, "0"),
		bfData(bfPrivacySet, theirs.ID, "0"),
		bfData(bfInlineSet, theirs.ID, "1"),
		bfData(bfMenuButtonOff, theirs.ID),
		bfData(bfEditName, theirs.ID),
		bfData(bfDeleteYes, theirs.ID),
		bfData(bfBot, domain.BotFatherUserID),
	} {
		answer := f.pressData(t, list, data)
		if answer.Message != botFatherBotGoneText {
			t.Fatalf("%s answer = %+v", data, answer)
		}
		page := f.reload(t, list)
		if page.Body != "Choose a bot from the list below:" || strings.Contains(page.Body, theirToken) {
			t.Fatalf("%s page = %q", data, page.Body)
		}
	}
	p, _, _ := f.store.GetBot(context.Background(), theirs.ID)
	if p.Nochats || p.ChatHistory || p.InlinePlaceholder != "" {
		t.Fatalf("stranger's bot settings changed: %+v", p)
	}
	if got, _ := f.svc.ExportBotToken(context.Background(), stranger.ID, theirs.ID, false); got != theirToken {
		t.Fatal("stranger's token was revoked")
	}
	if f.store.deleteCalls != 0 || f.rev.botUserID != 0 {
		t.Fatal("stranger's bot was touched")
	}
	if _, found := f.chatState(t); found {
		t.Fatal("a stranger's bot entered an input step")
	}
}

func TestBotFatherMyBotsStaleData(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Stale Bot", "menu_stale_bot")
	page := f.openBot(t, "menu_stale_bot")
	for _, data := range []string{
		fmt.Sprintf("bf:v0:b:%d", bot.ID), // an older layout
		fmt.Sprintf("bf:v1:zz:%d", bot.ID),
		"bf:v1:b:notanumber",
		fmt.Sprintf("bf:v1:b:%d:extra", bot.ID),
		fmt.Sprintf("bf:v1:sgs:%d:2", bot.ID),
		"bf:v1:l:-1",
		"bf:v1:",
		"pm:v1:m",
	} {
		answer := f.pressData(t, page, data)
		if answer.Message != serviceBotMenuStaleText {
			t.Fatalf("%q answer = %+v", data, answer)
		}
		if got := f.reload(t, page); got.Body != "Choose a bot from the list below:" {
			t.Fatalf("%q page = %q", data, got.Body)
		}
	}
	if f.profile(t, bot.ID).Nochats {
		t.Fatal("stale toggle data changed a setting")
	}
	// A bot that no longer exists.
	if answer := f.pressData(t, page, bfData(bfBot, 987654321)); answer.Message != botFatherBotGoneText {
		t.Fatalf("missing bot answer = %+v", answer)
	}
}

func TestBotFatherMyBotsOldMessagePostsNewPage(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.bot(t, "Old Bot", "menu_old_bot")
	list := f.send(t, "/mybots")
	f.now = f.now.Add(serviceBotMenuEditMaxAge + time.Hour)
	button, _ := botFatherMenuButton(list, "@menu_old_bot")
	f.pressData(t, list, string(button.Data))
	msgs := f.botMessages(t)
	if len(msgs) != 2 || msgs[0].Body != list.Body || !strings.HasPrefix(msgs[1].Body, "Here it is:") {
		t.Fatalf("messages = %d", len(msgs))
	}
}

func TestBotFatherSlashCommandsStillWorkWithMenu(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	bot := f.bot(t, "Slash Bot", "menu_slash_bot")
	page := f.openBot(t, "menu_slash_bot")
	_, edit := f.press(t, page, "Edit Bot")
	f.press(t, edit, "Edit Name")
	// A slash command replaces the step the menu started.
	f.send(t, "/setabouttext")
	f.send(t, "@menu_slash_bot")
	if reply := f.send(t, "About text"); reply.Body != "Success! About section updated. /help" || reply.ReplyMarkup != nil {
		t.Fatalf("about reply = %q %+v", reply.Body, reply.ReplyMarkup)
	}
	if u, _, _ := f.users.ByID(context.Background(), bot.ID); u.FirstName != "Slash Bot" || u.About != "About text" {
		t.Fatalf("bot = %q / %q", u.FirstName, u.About)
	}
	if reply := f.send(t, "/token"); !strings.Contains(reply.Body, "Choose a bot") {
		t.Fatalf("/token = %q", reply.Body)
	}
	if reply := f.send(t, "@menu_slash_bot"); !strings.Contains(reply.Body, f.token(t, bot.ID)) {
		t.Fatal("/token did not show the token")
	}
	// /mybots ends a pending step.
	f.send(t, "/setname")
	f.send(t, "@menu_slash_bot")
	f.send(t, "/mybots")
	if _, found := f.chatState(t); found {
		t.Fatal("/mybots must end the pending step")
	}
}

func TestBotFatherMyBotsTelegramLogin(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.svc.telegramLogin = newBotFatherTelegramLoginService(t)
	bot := f.bot(t, "Login Bot", "menu_login_bot")
	_, settings := f.press(t, f.openBot(t, "menu_login_bot"), "Bot Settings")
	_, login := f.press(t, settings, "Domain & Telegram Login")
	if !strings.HasPrefix(login.Body, "Telegram Login is not configured for @menu_login_bot.") {
		t.Fatalf("login page = %q", login.Body)
	}
	_, prompt := f.press(t, login, "Configure Telegram Login")
	if !strings.Contains(prompt.Body, "Client ID: "+fmt.Sprint(bot.ID)) || !strings.Contains(prompt.Body, "add origin") {
		t.Fatalf("configure prompt = %q", prompt.Body)
	}
	if state, found := f.chatState(t); !found || state.Command != botFatherCmdSetLogin || state.Draft[botFatherDraftVia] != botFatherDraftViaMenu {
		t.Fatalf("state = %+v %v", state, found)
	}
	if reply := f.send(t, "add origin http://rp.example.test:3000"); !strings.Contains(reply.Body, "Success!") {
		t.Fatalf("add origin reply = %q", reply.Body)
	}
	_, back := f.press(t, f.reload(t, prompt), "« Back to Bot Settings")
	if !strings.HasPrefix(back.Body, "Settings for") {
		t.Fatalf("back = %q", back.Body)
	}
	if _, found := f.chatState(t); found {
		t.Fatal("Back must end the Telegram Login step")
	}
	_, login = f.press(t, back, "Domain & Telegram Login")
	if !strings.Contains(login.Body, "Telegram Login for @menu_login_bot") || !strings.Contains(login.Body, "rp.example.test") {
		t.Fatalf("configured login page = %q", login.Body)
	}
}
