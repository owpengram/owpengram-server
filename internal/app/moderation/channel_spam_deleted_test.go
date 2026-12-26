package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// fakeChannelSpamReader serves live messages through GetMessages and
// soft-deleted ones through GetDeletedMessagesForReport, like channels.Service.
type fakeChannelSpamReader struct {
	self         domain.ChannelMember
	live         []domain.ChannelMessage
	deleted      []domain.ChannelMessage
	deletedCalls int
}

func (f *fakeChannelSpamReader) GetMessages(_ context.Context, _, channelID int64, ids []int) (domain.ChannelHistory, error) {
	return domain.ChannelHistory{Self: f.self, Messages: pickChannelMessages(f.live, channelID, ids)}, nil
}

func (f *fakeChannelSpamReader) FindMessageReaction(context.Context, int64, domain.ChannelMessageReactionLookupRequest) (domain.ChannelMessageReactionLookup, bool, error) {
	return domain.ChannelMessageReactionLookup{}, false, nil
}

func (f *fakeChannelSpamReader) GetDeletedMessagesForReport(_ context.Context, _, channelID int64, ids []int) (domain.ChannelHistory, error) {
	f.deletedCalls++
	return domain.ChannelHistory{Self: f.self, Messages: pickChannelMessages(f.deleted, channelID, ids)}, nil
}

func pickChannelMessages(all []domain.ChannelMessage, channelID int64, ids []int) []domain.ChannelMessage {
	want := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	out := make([]domain.ChannelMessage, 0, len(ids))
	for _, m := range all {
		if _, ok := want[m.ID]; ok && m.ChannelID == channelID {
			out = append(out, m)
		}
	}
	return out
}

func TestReportChannelSpamAcceptsDeletedMessagesFromAdmins(t *testing.T) {
	const channelID, spammerID, adminID = int64(500), int64(77), int64(10)
	deletedSpam := domain.ChannelMessage{
		ChannelID: channelID, ID: 41, SenderUserID: spammerID,
		From: domain.Peer{Type: domain.PeerTypeUser, ID: spammerID},
		Date: 1_700_000_000, Body: "spam", Deleted: true,
		Media: &domain.MessageMedia{Photo: &domain.Photo{ID: 9001, Sizes: []domain.PhotoSize{{Type: "x"}}}},
	}
	otherChannel := deletedSpam
	otherChannel.ChannelID, otherChannel.ID = channelID+1, 42
	reader := &fakeChannelSpamReader{
		self: domain.ChannelMember{
			ChannelID: channelID, UserID: adminID, Role: domain.ChannelRoleAdmin,
			Status: domain.ChannelMemberActive, AdminRights: domain.ChannelAdminRights{DeleteMessages: true},
		},
		deleted: []domain.ChannelMessage{deletedSpam, otherChannel},
	}
	reports := memory.NewModerationReportStore()
	service := NewService(reports, WithMessageReaders(nil, reader))
	req := domain.ModerationChannelSpamReportRequest{
		ReporterUserID: adminID, ChannelID: channelID, ParticipantUserID: spammerID,
		MessageIDs: []int{41}, CreatedAt: time.Now().UTC(),
	}
	report, created, err := service.ReportChannelSpam(context.Background(), req)
	if err != nil || !created {
		t.Fatalf("report deleted spam: created=%v err=%v", created, err)
	}
	if len(report.Items) != 1 || report.Items[0].AuthorUserID != spammerID || len(report.MediaHolds) == 0 {
		t.Fatalf("report = %+v, want one item by the spammer with its photo held", report)
	}
	var ev channelMessageEvidenceV1
	if err := json.Unmarshal(report.Items[0].Evidence, &ev); err != nil || !ev.Deleted || ev.Body != "spam" || ev.SenderUserID != spammerID {
		t.Fatalf("evidence = %+v err %v, want deleted snapshot", ev, err)
	}
	again, created, err := service.ReportChannelSpam(context.Background(), req)
	if err != nil || created || again.ID != report.ID {
		t.Fatalf("retry = id %d created %v err %v, want the same report", again.ID, created, err)
	}

	// An id that only exists (deleted) in another channel is not accepted.
	req.MessageIDs = []int{42}
	if _, _, err := service.ReportChannelSpam(context.Background(), req); !errors.Is(err, domain.ErrModerationEvidenceNotFound) {
		t.Fatalf("other channel id err = %v, want evidence not found", err)
	}

	// A plain member never reaches deleted rows.
	reader.self = domain.ChannelMember{ChannelID: channelID, UserID: adminID, Role: domain.ChannelRoleMember, Status: domain.ChannelMemberActive}
	reader.deletedCalls = 0
	req.MessageIDs = []int{41}
	if _, _, err := service.ReportChannelSpam(context.Background(), req); !errors.Is(err, domain.ErrModerationEvidenceNotFound) {
		t.Fatalf("member report of deleted message err = %v, want evidence not found", err)
	}
	if reader.deletedCalls != 0 {
		t.Fatalf("deleted reader calls for a member = %d, want 0", reader.deletedCalls)
	}
}
