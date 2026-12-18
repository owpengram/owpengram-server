package admin

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func TestSetBotInfo(t *testing.T) {
	ctx := context.Background()
	original, _ := domain.SystemUserByID(domain.BotFatherUserID)
	t.Cleanup(func() { domain.SetSystemBotProfile(original) })

	users := &fakeUsersService{users: map[int64]domain.User{
		1001:                   {ID: 1001, FirstName: "Human"},
		domain.BotFatherUserID: {ID: domain.BotFatherUserID, FirstName: "BotFather", Username: "BotMaster", About: "old", Bot: true},
	}}
	bots := &fakeBotService{users: users, description: "keep me"}
	notifier := &fakeUserNotifier{}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), Users: users, Bots: bots, UserNotifier: notifier, Now: fixedNow})
	meta := func(id string, dry bool) CommandMeta {
		return CommandMeta{CommandID: id, Actor: "ops", Reason: "rebrand", DryRun: dry}
	}
	ptr := func(s string) *string { return &s }

	name, about := ptr("  BotMaster "), ptr("")
	if _, err := svc.SetBotInfo(ctx, SetBotInfoRequest{CommandMeta: meta("dry", true), BotUserID: domain.BotFatherUserID, Name: name, About: about}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if bots.infoCalls != 0 {
		t.Fatal("dry run mutated the bot")
	}
	if _, err := svc.SetBotInfo(ctx, SetBotInfoRequest{CommandMeta: meta("run", false), BotUserID: domain.BotFatherUserID, Name: name, About: about}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := users.users[domain.BotFatherUserID]; got.FirstName != "BotMaster" || got.About != "" || bots.description != "keep me" {
		t.Fatalf("stored bot=%+v description=%q", got, bots.description)
	}
	if len(notifier.users) != 1 {
		t.Fatalf("notifications=%v, want one", notifier.users)
	}
	// Paths that synthesise built-in accounts must serve the edited identity.
	if got, _ := domain.SystemUserByID(domain.BotFatherUserID); got.FirstName != "BotMaster" || got.Username != "BotMaster" {
		t.Fatalf("synthesised bot=%+v", got)
	}

	for label, req := range map[string]SetBotInfoRequest{
		"nothing":          {BotUserID: domain.BotFatherUserID},
		"empty name":       {BotUserID: domain.BotFatherUserID, Name: ptr(" ")},
		"long about":       {BotUserID: domain.BotFatherUserID, About: ptr(strings.Repeat("є", domain.MaxBotAboutLen+1))},
		"long description": {BotUserID: domain.BotFatherUserID, Description: ptr(strings.Repeat("є", domain.MaxBotDescriptionLen+1))},
		"not a bot":        {BotUserID: 1001, Name: ptr("x")},
	} {
		req.CommandMeta = meta("bad-"+strings.ReplaceAll(label, " ", "-"), false)
		if _, err := svc.SetBotInfo(ctx, req); err == nil {
			t.Errorf("%s: expected an error", label)
		}
	}
	if bots.infoCalls != 1 {
		t.Fatalf("infoCalls=%d, want 1", bots.infoCalls)
	}
}
