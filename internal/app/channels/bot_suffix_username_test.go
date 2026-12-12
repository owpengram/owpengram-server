package channels

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// Channel and group usernames may not end in "bot": those are for bots only.
func TestChannelBotSuffixUsernameIsBotsOnly(t *testing.T) {
	ctx := context.Background()
	service := NewService(memory.NewChannelStore())
	created, err := service.CreateMegagroupFromCreateChat(ctx, 1001, domain.CreateChannelRequest{Title: "Group", Date: 10})
	if err != nil {
		t.Fatalf("CreateMegagroupFromCreateChat: %v", err)
	}
	if ok, err := service.CheckUsername(ctx, 1001, created.Channel.ID, "newsbot"); !errors.Is(err, domain.ErrUsernameInvalid) || ok {
		t.Fatalf("CheckUsername(newsbot) = %v, %v; want username invalid", ok, err)
	}
	if _, err := service.UpdateUsername(ctx, 1001, domain.UpdateChannelUsernameRequest{ChannelID: created.Channel.ID, Username: "News_Bot"}); !errors.Is(err, domain.ErrUsernameInvalid) {
		t.Fatalf("UpdateUsername(News_Bot) err = %v, want username invalid", err)
	}
	if _, err := service.UpdateUsername(ctx, 1001, domain.UpdateChannelUsernameRequest{ChannelID: created.Channel.ID, Username: "botanics"}); err != nil {
		t.Fatalf("UpdateUsername(botanics) err = %v, want allowed", err)
	}
}
