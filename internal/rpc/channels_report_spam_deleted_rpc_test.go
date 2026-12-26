package rpc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	appmoderation "telesrv/internal/app/moderation"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// The official clients' "Delete" + "Report spam" deletes the messages first
// and sends channels.reportSpam right after. The report must still reach the
// moderation queue with a snapshot of the (soft-)deleted messages.
func TestChannelsReportSpamAcceptsMessagesDeletedByAdmin(t *testing.T) {
	f := newRPCChannelFixture(t)
	r := f.router
	reports := memory.NewModerationReportStore()
	r.deps.Moderation = appmoderation.NewService(
		reports,
		appmoderation.WithMessageReaders(nil, r.deps.Channels),
		appmoderation.WithPeerReaders(r.deps.Users, r.deps.Channels),
	)
	owner := f.user(71, "15550007101", "Owner")
	admin := f.user(72, "15550007102", "Admin")
	spammer := f.user(73, "15550007103", "Spammer")
	bystander := f.user(74, "15550007104", "Bystander")
	channel := f.createLegacyMegagroup(owner, "Report Spam Group", admin, spammer, bystander)

	if _, err := r.onChannelsEditAdmin(f.userCtx(owner), &tg.ChannelsEditAdminRequest{
		Channel:     inputChannel(channel),
		UserID:      inputUser(admin),
		AdminRights: tg.ChatAdminRights{DeleteMessages: true},
	}); err != nil {
		t.Fatalf("promote admin with delete rights only: %v", err)
	}

	send := func(text string, randomID int64) int {
		t.Helper()
		sent, err := r.onMessagesSendMessage(f.userCtx(spammer), &tg.MessagesSendMessageRequest{
			Peer: inputPeerChannel(channel), Message: text, RandomID: randomID,
		})
		if err != nil {
			t.Fatalf("send %q: %v", text, err)
		}
		return sent.(*tg.Updates).Updates[0].(*tg.UpdateMessageID).ID
	}
	spamA := send("buy cheap followers", 7301)
	spamB := send("buy cheap followers again", 7302)
	ownerMsg, err := r.onMessagesSendMessage(f.userCtx(owner), &tg.MessagesSendMessageRequest{
		Peer: inputPeerChannel(channel), Message: "owner text", RandomID: 7101,
	})
	if err != nil {
		t.Fatalf("owner send: %v", err)
	}
	ownerMsgID := ownerMsg.(*tg.Updates).Updates[0].(*tg.UpdateMessageID).ID

	// Admin deletes first, exactly like the clients do.
	if _, err := r.onChannelsDeleteMessages(f.userCtx(admin), &tg.ChannelsDeleteMessagesRequest{
		Channel: inputChannel(channel), ID: []int{spamA, spamB, ownerMsgID},
	}); err != nil {
		t.Fatalf("admin delete: %v", err)
	}

	reportReq := func(ids ...int) *tg.ChannelsReportSpamRequest {
		return &tg.ChannelsReportSpamRequest{
			Channel:     inputChannel(channel),
			Participant: &tg.InputPeerUser{UserID: spammer.ID, AccessHash: spammer.AccessHash},
			ID:          ids,
		}
	}

	// A plain member may not use channels.reportSpam at all.
	if ok, err := r.onChannelsReportSpam(f.userCtx(bystander), reportReq(spamA)); err == nil || ok || !strings.Contains(err.Error(), "CHAT_ADMIN_REQUIRED") {
		t.Fatalf("bystander report = ok %v err %v, want CHAT_ADMIN_REQUIRED", ok, err)
	}
	// A deleted message of someone else cannot be pinned on the participant.
	if ok, err := r.onChannelsReportSpam(f.userCtx(admin), reportReq(spamA, ownerMsgID)); err == nil || ok || !strings.Contains(err.Error(), "MESSAGE_ID_INVALID") {
		t.Fatalf("report with foreign sender = ok %v err %v, want MESSAGE_ID_INVALID", ok, err)
	}
	// An id that is not a message of this channel is refused.
	if ok, err := r.onChannelsReportSpam(f.userCtx(admin), reportReq(spamA, spamB+500)); err == nil || ok || !strings.Contains(err.Error(), "MESSAGE_ID_INVALID") {
		t.Fatalf("report with unknown id = ok %v err %v, want MESSAGE_ID_INVALID", ok, err)
	}
	if got := len(reports.Reports()); got != 0 {
		t.Fatalf("reports after refused attempts = %d, want 0", got)
	}

	if ok, err := r.onChannelsReportSpam(f.userCtx(admin), reportReq(spamA, spamB)); err != nil || !ok {
		t.Fatalf("admin report of deleted spam = ok %v err %v, want true", ok, err)
	}
	// A client retry must not create a second report.
	if ok, err := r.onChannelsReportSpam(f.userCtx(admin), reportReq(spamB, spamA)); err != nil || !ok {
		t.Fatalf("admin report retry = ok %v err %v, want true", ok, err)
	}
	stored := reports.Reports()
	if len(stored) != 1 {
		t.Fatalf("stored reports = %d, want 1", len(stored))
	}
	report := stored[0]
	if report.Source != domain.ModerationSourceChannelSpam || report.ReporterUserID != admin.ID ||
		report.Target != (domain.Peer{Type: domain.PeerTypeChannel, ID: channel.ID}) || len(report.Items) != 2 {
		t.Fatalf("report = %+v, want channel_spam by admin on the group with 2 items", report)
	}
	for i, item := range report.Items {
		if item.AuthorUserID != spammer.ID {
			t.Fatalf("item %d author = %d, want spammer %d", i, item.AuthorUserID, spammer.ID)
		}
		var ev struct {
			MessageID    int    `json:"message_id"`
			SenderUserID int64  `json:"sender_user_id"`
			Body         string `json:"body"`
			Date         int    `json:"date"`
			Deleted      bool   `json:"deleted"`
		}
		if err := json.Unmarshal(item.Evidence, &ev); err != nil {
			t.Fatalf("item %d evidence: %v", i, err)
		}
		if !ev.Deleted || ev.SenderUserID != spammer.ID || !strings.HasPrefix(ev.Body, "buy cheap followers") || ev.Date == 0 || int64(ev.MessageID) != item.ItemID {
			t.Fatalf("item %d evidence = %+v, want deleted snapshot of the spam", i, ev)
		}
	}

	// The owner (creator) may report as well; a live message still works.
	live := send("live spam", 7303)
	if ok, err := r.onChannelsReportSpam(f.userCtx(owner), reportReq(live)); err != nil || !ok {
		t.Fatalf("owner report of live message = ok %v err %v, want true", ok, err)
	}
	if got := len(reports.Reports()); got != 2 {
		t.Fatalf("stored reports after live report = %d, want 2", got)
	}
}

