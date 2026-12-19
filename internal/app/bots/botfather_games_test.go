package bots

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func (f *botFatherMenuFixture) sendMedia(t *testing.T, media *domain.MessageMedia) domain.Message {
	t.Helper()
	f.svc.respondAsBotFatherMessage(f.owner.ID, domain.Message{Media: media})
	msgs := f.botMessages(t)
	if len(msgs) == 0 {
		t.Fatal("no reply to media")
	}
	return msgs[len(msgs)-1]
}

func gamePhotoMedia(id int64) *domain.MessageMedia {
	return &domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{ID: id, AccessHash: 1}}
}

func gameGIFMedia(id int64) *domain.MessageMedia {
	return &domain.MessageMedia{Kind: domain.MessageMediaKindDocument, Document: &domain.Document{ID: id, AccessHash: 1, MimeType: "image/gif"}}
}

func TestBotFatherNewGameFlow(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	ctx := context.Background()
	bot := f.bot(t, "Arcade", "arcade_bot")

	if got := f.send(t, "/newgame").Body; !strings.Contains(got, "Choose a bot to create a new game") {
		t.Fatalf("/newgame = %q", got)
	}
	if got := f.send(t, "@arcade_bot").Body; !strings.Contains(got, "title") {
		t.Fatalf("bot choice = %q", got)
	}
	if got := f.send(t, "Lumberjack").Body; !strings.Contains(got, "description") {
		t.Fatalf("title = %q", got)
	}
	if got := f.send(t, "Chop the tree").Body; !strings.Contains(got, "640x360") {
		t.Fatalf("description = %q", got)
	}
	// Text at the photo step is refused; a document is refused too.
	if got := f.send(t, "here").Body; !strings.Contains(got, "upload a photo") {
		t.Fatalf("text at photo step = %q", got)
	}
	if got := f.sendMedia(t, gameGIFMedia(70)).Body; !strings.Contains(got, "upload a photo") {
		t.Fatalf("gif at photo step = %q", got)
	}
	if got := f.sendMedia(t, gamePhotoMedia(71)).Body; !strings.Contains(got, "GIF") {
		t.Fatalf("photo = %q", got)
	}
	if got := f.sendMedia(t, gameGIFMedia(72)).Body; !strings.Contains(got, "short name") {
		t.Fatalf("gif = %q", got)
	}
	if got := f.send(t, "1bad").Body; !strings.Contains(got, "invalid") {
		t.Fatalf("bad short name = %q", got)
	}
	if got := f.send(t, "lumber").Body; !strings.Contains(got, "Done!") || !strings.Contains(got, "game=lumber") {
		t.Fatalf("short name = %q", got)
	}
	game, found, err := f.svc.BotGameByShortName(ctx, bot.ID, "LUMBER")
	if err != nil || !found {
		t.Fatalf("game lookup = %v, %v", found, err)
	}
	if game.Title != "Lumberjack" || game.Description != "Chop the tree" || game.Photo.ID != 71 ||
		game.Document == nil || game.Document.ID != 72 || game.AccessHash == 0 {
		t.Fatalf("stored game = %+v", game)
	}

	// The same short name again is refused (case-insensitively).
	f.send(t, "/newgame")
	f.send(t, "@arcade_bot")
	f.send(t, "Other")
	f.send(t, "/empty")
	f.sendMedia(t, gamePhotoMedia(73))
	if got := f.send(t, "/empty").Body; !strings.Contains(got, "short name") {
		t.Fatalf("skip gif = %q", got)
	}
	if got := f.send(t, "LUMBER").Body; !strings.Contains(got, "already taken") {
		t.Fatalf("duplicate = %q", got)
	}
	if got := f.send(t, "other_game").Body; !strings.Contains(got, "Done!") {
		t.Fatalf("second game = %q", got)
	}
	other, _, _ := f.svc.BotGameByShortName(ctx, bot.ID, "other_game")
	if other.Description != "" || other.Document != nil {
		t.Fatalf("/empty description and GIF = %+v", other)
	}

	if got := f.send(t, "/listgames").Body; !strings.Contains(got, "Choose a bot") {
		t.Fatalf("/listgames = %q", got)
	}
	if got := f.send(t, "@arcade_bot").Body; !strings.Contains(got, "lumber – Lumberjack") || !strings.Contains(got, "other_game") {
		t.Fatalf("list = %q", got)
	}

	// Edit the title, then the GIF away.
	f.send(t, "/editgame")
	reply := f.send(t, "@arcade_bot")
	if reply.ReplyMarkup == nil || len(reply.ReplyMarkup.Keyboard) != 2 {
		t.Fatalf("game choice keyboard = %+v", reply.ReplyMarkup)
	}
	if got := f.send(t, "lumber").Body; !strings.Contains(got, "Select what") {
		t.Fatalf("choose game = %q", got)
	}
	f.send(t, "Edit title")
	if got := f.send(t, "Lumberjack 2").Body; !strings.Contains(got, "Success") {
		t.Fatalf("edit title = %q", got)
	}
	f.send(t, "/editgame")
	f.send(t, "@arcade_bot")
	f.send(t, "lumber")
	f.send(t, "Edit GIF")
	if got := f.send(t, "/empty").Body; !strings.Contains(got, "Success") {
		t.Fatalf("remove gif = %q", got)
	}
	f.send(t, "/editgame")
	f.send(t, "@arcade_bot")
	f.send(t, "lumber")
	f.send(t, "Edit photo")
	if got := f.sendMedia(t, gamePhotoMedia(80)).Body; !strings.Contains(got, "Success") {
		t.Fatalf("edit photo = %q", got)
	}
	game, _, _ = f.svc.BotGameByShortName(ctx, bot.ID, "lumber")
	if game.Title != "Lumberjack 2" || game.Document != nil || game.Photo.ID != 80 {
		t.Fatalf("edited game = %+v", game)
	}

	// Delete needs the confirmation phrase.
	f.send(t, "/deletegame")
	f.send(t, "@arcade_bot")
	if got := f.send(t, "lumber").Body; !strings.Contains(got, "Are you sure") {
		t.Fatalf("delete choice = %q", got)
	}
	if got := f.send(t, "yes").Body; !strings.Contains(got, "Are you sure") {
		t.Fatalf("wrong confirmation = %q", got)
	}
	if got := f.send(t, gameDeleteConfirm).Body; !strings.Contains(got, "gone") {
		t.Fatalf("delete = %q", got)
	}
	if _, found, _ := f.svc.BotGameByShortName(ctx, bot.ID, "lumber"); found {
		t.Fatal("game still exists after delete")
	}
}

func TestBotFatherGamesOnlyForOwnBots(t *testing.T) {
	f := newBotFatherMenuFixture(t)
	f.bot(t, "Arcade", "arcade_bot")
	stranger := newOwner(t, f.users, "+3199")
	makeBot(t, f.svc, stranger, "Theirs", "theirs_bot")

	f.send(t, "/newgame")
	if got := f.send(t, "@theirs_bot").Body; strings.Contains(got, "title") {
		t.Fatalf("foreign bot accepted: %q", got)
	}
	// A photo outside a game step is not taken by the game flow.
	f.send(t, "/cancel")
	f.svc.respondAsBotFatherMessage(f.owner.ID, domain.Message{Media: gamePhotoMedia(5)})
	if got := f.send(t, "/help").Body; !strings.Contains(got, "/newgame - create a new game") {
		t.Fatalf("help lacks games: %q", got)
	}
}
