package users

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// Usernames ending in "bot" are for bots only: accounts may neither check nor
// claim one, not even through the admin path, while an account that already
// holds one keeps it and a bot account may take one.
func TestServiceBotSuffixUsernameIsBotsOnly(t *testing.T) {
	ctx := context.Background()
	store := memory.NewUserStore()
	person, err := store.Create(ctx, domain.User{AccessHash: 1, Phone: "15550000021", FirstName: "Person"})
	if err != nil {
		t.Fatalf("create person: %v", err)
	}
	holder, err := store.Create(ctx, domain.User{AccessHash: 2, Phone: "15550000022", FirstName: "Holder", Username: "oldnamebot"})
	if err != nil {
		t.Fatalf("create holder: %v", err)
	}
	bot, err := store.Create(ctx, domain.User{AccessHash: 3, FirstName: "Bot", Bot: true})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	svc := NewService(store)

	for _, name := range []string{"weatherbot", "Weather_Bot", "@coolBOT"} {
		if ok, err := svc.CheckUsername(ctx, person.ID, name); !errors.Is(err, domain.ErrUsernameInvalid) || ok {
			t.Fatalf("CheckUsername(%q) = %v, %v; want username invalid", name, ok, err)
		}
		if _, err := svc.UpdateUsername(ctx, person.ID, name); !errors.Is(err, domain.ErrUsernameInvalid) {
			t.Fatalf("UpdateUsername(%q) err = %v, want username invalid", name, err)
		}
		if _, err := svc.AdminUpdateUsername(ctx, person.ID, name); !errors.Is(err, domain.ErrUsernameInvalid) {
			t.Fatalf("AdminUpdateUsername(%q) err = %v, want username invalid", name, err)
		}
	}
	if u, err := svc.UpdateUsername(ctx, person.ID, "botanist"); err != nil || u.Username != "botanist" {
		t.Fatalf("UpdateUsername(botanist) = %+v, %v; want allowed (bot only as a suffix)", u, err)
	}
	if u, err := svc.UpdateUsername(ctx, holder.ID, "oldnamebot"); err != nil || u.Username != "oldnamebot" {
		t.Fatalf("re-submit held bot-suffix name = %+v, %v; want no-op", u, err)
	}
	if u, err := svc.AdminUpdateUsername(ctx, bot.ID, "helperbot"); err != nil || u.Username != "helperbot" {
		t.Fatalf("AdminUpdateUsername(bot, helperbot) = %+v, %v; want allowed", u, err)
	}
}