// A member who deleted its own message is no admin: no report, no access to
// the deleted row.
func TestChannelsReportSpamDeletedMessagesNeedAdmin(t *testing.T) {
	f := newRPCChannelFixture(t)
	r := f.router
	reports := memory.NewModerationReportStore()
	r.deps.Moderation = appmoderation.NewService(
		reports,
		appmoderation.WithMessageReaders(nil, r.deps.Channels),
	)
	owner := f.user(81, "15550008101", "Owner")
	spammer := f.user(82, "15550008102", "Spammer")
	channel := f.createLegacyMegagroup(owner, "Report Spam Group 2", spammer)
	sent, err := r.onMessagesSendMessage(f.userCtx(spammer), &tg.MessagesSendMessageRequest{
		Peer: inputPeerChannel(channel), Message: "spam", RandomID: 8201,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	msgID := sent.(*tg.Updates).Updates[0].(*tg.UpdateMessageID).ID
	// The spammer deletes its own message; it is not an admin, so it can
	// neither report nor reach the deleted row.
	if _, err := r.onChannelsDeleteMessages(f.userCtx(spammer), &tg.ChannelsDeleteMessagesRequest{
		Channel: inputChannel(channel), ID: []int{msgID},
	}); err != nil {
		t.Fatalf("self delete: %v", err)
	}
	if ok, err := r.onChannelsReportSpam(f.userCtx(spammer), &tg.ChannelsReportSpamRequest{
		Channel:     inputChannel(channel),
		Participant: &tg.InputPeerUser{UserID: spammer.ID, AccessHash: spammer.AccessHash},
		ID:          []int{msgID},
	}); err == nil || ok {
		t.Fatalf("non-admin report of deleted message = ok %v err %v, want error", ok, err)
	}
	if got := len(reports.Reports()); got != 0 {
		t.Fatalf("stored reports = %d, want 0", got)
	}
}
