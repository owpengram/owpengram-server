package domain

import "testing"

func TestSystemBotOverride(t *testing.T) {
	t.Cleanup(func() {
		systemBotOverridesMu.Lock()
		systemBotOverrides = map[int64]systemBotOverride{}
		systemBotOverridesMu.Unlock()
	})
	SetSystemBotProfile(User{ID: GifBotUserID, FirstName: "Гіфки", Username: "gifs", About: "a", BotInfoVersion: 7})
	SetSystemBotPhoto(GifBotUserID, Photo{ID: 42, DCID: 2})
	got, _ := SystemUserByID(GifBotUserID)
	if got.FirstName != "Гіфки" || got.PhotoID != 42 || got.BotInfoVersion != 7 || got.AccessHash != GifBotAccessHash {
		t.Fatalf("overlay=%+v", got)
	}
	// The compiled handle stays reserved after a rename.
	if u, ok := SystemUserByUsername("gif"); !ok || u.Username != "gifs" {
		t.Fatalf("reserved lookup=%+v ok=%v", u, ok)
	}
	// 777000 is owned by Server identity, not by this overlay.
	SetSystemBotProfile(User{ID: OfficialSystemUserID, FirstName: "x"})
	if u, _ := SystemUserByID(OfficialSystemUserID); u.FirstName == "x" {
		t.Fatal("official account must not be overridden")
	}
	for _, id := range []int64{ChatBotUserID, StickersBotUserID, PremiumBotUserID} {
		if IsSeededSystemBotText(id, "Мій опис") || IsSeededSystemBotText(id, "") {
			t.Fatalf("operator text of %d treated as seeded", id)
		}
	}
	if !IsSeededSystemBotText(ChatBotUserID, ChatBotDescription()) || !IsSeededSystemBotText(StickersBotUserID, StickersBotDescription()) ||
		!IsSeededSystemBotText(PremiumBotUserID, PremiumBotDescription()) ||
		!IsSeededSystemBotText(PremiumBotUserID, "Buy Premium for yourself or gift it to someone else with OwpenGram Stars.") {
		t.Fatal("seeded text not recognised")
	}
}
