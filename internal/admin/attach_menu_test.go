package admin

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

type fakeAttachMenuBots struct {
	fakeBotService
	items []domain.BotAttachMenuReview
	calls []string
}

func (f *fakeAttachMenuBots) ListAttachMenuBotsForReview(context.Context) ([]domain.BotAttachMenuReview, error) {
	return f.items, nil
}

func (f *fakeAttachMenuBots) SetAttachMenuBotReview(_ context.Context, botUserID int64, status string, promoted bool, reviewer string) error {
	for i := range f.items {
		if f.items[i].Bot.BotUserID == botUserID {
			f.items[i].Bot.ReviewStatus, f.items[i].Bot.Promoted, f.items[i].Bot.ReviewedBy = status, promoted, reviewer
			f.calls = append(f.calls, status)
			return nil
		}
	}
	return domain.ErrBotNotFound
}

func TestAttachMenuBotReviewCommand(t *testing.T) {
	ctx := context.Background()
	bots := &fakeAttachMenuBots{items: []domain.BotAttachMenuReview{
		{Bot: domain.BotAttachMenuBot{BotUserID: 42, ReviewStatus: domain.AttachMenuReviewApproved}, Label: "VPN", EnabledUsers: 62},
		{Bot: domain.BotAttachMenuBot{BotUserID: 77, ReviewStatus: domain.AttachMenuReviewPending}, Label: "New"},
	}}
	repo := newMemoryCommandRepo()
	svc := NewService(Dependencies{Commands: repo, Bots: bots, Now: fixedNow})

	view, err := svc.AttachMenuBots(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(view.Bots) != 2 || view.Bots[0].BotUserID != 77 || view.Bots[1].EnabledUsers != 62 {
		t.Fatalf("view = %+v, want pending first", view.Bots)
	}

	meta := func(id string, dry bool) CommandMeta {
		return CommandMeta{CommandID: id, Actor: "ops", Reason: "reviewed", DryRun: dry}
	}
	if _, err := svc.SetAttachMenuBotReview(ctx, SetAttachMenuBotReviewRequest{CommandMeta: meta("dry", true), BotUserID: 77, Status: domain.AttachMenuReviewApproved}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(bots.calls) != 0 {
		t.Fatal("dry run changed the review")
	}
	if _, err := svc.SetAttachMenuBotReview(ctx, SetAttachMenuBotReviewRequest{CommandMeta: meta("run", false), BotUserID: 77, Status: domain.AttachMenuReviewApproved}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got := bots.items[1].Bot; got.ReviewStatus != domain.AttachMenuReviewApproved || got.ReviewedBy != "ops" {
		t.Fatalf("after approve = %+v", got)
	}
	if cmd, ok := repo.items["run"]; !ok || cmd.Action != ActionSetAttachMenuBotReview {
		t.Fatalf("audit record = %+v (found %v)", cmd, ok)
	}

	for name, req := range map[string]SetAttachMenuBotReviewRequest{
		"promote pending": {CommandMeta: meta("bad1", false), BotUserID: 77, Status: domain.AttachMenuReviewPending, Promoted: true},
		"approve system":  {CommandMeta: meta("bad2", false), BotUserID: domain.BotFatherUserID, Status: domain.AttachMenuReviewApproved},
		"unknown status":  {CommandMeta: meta("bad3", false), BotUserID: 77, Status: "maybe"},
		"no registration": {CommandMeta: meta("bad4", false), BotUserID: 99, Status: domain.AttachMenuReviewDisabled},
	} {
		if _, err := svc.SetAttachMenuBotReview(ctx, req); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
