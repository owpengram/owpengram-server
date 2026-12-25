package rpc

import (
	"context"
	"errors"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
)

func isMonetizationDisabled(err error) bool {
	var rpcErr *tgerr.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == 400 && rpcErr.Type == "MONETIZATION_DISABLED"
}

// Every refused name must be a real method, or the gate silently misses it.
func TestMonetizationRefusedMethodsAreRealMethods(t *testing.T) {
	names := tg.NamesMap()
	for method := range monetizationRefusedMethods {
		if _, ok := names[method]; !ok {
			t.Errorf("%s is not a TL method name", method)
		}
	}
}

// The gate runs in the production exact-Layer dispatch and refuses the money
// methods only while the switch is off; reading methods are untouched.
func TestMonetizationGateRefusesPaymentRPCs(t *testing.T) {
	refused := []struct {
		name string
		req  bin.Object
	}{
		{"payments.sendStarsForm", &tg.PaymentsSendStarsFormRequest{FormID: 1, Invoice: &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 100, Currency: "XTR", Amount: 100}}}},
		{"payments.getPaymentForm", &tg.PaymentsGetPaymentFormRequest{Invoice: &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 100, Currency: "XTR", Amount: 100}}}},
		{"messages.sendPaidReaction", &tg.MessagesSendPaidReactionRequest{Peer: &tg.InputPeerSelf{}, MsgID: 1, Count: 1, RandomID: 1}},
		{"payments.upgradeStarGift", &tg.PaymentsUpgradeStarGiftRequest{Stargift: &tg.InputSavedStarGiftUser{MsgID: 1}}},
	}
	ctx := WithUserID(context.Background(), 1000000001)
	for _, disabled := range []bool{true, false} {
		r := New(Config{MonetizationDisabled: disabled}, Deps{}, zaptest.NewLogger(t), clock.System)
		for _, tt := range refused {
			body := encodeExactLayerRPC(t, tlprofile.ProfileCanonical, tt.req)
			admitted, err := r.AdmitLayer(tlprofile.ProfileCanonical, &body, tlprofile.Limits{})
			if err != nil {
				t.Fatalf("%s: admit: %v", tt.name, err)
			}
			_, method, err := r.DispatchAdmitted(ctx, [8]byte{}, 0, 0, 0, admitted)
			if method != tt.name {
				t.Fatalf("dispatched %q, want %q", method, tt.name)
			}
			if got := isMonetizationDisabled(err); got != disabled {
				t.Fatalf("disabled=%v %s: err = %v", disabled, tt.name, err)
			}
		}
		// Reading the balance keeps working either way.
		result, method := dispatchExactLayerRPCTest(t, r, ctx, tlprofile.ProfileCanonical, &tg.PaymentsGetStarsStatusRequest{Peer: &tg.InputPeerSelf{}})
		if method != "payments.getStarsStatus" || result == nil {
			t.Fatalf("disabled=%v: getStarsStatus = %v %q", disabled, result, method)
		}
	}
}

