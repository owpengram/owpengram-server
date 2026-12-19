package domain

import (
	"errors"
	"strconv"
	"testing"
)

func TestValidBotGameShortName(t *testing.T) {
	for name, want := range map[string]bool{
		"abc": true, "Game_2": true, "ab": false, "1game": false, "_game": false,
		"game-x": false, "gämé": false, string(make([]byte, 65)): false,
	} {
		if got := ValidBotGameShortName(name); got != want {
			t.Errorf("ValidBotGameShortName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestApplyGameScore(t *testing.T) {
	cur := GameScore{UserID: 1, Score: 50}
	if _, err := ApplyGameScore(cur, true, SetGameScoreRequest{Score: 50}); !errors.Is(err, ErrGameScoreNotModified) {
		t.Fatalf("equal score err = %v, want not modified", err)
	}
	if _, err := ApplyGameScore(cur, true, SetGameScoreRequest{Score: 40}); !errors.Is(err, ErrGameScoreNotModified) {
		t.Fatalf("lower score err = %v, want not modified", err)
	}
	res, err := ApplyGameScore(cur, true, SetGameScoreRequest{Score: 40, Force: true})
	if err != nil || !res.Changed || res.Previous != 50 || !res.HadPrevious {
		t.Fatalf("forced lower = %+v, %v", res, err)
	}
	res, err = ApplyGameScore(cur, true, SetGameScoreRequest{Score: 50, Force: true})
	if err != nil || res.Changed {
		t.Fatalf("forced equal = %+v, %v; want unchanged", res, err)
	}
	res, err = ApplyGameScore(GameScore{}, false, SetGameScoreRequest{Score: 0})
	if err != nil || !res.Changed || res.HadPrevious {
		t.Fatalf("first zero score = %+v, %v", res, err)
	}
	if _, err := ApplyGameScore(GameScore{}, false, SetGameScoreRequest{Score: -1}); !errors.Is(err, ErrBotGameInvalid) {
		t.Fatalf("negative err = %v", err)
	}
}

func TestGameHighScoresWindow(t *testing.T) {
	var scores []GameScore
	for i := 1; i <= 10; i++ {
		// user i scores 100-i: user 1 is best.
		scores = append(scores, GameScore{UserID: int64(i), Score: 100 - i, Date: 10})
	}
	// A tie broken by the earlier date.
	scores = append(scores, GameScore{UserID: 11, Score: 99, Date: 5})
	ranked := RankGameScores(scores)
	if ranked[0].UserID != 11 || ranked[1].UserID != 1 || ranked[0].Position != 1 {
		t.Fatalf("ranking = %+v", ranked[:2])
	}
	positions := func(rows []GameHighScore) string {
		out := ""
		for _, r := range rows {
			out += strconv.Itoa(r.Position) + ","
		}
		return out
	}
	// user 8 is position 9 of 11: top 3 plus 7..11.
	if got := positions(GameHighScoresAround(ranked, 8)); got != "1,2,3,7,8,9,10,11," {
		t.Fatalf("window around user 8 = %s", got)
	}
	// user 1 (position 2) overlaps the top.
	if got := positions(GameHighScoresAround(ranked, 1)); got != "1,2,3,4," {
		t.Fatalf("window around user 1 = %s", got)
	}
	// unknown user: top only.
	if got := positions(GameHighScoresAround(ranked, 99)); got != "1,2,3," {
		t.Fatalf("window around unknown = %s", got)
	}
	text := GameScoreboardText(ranked, func(id int64) string { return "u" + strconv.FormatInt(id, 10) })
	if text != "1. u11 — 99\n2. u1 — 99\n3. u2 — 98" {
		t.Fatalf("scoreboard = %q", text)
	}
}

func TestValidateGameReplyMarkup(t *testing.T) {
	if err := ValidateGameReplyMarkup(GameReplyMarkup("Lumberjack")); err != nil {
		t.Fatalf("default markup: %v", err)
	}
	urlFirst := &MessageReplyMarkup{Type: MessageReplyMarkupInline, Inline: [][]MarkupButton{{
		{Type: MarkupButtonURL, Text: "site", URL: "https://example.com"},
		{Type: MarkupButtonGame, Text: "Play"},
	}}}
	if err := ValidateGameReplyMarkup(urlFirst); !errors.Is(err, ErrReplyMarkupGameEmpty) {
		t.Fatalf("game second err = %v", err)
	}
	twoGames := &MessageReplyMarkup{Type: MessageReplyMarkupInline, Inline: [][]MarkupButton{
		{{Type: MarkupButtonGame, Text: "Play"}}, {{Type: MarkupButtonGame, Text: "Again"}},
	}}
	if err := ValidateGameReplyMarkup(twoGames); err == nil {
		t.Fatal("two game buttons accepted")
	}
	if err := ValidateGameReplyMarkup(nil); !errors.Is(err, ErrReplyMarkupGameEmpty) {
		t.Fatalf("nil markup err = %v", err)
	}
	withData := &MessageReplyMarkup{Type: MessageReplyMarkupInline, Inline: [][]MarkupButton{{
		{Type: MarkupButtonGame, Text: "Play", Data: []byte("x")},
	}}}
	if err := ValidateReplyMarkup(withData); err == nil {
		t.Fatal("game button with callback data accepted")
	}
	if !ReplyMarkupHasGameButton(urlFirst) || ReplyMarkupHasGameButton(&MessageReplyMarkup{Type: MessageReplyMarkupInline, Inline: [][]MarkupButton{{{Type: MarkupButtonURL, Text: "a", URL: "https://a.example"}}}}) {
		t.Fatal("ReplyMarkupHasGameButton wrong")
	}
}

func TestBotGameValidate(t *testing.T) {
	game := BotGame{BotUserID: 5, ShortName: "chess", Title: "Chess", Photo: &Photo{ID: 1}}
	if err := game.Validate(); err != nil {
		t.Fatalf("valid game: %v", err)
	}
	noPhoto := game
	noPhoto.Photo = nil
	if noPhoto.Validate() == nil {
		t.Fatal("game without photo accepted")
	}
	blank := game
	blank.Title = "  "
	if blank.Validate() == nil {
		t.Fatal("blank title accepted")
	}
	mg := game.MessageGame()
	if mg.ShortName != "chess" || mg.BotUserID != 5 || mg.Photo == game.Photo {
		t.Fatalf("snapshot = %+v (photo must be a copy)", mg)
	}
}
