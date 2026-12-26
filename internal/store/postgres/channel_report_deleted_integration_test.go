package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// TestGetDeletedChannelMessagesForReport: channels.reportSpam arrives after
// the admin already deleted the messages, so the report reads the
// soft-deleted rows. Only admins/creators get them, only deleted rows of this
// channel, with sender, text and date intact.
func TestGetDeletedChannelMessagesForReport(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	users := NewUserStore(pool)
	mk := func(n string, hash int64) domain.User {
		t.Helper()
		u, err := users.Create(ctx, domain.User{AccessHash: hash, Phone: "+1996" + suffix + n, FirstName: "Rep" + n})
		if err != nil {
			t.Fatalf("create user %s: %v", n, err)
		}
		return u
	}
	owner, admin, spammer, member := mk("01", 81), mk("02", 82), mk("03", 83), mk("04", 84)
	userIDs := []int64{owner.ID, admin.ID, spammer.ID, member.ID}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", userIDs)
	})

	channels := NewChannelStore(pool)
	newGroup := func(title string) int64 {
		t.Helper()
		created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
			CreatorUserID: owner.ID, Title: title + " " + suffix, Megagroup: true,
			MemberUserIDs: []int64{admin.ID, spammer.ID, member.ID}, Date: 1_700_200_000,
		})
		if err != nil {
			t.Fatalf("create group: %v", err)
		}
		id := created.Channel.ID
		t.Cleanup(func() {
			_, _ = pool.Exec(ctx, "DELETE FROM channel_update_events WHERE channel_id = $1", id)
			_, _ = pool.Exec(ctx, "DELETE FROM channel_admin_log_events WHERE channel_id = $1", id)
			_, _ = pool.Exec(ctx, "DELETE FROM channel_messages WHERE channel_id = $1", id)
			_, _ = pool.Exec(ctx, "DELETE FROM channel_members WHERE channel_id = $1", id)
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", id)
		})
		return id
	}
	groupID := newGroup("Report Deleted")
	otherID := newGroup("Report Deleted Other")
	if _, err := channels.EditChannelAdmin(ctx, domain.EditChannelAdminRequest{
		UserID: owner.ID, ChannelID: groupID, MemberID: admin.ID,
		AdminRights: domain.ChannelAdminRights{DeleteMessages: true}, Date: 1_700_200_010,
	}); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	send := func(channelID int64, randomID int64, text string) int {
		t.Helper()
		res, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
			UserID: spammer.ID, ChannelID: channelID, RandomID: randomID, Message: text, Date: 1_700_200_100,
		})
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		return res.Message.ID
	}
	spam := send(groupID, 1, "spam one")
	live := send(groupID, 2, "still live")
	otherSpam := send(otherID, 3, "spam elsewhere")
	if _, err := channels.DeleteChannelMessages(ctx, domain.DeleteChannelMessagesRequest{
		UserID: admin.ID, ChannelID: groupID, IDs: []int{spam}, Date: 1_700_200_200,
	}); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if _, err := channels.DeleteChannelMessages(ctx, domain.DeleteChannelMessagesRequest{
		UserID: owner.ID, ChannelID: otherID, IDs: []int{otherSpam}, Date: 1_700_200_200,
	}); err != nil {
		t.Fatalf("owner delete in other group: %v", err)
	}

	// The ordinary read path no longer returns the deleted row.
	visible, err := channels.GetChannelMessages(ctx, admin.ID, groupID, []int{spam})
	if err != nil || len(visible.Messages) != 0 {
		t.Fatalf("GetChannelMessages(deleted) = %+v err %v, want nothing", visible.Messages, err)
	}

	for _, reporter := range []domain.User{admin, owner} {
		got, err := channels.GetDeletedChannelMessagesForReport(ctx, reporter.ID, groupID, []int{spam, live, otherSpam + 1000})
		if err != nil {
			t.Fatalf("reporter %d: %v", reporter.ID, err)
		}
		if len(got.Messages) != 1 {
			t.Fatalf("reporter %d messages = %+v, want only the deleted spam", reporter.ID, got.Messages)
		}
		m := got.Messages[0]
		if m.ID != spam || m.ChannelID != groupID || !m.Deleted || m.SenderUserID != spammer.ID || m.Body != "spam one" || m.Date != 1_700_200_100 {
			t.Fatalf("reporter %d message = %+v, want the deleted spam snapshot", reporter.ID, m)
		}
	}
	// A deleted row of another channel is never returned for this one, even
	// when its id is asked for.
	cross, err := channels.GetDeletedChannelMessagesForReport(ctx, admin.ID, groupID, []int{otherSpam})
	if err != nil {
		t.Fatalf("cross-channel id: %v", err)
	}
	for _, m := range cross.Messages {
		if m.ChannelID != groupID {
			t.Fatalf("cross-channel read returned %+v", m)
		}
	}
	// A plain member, and an admin of a different group, get nothing.
	if _, err := channels.GetDeletedChannelMessagesForReport(ctx, member.ID, groupID, []int{spam}); !errors.Is(err, domain.ErrChannelAdminRequired) {
		t.Fatalf("member err = %v, want ErrChannelAdminRequired", err)
	}
	if _, err := channels.GetDeletedChannelMessagesForReport(ctx, admin.ID, otherID, []int{otherSpam}); !errors.Is(err, domain.ErrChannelAdminRequired) {
		t.Fatalf("admin of another group err = %v, want ErrChannelAdminRequired", err)
	}
}
