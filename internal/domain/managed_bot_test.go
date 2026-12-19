package domain

import "testing"

// wave5-managed

func TestManagedBotAccess(t *testing.T) {
	p := BotProfile{BotUserID: 10, OwnerUserID: 1, Managed: ManagedBotSettings{ManagerBotID: 20}}
	if !p.ManagedBy(20) || p.ManagedBy(21) || p.ManagedBy(0) {
		t.Fatal("ManagedBy")
	}
	if !p.AllowsAccess(99) {
		t.Fatal("an open bot refused a user")
	}
	p.Managed.AccessRestricted, p.Managed.AccessUserIDs = true, []int64{5}
	for id, want := range map[int64]bool{1: true, 5: true, 10: true, 20: true, 99: false} {
		if got := p.AllowsAccess(id); got != want {
			t.Fatalf("AllowsAccess(%d) = %v, want %v", id, got, want)
		}
	}
	clone := p.Managed.Clone()
	clone.AccessUserIDs[0] = 6
	if p.Managed.AccessUserIDs[0] != 5 {
		t.Fatal("Clone shares the access list")
	}
}

func TestNormalizeManagedBotAccessUsers(t *testing.T) {
	got, ok := NormalizeManagedBotAccessUsers(1, []int64{1, 2, 2, 0, 3})
	if !ok || len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("normalize = %v %v", got, ok)
	}
	ids := []int64{1}
	for i := int64(2); i <= 12; i++ {
		ids = append(ids, i)
	}
	if _, ok := NormalizeManagedBotAccessUsers(1, ids); ok {
		t.Fatal("11 users besides the owner were accepted")
	}
	if _, ok := NormalizeManagedBotAccessUsers(1, ids[:11]); !ok {
		t.Fatal("10 users besides the owner were refused")
	}
}

func TestCreateBotRequestButtonValidation(t *testing.T) {
	button := func(edit func(*MarkupButton)) MessageReplyMarkup {
		b := MarkupButton{Type: MarkupButtonRequestPeer, Text: "Create", ButtonID: 1, MaxQuantity: 1,
			RequestPeerType: RequestPeerTypeCreateBot, RequestPeerFilter: &BotRequestPeerFilter{BotManaged: true, SuggestedUsername: "shop_bot"}}
		edit(&b)
		return MessageReplyMarkup{Type: MessageReplyMarkupKeyboard, Keyboard: [][]MarkupButton{{b}}}
	}
	ok := button(func(*MarkupButton) {})
	if err := ValidateReplyMarkup(&ok); err != nil {
		t.Fatalf("valid create_bot button: %v", err)
	}
	for name, edit := range map[string]func(*MarkupButton){
		"no id":        func(b *MarkupButton) { b.ButtonID = 0 },
		"two bots":     func(b *MarkupButton) { b.MaxQuantity = 2 },
		"name request": func(b *MarkupButton) { b.NameRequested = true },
		"chat filter":  func(b *MarkupButton) { b.RequestPeerFilter.ChatIsCreated = true },
		"long username": func(b *MarkupButton) {
			b.RequestPeerFilter.SuggestedUsername = "a123456789012345678901234567890123_bot"
		},
	} {
		m := button(edit)
		if err := ValidateReplyMarkup(&m); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
