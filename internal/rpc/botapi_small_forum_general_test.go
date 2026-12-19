package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: the General topic keeps its title and closed/hidden state;
// hide also closes, reopen also unhides, and bots get the service messages.
func TestBotAPIGeneralForumTopic(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := f.chatID()
	if _, err := f.channels.SetForum(f.ctx, f.owner.ID, f.channel.ID, true, false, false); err != nil {
		t.Fatalf("enable forum: %v", err)
	}
	title := "Lobby"
	_, err := f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Title: &title})
	wantBotAPIText(t, "edit without rights", err, "Not enough rights to edit the topic")
	_, err = f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Hidden: botAPIForumBool(true)})
	wantBotAPIText(t, "hide without rights", err, "Not enough rights to close or open the topic")

	f.promoteBot(t, allBotAdminRights())
	if ok, err := f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Title: &title}); err != nil || !ok {
		t.Fatalf("edit = %v, %v", ok, err)
	}
	general := func() domain.ChannelForumTopic {
		t.Helper()
		g, err := f.channels.GeneralForumTopic(f.ctx, f.owner.ID, f.channel.ID)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if g := general(); g.Title != "Lobby" || g.Closed || g.Hidden {
		t.Fatalf("after edit = %+v", g)
	}
	// Same title again: TDLib treats TOPIC_NOT_MODIFIED as success.
	if ok, err := f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Title: &title}); err != nil || !ok {
		t.Fatalf("no-op edit = %v, %v", ok, err)
	}
	if ok, err := f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Hidden: botAPIForumBool(true)}); err != nil || !ok {
		t.Fatalf("hide = %v, %v", ok, err)
	}
	if g := general(); !g.Closed || !g.Hidden {
		t.Fatalf("after hide = %+v, want closed and hidden", g)
	}
	if ok, err := f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(false)}); err != nil || !ok {
		t.Fatalf("reopen = %v, %v", ok, err)
	}
	if g := general(); g.Closed || g.Hidden {
		t.Fatalf("after reopen = %+v, want open and visible", g)
	}

	// Clients see the stored state in messages.getForumTopics.
	if ok, err := f.router.BotAPIEditGeneralForumTopic(f.ctx, f.bot.ID, chatID, domain.EditChannelForumTopicRequest{Closed: botAPIForumBool(true)}); err != nil || !ok {
		t.Fatalf("close = %v, %v", ok, err)
	}
	ctx := WithUserID(f.ctx, f.owner.ID)
	// (the fixture has no account service for notify settings, so build the
	// messages.getForumTopics answer directly)
	view, err := f.channels.GetChannel(f.ctx, f.owner.ID, f.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := f.router.forumTopicsResponse(ctx, f.owner.ID, view, domain.ChannelForumTopicList{}, true)
	found := false
	for _, item := range out.Topics {
		if topic, ok := item.(*tg.ForumTopic); ok && topic.ID == 1 {
			found = topic.Title == "Lobby" && topic.Closed && !topic.Hidden
		}
	}
	if !found {
		t.Fatalf("getForumTopics General = %+v", out.Topics)
	}

	// A member's hide via MTProto reaches the bot as a topic_edit with the
	// hidden flag only (general_forum_topic_hidden), posted into General.
	hide := &tg.MessagesEditForumTopicRequest{
		Peer:    &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		TopicID: 1,
	}
	hide.SetHidden(true)
	if _, err := f.router.onMessagesEditForumTopic(ctx, hide); err != nil {
		t.Fatalf("owner hides General: %v", err)
	}
	msg := waitBotAPIMessageEvent(t, f, func(m domain.Message) bool {
		a := m.ChannelAction
		return a != nil && a.Type == domain.ChannelActionTopicEdit && a.Hidden != nil && *a.Hidden && a.Closed == nil
	})
	if msg.ReplyTo != nil {
		t.Fatalf("General edit message replies to %+v", msg.ReplyTo)
	}
	if g := general(); !g.Closed || !g.Hidden {
		t.Fatalf("after owner hide = %+v", g)
	}

	// MTProto: the General topic has no custom icon.
	icon := &tg.MessagesEditForumTopicRequest{
		Peer:    &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		TopicID: 1,
	}
	icon.SetIconEmojiID(5)
	_, err = f.router.onMessagesEditForumTopic(ctx, icon)
	if err == nil {
		t.Fatal("General icon change succeeded")
	}
}
