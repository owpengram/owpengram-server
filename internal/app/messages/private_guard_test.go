package messages

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type restrictedGuard struct{ allowed map[int64]bool }

func (g restrictedGuard) CheckPrivateMessage(_ context.Context, sender, recipient int64) error {
	if sender == 1001 && !g.allowed[recipient] {
		return domain.ErrPeerFlood
	}
	return nil
}

type brokenGuard struct{}

func (brokenGuard) CheckPrivateMessage(context.Context, int64, int64) error {
	return errors.New("database is down")
}

func TestPrivateMessageGuard(t *testing.T) {
	ctx := context.Background()
	svc := NewService(memory.NewMessageStore(), nil, WithPrivateMessageGuard(restrictedGuard{allowed: map[int64]bool{1003: true}}))
	if _, err := svc.SendPrivateText(ctx, 1001, domain.SendPrivateTextRequest{
		SenderUserID: 1001, RecipientUserID: 1002, RandomID: 1, Message: "hi stranger", Date: 1_700_000_000,
	}); !errors.Is(err, domain.ErrPeerFlood) {
		t.Fatalf("restricted -> stranger err = %v, want ErrPeerFlood", err)
	}
	if _, err := svc.SendPrivateText(ctx, 1001, domain.SendPrivateTextRequest{
		SenderUserID: 1001, RecipientUserID: 1003, RandomID: 2, Message: "hi contact", Date: 1_700_000_000,
	}); err != nil {
		t.Fatalf("restricted -> contact err = %v", err)
	}
	// Server-generated service messages are never checked.
	if _, err := svc.SendPrivateText(ctx, 1001, domain.SendPrivateTextRequest{
		SenderUserID: 1001, RecipientUserID: 1002, RandomID: 3, Date: 1_700_000_000,
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindService, ServiceAction: &domain.MessageServiceAction{Kind: domain.MessageServiceActionHistoryClear}},
	}); errors.Is(err, domain.ErrPeerFlood) {
		t.Fatal("service messages must not be refused by restricted mode")
	}
	if _, err := svc.ForwardPrivateMessages(ctx, 1001, domain.ForwardPrivateMessagesRequest{
		OwnerUserID: 1001, ToUserID: 1002, FromPeer: domain.Peer{Type: domain.PeerTypeUser, ID: 1003}, MessageIDs: []int{1}, RandomIDs: []int64{9},
	}); !errors.Is(err, domain.ErrPeerFlood) {
		t.Fatalf("restricted forward err = %v, want ErrPeerFlood", err)
	}

	// The guard's own failure never blocks a message.
	open := NewService(memory.NewMessageStore(), nil, WithPrivateMessageGuard(brokenGuard{}))
	if _, err := open.SendPrivateText(ctx, 1001, domain.SendPrivateTextRequest{
		SenderUserID: 1001, RecipientUserID: 1002, RandomID: 4, Message: "still delivered", Date: 1_700_000_000,
	}); err != nil {
		t.Fatalf("broken guard err = %v", err)
	}
}
