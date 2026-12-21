package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"
)

func TestInviteDownloadURL(t *testing.T) {
	for _, tc := range []struct {
		site, download, want string
	}{
		{"", "", "https://owpengram.org/#download"},
		{"", "https://owpengram.org", "https://owpengram.org/#download"},
		{"https://owpengram.org", "https://other.example", "https://owpengram.org/#download"},
		{"https://acme.example/", "", "https://acme.example/#download"},
		{"", "https://acme.example/get", "https://acme.example/get"},
		{"", "https://acme.example/#apps", "https://acme.example/#apps"},
		{"not a url", "ftp://x", "https://owpengram.org/#download"},
	} {
		if got := inviteDownloadURL(tc.site, tc.download); got != tc.want {
			t.Errorf("inviteDownloadURL(%q, %q) = %q, want %q", tc.site, tc.download, got, tc.want)
		}
	}
}

// TestHelpGetInviteTextIsADownloadLink: the Android app stores the answer
// as the link of its SMS invite ("... Download it here: %1$s").
func TestHelpGetInviteTextIsADownloadLink(t *testing.T) {
	r := New(Config{PublicDownloadURL: "https://owpengram.org"}, Deps{Auth: &captureAuthService{}}, zaptest.NewLogger(t), clock.System)
	ctx := WithUserID(context.Background(), 42)
	result, method := dispatchExactLayerRPCTest(t, r, ctx, tlprofile.Profile228, &tg.HelpGetInviteTextRequest{})
	if method != "help.getInviteText" {
		t.Fatalf("method = %q", method)
	}
	text, ok := dispatchCanonicalValue(result).(*tg.HelpInviteText)
	if !ok {
		t.Fatalf("result = %#v (%T)", dispatchCanonicalValue(result), result)
	}
	if text.Message != "https://owpengram.org/#download" {
		t.Fatalf("invite text = %q, want the download URL", text.Message)
	}
}
