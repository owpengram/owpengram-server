package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// peer_types and show_in_attach_menu share flags.3: a hidden bot must not
// carry peer types, or the encoded flag shows it in every attachment menu.
func TestAttachMenuBotHiddenHasNoPeerTypes(t *testing.T) {
	r := &Router{}
	out := r.tgAttachMenuBot(context.Background(), domain.BotAttachMenuBot{BotUserID: 1, ShortName: "x", ShowInAttachMenu: false, PeerTypes: []string{"pm"}}, domain.BotAttachMenuState{}, "")
	if out.PeerTypes != nil {
		t.Fatalf("hidden bot has peer types: %v", out.PeerTypes)
	}
	var b bin.Buffer
	if err := out.Encode(&b); err != nil {
		t.Fatal(err)
	}
	var back tg.AttachMenuBot
	if err := back.Decode(&b); err != nil {
		t.Fatal(err)
	}
	if back.ShowInAttachMenu {
		t.Fatal("decoded show_in_attach_menu = true for a hidden bot")
	}
	shown := r.tgAttachMenuBot(context.Background(), domain.BotAttachMenuBot{BotUserID: 1, ShortName: "x", ShowInAttachMenu: true}, domain.BotAttachMenuState{}, "")
	if len(shown.PeerTypes) == 0 {
		t.Fatal("shown bot lost its default peer types")
	}
}