// The purchase screens load these lists; they answer empty, not with an
// error, so no client loops on them or fails to open its popup.
func TestMonetizationOffListsAreEmpty(t *testing.T) {
	r := New(Config{MonetizationDisabled: true}, Deps{}, zaptest.NewLogger(t), clock.System)
	ctx := WithUserID(context.Background(), 1000000001)
	if topup, err := r.onPaymentsGetStarsTopupOptions(ctx); err != nil || topup == nil || len(topup) != 0 {
		t.Fatalf("topup options = %v, %v", topup, err)
	}
	if gift, err := r.onPaymentsGetStarsGiftOptions(ctx, &tg.PaymentsGetStarsGiftOptionsRequest{}); err != nil || gift == nil || len(gift) != 0 {
		t.Fatalf("gift options = %v, %v", gift, err)
	}
	if giveaway, err := r.onPaymentsGetStarsGiveawayOptions(ctx); err != nil || giveaway == nil || len(giveaway) != 0 {
		t.Fatalf("giveaway options = %v, %v", giveaway, err)
	}
	if codes, err := r.onPaymentsGetPremiumGiftCodeOptions(ctx, &tg.PaymentsGetPremiumGiftCodeOptionsRequest{}); err != nil || codes == nil || len(codes) != 0 {
		t.Fatalf("premium gift code options = %v, %v", codes, err)
	}
	catalog, err := r.onPaymentsGetStarGifts(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if gifts, ok := catalog.(*tg.PaymentsStarGifts); !ok || len(gifts.Gifts) != 0 || gifts.Hash != monetizationOffGiftCatalogHash {
		t.Fatalf("gift catalog = %#v", catalog)
	}
	resale, err := r.onPaymentsGetResaleStarGifts(ctx, &tg.PaymentsGetResaleStarGiftsRequest{GiftID: 1, Limit: 10})
	if err != nil || resale == nil || len(resale.Gifts) != 0 {
		t.Fatalf("resale = %#v, %v", resale, err)
	}
}

// channelFull leaves out the paid capabilities; a broadcast channel with
// Direct Messages keeps paid_messages_available, which they share.
func TestMonetizationOffChannelFull(t *testing.T) {
	newFull := func() *tg.ChannelFull {
		full := &tg.ChannelFull{}
		full.SetPaidMediaAllowed(true)
		full.SetPaidReactionsAvailable(true)
		full.SetCanViewStarsRevenue(true)
		full.SetStargiftsAvailable(true)
		full.SetPaidMessagesAvailable(true)
		full.SetSendPaidMessagesStars(50)
		return full
	}
	on := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	full := newFull()
	on.applyMonetizationToChannelFull(full, domain.Channel{Megagroup: true})
	if !full.PaidMediaAllowed || !full.PaidReactionsAvailable || !full.CanViewStarsRevenue || !full.PaidMessagesAvailable {
		t.Fatal("monetization on changed channelFull")
	}

	off := New(Config{MonetizationDisabled: true}, Deps{}, zaptest.NewLogger(t), clock.System)
	full = newFull()
	off.applyMonetizationToChannelFull(full, domain.Channel{Megagroup: true})
	if full.PaidMediaAllowed || full.PaidReactionsAvailable || full.CanViewStarsRevenue || full.StargiftsAvailable || full.PaidMessagesAvailable {
		t.Fatalf("paid capabilities left in a group: %+v", full)
	}
	if stars, ok := full.GetSendPaidMessagesStars(); ok || stars != 0 {
		t.Fatalf("paid messages price = %d, %v", stars, ok)
	}
	full = newFull()
	off.applyMonetizationToChannelFull(full, domain.Channel{Broadcast: true, BroadcastMessagesAllowed: true})
	if !full.PaidMessagesAvailable {
		t.Fatal("a channel with Direct Messages lost paid_messages_available")
	}
}

// A stored paid-messages price is not charged, not advertised and not
// overwritten while monetization is off; setting a new price is refused.
func TestMonetizationOffPaidMessages(t *testing.T) {
	ctx := context.Background()
	r, account, _, _, alice, bob := newPrivateRequirementRouter(t, false)
	if _, err := account.SetGlobalPrivacy(ctx, bob.ID, domain.GlobalPrivacy{NoncontactPeersPaidStars: 7, DisplayGiftsButton: true}); err != nil {
		t.Fatal(err)
	}
	r.cfg.MonetizationDisabled = true

	requirements, err := r.onUsersGetRequirementsToContact(WithUserID(ctx, alice.ID), []tg.InputUserClass{
		&tg.InputUser{UserID: bob.ID, AccessHash: bob.AccessHash},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := requirements[0].(*tg.RequirementToContactEmpty); !ok {
		t.Fatalf("requirement = %#v, want empty", requirements[0])
	}
	_, err = r.onMessagesSendMessage(WithUserID(ctx, alice.ID), &tg.MessagesSendMessageRequest{
		Peer:     &tg.InputPeerUser{UserID: bob.ID, AccessHash: bob.AccessHash},
		Message:  "hello",
		RandomID: 91001,
	})
	if err != nil {
		t.Fatalf("free send to a priced account: %v", err)
	}
	if stub := r.deps.Messages.(*captureMessages); stub.sendReq.PaidStars != 0 {
		t.Fatalf("charged %d Stars", stub.sendReq.PaidStars)
	}

	got, err := r.onAccountGetGlobalPrivacySettings(WithUserID(ctx, bob.ID))
	if err != nil {
		t.Fatal(err)
	}
	if stars, ok := got.GetNoncontactPeersPaidStars(); ok || stars != 0 || got.DisplayGiftsButton {
		t.Fatalf("own privacy shows price %d/%v gift button %v", stars, ok, got.DisplayGiftsButton)
	}
	// A save from the client (which sees no price) keeps the stored one.
	if _, err := r.onAccountSetGlobalPrivacySettings(WithUserID(ctx, bob.ID), tg.GlobalPrivacySettings{HideReadMarks: true}); err != nil {
		t.Fatal(err)
	}
	stored, err := account.GetAccountSettings(ctx, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.GlobalPrivacy.NoncontactPeersPaidStars != 7 || !stored.GlobalPrivacy.DisplayGiftsButton || !stored.GlobalPrivacy.HideReadMarks {
		t.Fatalf("stored privacy = %+v", stored.GlobalPrivacy)
	}

	if err := r.monetizationPriceErr(5); !isMonetizationDisabled(err) {
		t.Fatalf("setting a price: %v", err)
	}
	if err := r.monetizationPriceErr(0); err != nil {
		t.Fatalf("clearing a price: %v", err)
	}
}
