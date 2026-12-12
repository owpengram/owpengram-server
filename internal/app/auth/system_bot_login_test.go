package auth

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// @BotFather gets a token secret to sign its Mini App launch data
// (internal/miniapps). That secret must never log the bot in.
func TestBuiltinBotWithSecretCannotLogIn(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	bots := memory.NewBotStore(users)
	if err := bots.UpdateBotTokenSecret(ctx, domain.BotFatherUserID, "builtin-webapp-secret"); err != nil {
		t.Fatal(err)
	}
	svc := NewService(users, memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345", WithBotLogin(bots))
	token := domain.FormatBotToken(domain.BotFatherUserID, "builtin-webapp-secret")
	if _, err := svc.SignInBot(ctx, domain.Authorization{AuthKeyID: [8]byte{7}}, token); !errors.Is(err, domain.ErrBotTokenInvalid) {
		t.Fatalf("@BotFather login with its web app secret: err = %v, want ErrBotTokenInvalid", err)
	}
}
