package bots

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// TestCreateBotRefusesReservedUsername: self-service bot creation (BotFather
// /newbot and bots.createBot both go through CreateBot) and
// bots.checkUsername treat a config.ReservedUsernames name as taken, while
// the admin path may still assign it.
func TestCreateBotRefusesReservedUsername(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	bots := memory.NewBotStore(users)
	messages := memory.NewMessageStore(memory.NewDialogStore())
	svc := NewService(users, bots, messages, WithReservedUsernames([]string{"OfficialHelpBot"}))
	owner := newOwner(t, users, "+3001")

	if ok, err := svc.CheckUsername(ctx, owner.ID, "officialhelpbot"); err != nil || ok {
		t.Fatalf("CheckUsername(reserved) = %v, %v; want false, nil", ok, err)
	}
	if _, _, err := svc.CreateBot(ctx, owner.ID, "Help", "@officialhelpbot"); !errors.Is(err, domain.ErrUsernameOccupied) {
		t.Fatalf("CreateBot(reserved) err = %v, want ErrUsernameOccupied", err)
	}
	if ok, err := svc.CheckUsername(ctx, owner.ID, "ordinary_helper_bot"); err != nil || !ok {
		t.Fatalf("CheckUsername(free) = %v, %v; want true, nil", ok, err)
	}
	bot, _, err := svc.AdminCreateBot(ctx, owner.ID, "Help", "OfficialHelpBot")
	if err != nil {
		t.Fatalf("AdminCreateBot(reserved): %v", err)
	}
	if bot.Username != "OfficialHelpBot" {
		t.Fatalf("admin bot username = %q", bot.Username)
	}
}

// TestBotFatherNewBotRefusesReservedUsername drives the /newbot dialog to the
// username step with a reserved name.
func TestBotFatherNewBotRefusesReservedUsername(t *testing.T) {
	users := memory.NewUserStore()
	bots := memory.NewBotStore(users)
	messages := memory.NewMessageStore(memory.NewDialogStore())
	svc := NewService(users, bots, messages, WithReservedUsernames([]string{"officialhelpbot"}))
	owner := newOwner(t, users, "+3002")

	sendToBotFather(t, svc, messages, owner, "/newbot")
	sendToBotFather(t, svc, messages, owner, "Help")
	reply := sendToBotFather(t, svc, messages, owner, "officialhelpbot")
	if reply != "Sorry, this username is already taken. Please try something different." {
		t.Fatalf("/newbot reserved username reply = %q", reply)
	}
}
