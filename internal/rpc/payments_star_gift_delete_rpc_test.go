package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// deleteStarGiftRPCGifts 只实现 payments.deleteStarGift 用到的部分，其余方法
// 通过嵌入接口保持满足 GiftsService。
type deleteStarGiftRPCGifts struct {
	GiftsService
	req   domain.StarGiftDeleteRequest
	calls int
	err   error
}

func (s *deleteStarGiftRPCGifts) DeleteStarGift(_ context.Context, req domain.StarGiftDeleteRequest) (domain.StarGiftDeleteResult, error) {
	s.calls++
	s.req = req
	if s.err != nil {
		return domain.StarGiftDeleteResult{}, s.err
	}
	return domain.StarGiftDeleteResult{SavedGiftID: 11, UniqueGiftID: 22, Deleted: true}, nil
}

func deleteStarGiftRouter(t *testing.T) (*Router, *deleteStarGiftRPCGifts, domain.User) {
	t.Helper()
	users := memory.NewUserStore()
	sender, err := users.Create(context.Background(), domain.User{AccessHash: 7101, Phone: "15550007101", FirstName: "Sender"})
	if err != nil {
		t.Fatalf("create sender: %v", err)
	}
	gifts := &deleteStarGiftRPCGifts{}
	r := New(Config{DC: 2}, Deps{Users: appusers.NewService(users), Gifts: gifts}, zaptest.NewLogger(t), clock.System)
	return r, gifts, sender
}

func TestPaymentsDeleteStarGiftDeletesOwnedGift(t *testing.T) {
	r, gifts, sender := deleteStarGiftRouter(t)
	ctx := WithUserID(context.Background(), sender.ID)

	ok, err := r.onPaymentsDeleteStarGift(ctx, &tg.PaymentsDeleteStarGiftRequest{
		Stargift: &tg.InputSavedStarGiftUser{MsgID: 4242},
	})
	if err != nil {
		t.Fatalf("delete star gift: %v", err)
	}
	if !ok {
		t.Fatal("delete star gift returned false, want true")
	}
	if gifts.calls != 1 {
		t.Fatalf("delete calls = %d, want 1", gifts.calls)
	}
	if gifts.req.UserID != sender.ID || gifts.req.Ref.Owner.Type != domain.PeerTypeUser ||
		gifts.req.Ref.Owner.ID != sender.ID || gifts.req.Ref.MsgID != 4242 {
		t.Fatalf("delete request = %+v", gifts.req)
	}
	if gifts.req.Date <= 0 {
		t.Fatalf("delete request has no server date: %+v", gifts.req)
	}
}

func TestPaymentsDeleteStarGiftRejectsForeignOwner(t *testing.T) {
	r, gifts, sender := deleteStarGiftRouter(t)
	ctx := WithUserID(context.Background(), sender.ID)

	// 频道礼物属于频道资产：解析阶段就拒绝，不会走到删除。
	_, err := r.onPaymentsDeleteStarGift(ctx, &tg.PaymentsDeleteStarGiftRequest{
		Stargift: &tg.InputSavedStarGiftChat{Peer: &tg.InputPeerSelf{}, SavedID: 7},
	})
	if err == nil {
		t.Fatal("channel gift was accepted for a personal delete")
	}
	if gifts.calls != 0 {
		t.Fatalf("channel gift still deleted: calls=%d", gifts.calls)
	}
}

func TestPaymentsDeleteStarGiftMapsStoreFailure(t *testing.T) {
	r, gifts, sender := deleteStarGiftRouter(t)
	ctx := WithUserID(context.Background(), sender.ID)

	gifts.err = domain.ErrStarGiftDeleteUnavailable
	ok, err := r.onPaymentsDeleteStarGift(ctx, &tg.PaymentsDeleteStarGiftRequest{
		Stargift: &tg.InputSavedStarGiftUser{MsgID: 4242},
	})
	if ok {
		t.Fatal("delete star gift succeeded on a refused gift")
	}
	if !tgerr.Is(err, "STARGIFT_INVALID") {
		t.Fatalf("delete err = %v, want STARGIFT_INVALID", err)
	}

	gifts.err = domain.ErrStarGiftOwnerInvalid
	_, err = r.onPaymentsDeleteStarGift(ctx, &tg.PaymentsDeleteStarGiftRequest{
		Stargift: &tg.InputSavedStarGiftUser{MsgID: 4242},
	})
	if !tgerr.Is(err, "STARGIFT_OWNER_INVALID") {
		t.Fatalf("owner err = %v, want STARGIFT_OWNER_INVALID", err)
	}
}
