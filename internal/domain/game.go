package domain

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// wave3-games: HTML5 games of bots (Telegram "Bot games").
//
// A bot owner registers a game with BotFather (/newgame): a short name that
// is unique per bot, a title, a description, a 640x360 photo and an optional
// demo animation. The game is sent as messageMediaGame together with an inline
// keyboard whose first button is the "Play" (callback_game) button. Pressing
// it gives the bot a callback query that carries the game short name; the bot
// answers with the URL of the game. Scores are stored per game message and
// per user.

const (
	// MessageMediaKindGame maps messageMediaGame.
	MessageMediaKindGame MessageMediaKind = "game"
	// MarkupButtonGame is keyboardButtonGame / Bot API callback_game. It is
	// valid only on a game message, as the first button of the first row.
	MarkupButtonGame MarkupButtonType = "game"
	// MessageServiceActionGameScore maps messageActionGameScore in a private
	// chat: "<user> scored N in <game>", a reply to the game message.
	MessageServiceActionGameScore MessageServiceActionKind = "game_score"
	// ChannelActionGameScore is the same service message in a supergroup.
	ChannelActionGameScore ChannelMessageActionType = "game_score"
)

const (
	// BotGameMinShortName and BotGameMaxShortName bound a game short name.
	BotGameMinShortName = 3
	BotGameMaxShortName = 64
	// BotGameMaxTitle and BotGameMaxDescription bound the game texts.
	BotGameMaxTitle       = 64
	BotGameMaxDescription = 255
	// MaxBotGamesPerBot caps the games one bot may register.
	MaxBotGamesPerBot = 200
	// GameHighScoreNeighbours is how many neighbours on each side
	// getGameHighScores returns around the requested user, and
	// GameHighScoreTop how many top scores it adds when they are missing.
	GameHighScoreNeighbours = 2
	GameHighScoreTop        = 3
	// GameScoreboardLines is how many lines the scoreboard text of an edited
	// game message has.
	GameScoreboardLines = 3
	// MaxGameScore bounds a score to the positive int32 range of the wire type.
	MaxGameScore = 1<<31 - 1
)

var (
	ErrBotGameNotFound          = errors.New("bot game not found")
	ErrBotGameInvalid           = errors.New("bot game invalid")
	ErrBotGameShortNameOccupied = errors.New("bot game short name occupied")
	ErrBotGamesTooMany          = errors.New("bot games too many")
	// ErrGameScoreNotModified is BOT_SCORE_NOT_MODIFIED: the new score is not
	// greater than the stored one and force was not set.
	ErrGameScoreNotModified = errors.New("bot score not modified")
)

// BotGame is a game a bot registered with BotFather.
type BotGame struct {
	ID          int64
	AccessHash  int64
	BotUserID   int64
	ShortName   string
	Title       string
	Description string
	Photo       *Photo
	// Document is the optional demo animation (GIF or MP4).
	Document  *Document
	CreatedAt int
	UpdatedAt int
}

// Validate checks the stored shape of a game.
func (g BotGame) Validate() error {
	if g.BotUserID <= 0 || !ValidBotGameShortName(g.ShortName) {
		return ErrBotGameInvalid
	}
	title := strings.TrimSpace(g.Title)
	if title == "" || utf8.RuneCountInString(g.Title) > BotGameMaxTitle {
		return ErrBotGameInvalid
	}
	if utf8.RuneCountInString(g.Description) > BotGameMaxDescription {
		return ErrBotGameInvalid
	}
	if g.Photo == nil || g.Photo.ID == 0 {
		return ErrBotGameInvalid
	}
	return nil
}

// MessageGame is the snapshot of the game carried by the message.
func (g BotGame) MessageGame() *MessageGame {
	out := &MessageGame{
		ID: g.ID, AccessHash: g.AccessHash, BotUserID: g.BotUserID,
		ShortName: g.ShortName, Title: g.Title, Description: g.Description,
		Photo: ClonePhotoPtr(g.Photo),
	}
	if g.Document != nil {
		doc := CloneDocument(*g.Document)
		out.Document = &doc
	}
	return out
}

// ValidBotGameShortName reports whether name is a valid game short name:
// 3-64 Latin letters, digits and underscores, starting with a letter.
func ValidBotGameShortName(name string) bool {
	if len(name) < BotGameMinShortName || len(name) > BotGameMaxShortName {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '_'):
		default:
			return false
		}
	}
	return true
}

// MessageGame is messageMediaGame.game: the game as it was when the message
// was sent. BotUserID is the bot the game belongs to.
type MessageGame struct {
	ID          int64     `json:"id"`
	AccessHash  int64     `json:"access_hash"`
	BotUserID   int64     `json:"bot_user_id"`
	ShortName   string    `json:"short_name"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Photo       *Photo    `json:"photo,omitempty"`
	Document    *Document `json:"document,omitempty"`
}

// MessageGameScoreAction is messageActionGameScore.
type MessageGameScoreAction struct {
	GameID int64 `json:"game_id"`
	Score  int   `json:"score"`
}

// IsGame reports whether m is a game.
func (m *MessageMedia) IsGame() bool {
	return m != nil && m.Kind == MessageMediaKindGame && m.Game != nil && m.Game.ShortName != ""
}

// GameReplyMarkup is the default keyboard of a game message: one
// "Play <title>" button, as Telegram adds it when the bot sends none.
func GameReplyMarkup(title string) *MessageReplyMarkup {
	text := "Play " + strings.TrimSpace(title)
	if utf8.RuneCountInString(text) > MaxMarkupButtonTextLen {
		text = string([]rune(text)[:MaxMarkupButtonTextLen])
	}
	return &MessageReplyMarkup{
		Type:   MessageReplyMarkupInline,
		Inline: [][]MarkupButton{{{Type: MarkupButtonGame, Text: text}}},
	}
}

// ErrReplyMarkupGameEmpty is REPLY_MARKUP_GAME_EMPTY: a game message keyboard
// must start with the game button.
var ErrReplyMarkupGameEmpty = errors.New("reply markup game empty")

// ValidateGameReplyMarkup checks the keyboard of a game message: an inline
// keyboard whose first button is the only game button.
func ValidateGameReplyMarkup(m *MessageReplyMarkup) error {
	if m == nil || m.Kind() != MessageReplyMarkupInline || m.IsZero() {
		return ErrReplyMarkupGameEmpty
	}
	first := true
	for _, row := range m.Inline {
		for _, button := range row {
			if first {
				if button.Type != MarkupButtonGame {
					return ErrReplyMarkupGameEmpty
				}
				first = false
				continue
			}
			if button.Type == MarkupButtonGame {
				return ErrButtonTypeInvalid
			}
		}
	}
	return ValidateReplyMarkup(m)
}

// ReplyMarkupHasGameButton reports whether m has a game button.
func ReplyMarkupHasGameButton(m *MessageReplyMarkup) bool {
	if m == nil || m.Kind() != MessageReplyMarkupInline {
		return false
	}
	for _, row := range m.Inline {
		for _, button := range row {
			if button.Type == MarkupButtonGame {
				return true
			}
		}
	}
	return false
}

// GameScoreScope identifies the game message a score belongs to. A private
// message is identified by its shared body id (both boxes of the chat have
// the same UID), a supergroup message by the channel and the message id.
type GameScoreScope struct {
	BotUserID int64
	// Kind is GameScoreScopePrivate or GameScoreScopeChannel.
	Kind      string
	ScopeID   int64
	MessageID int
}

const (
	GameScoreScopePrivate = "p"
	GameScoreScopeChannel = "c"
)

// PrivateGameScoreScope is the scope of a private game message.
func PrivateGameScoreScope(botUserID, uid int64) GameScoreScope {
	return GameScoreScope{BotUserID: botUserID, Kind: GameScoreScopePrivate, ScopeID: uid}
}

// ChannelGameScoreScope is the scope of a supergroup game message.
func ChannelGameScoreScope(botUserID, channelID int64, messageID int) GameScoreScope {
	return GameScoreScope{BotUserID: botUserID, Kind: GameScoreScopeChannel, ScopeID: channelID, MessageID: messageID}
}

// Valid reports whether the scope names one message.
func (s GameScoreScope) Valid() bool {
	if s.BotUserID <= 0 || s.ScopeID == 0 {
		return false
	}
	switch s.Kind {
	case GameScoreScopePrivate:
		return s.MessageID == 0
	case GameScoreScopeChannel:
		return s.ScopeID > 0 && s.MessageID > 0
	default:
		return false
	}
}

func (s GameScoreScope) String() string {
	return fmt.Sprintf("%d:%s:%d:%d", s.BotUserID, s.Kind, s.ScopeID, s.MessageID)
}

// GameScore is one stored score.
type GameScore struct {
	UserID int64
	Score  int
	Date   int
}

// SetGameScoreRequest is setGameScore for one user of one game message.
type SetGameScoreRequest struct {
	Scope  GameScoreScope
	UserID int64
	Score  int
	Force  bool
	Date   int
}

// SetGameScoreResult reports what setGameScore changed.
type SetGameScoreResult struct {
	// Previous is the score before the call; HadPrevious is false when the
	// user had none.
	Previous    int
	HadPrevious bool
	// Changed is false when the stored score already equals the new one.
	Changed bool
}

// ApplyGameScore decides setGameScore for a stored score: without force the
// score must grow, with force anything goes (also a lower score).
func ApplyGameScore(current GameScore, hasCurrent bool, req SetGameScoreRequest) (SetGameScoreResult, error) {
	if req.Score < 0 || req.Score > MaxGameScore {
		return SetGameScoreResult{}, ErrBotGameInvalid
	}
	res := SetGameScoreResult{Previous: current.Score, HadPrevious: hasCurrent}
	if hasCurrent && !req.Force && req.Score <= current.Score {
		return res, ErrGameScoreNotModified
	}
	res.Changed = !hasCurrent || current.Score != req.Score
	return res, nil
}

// GameHighScore is one row of a high score table.
type GameHighScore struct {
	Position int
	UserID   int64
	Score    int
}

// RankGameScores sorts scores best first (a higher score, then the earlier
// one, then the lower user id) and numbers them from 1.
func RankGameScores(scores []GameScore) []GameHighScore {
	sorted := append([]GameScore(nil), scores...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Score != sorted[j].Score {
			return sorted[i].Score > sorted[j].Score
		}
		if sorted[i].Date != sorted[j].Date {
			return sorted[i].Date < sorted[j].Date
		}
		return sorted[i].UserID < sorted[j].UserID
	})
	out := make([]GameHighScore, 0, len(sorted))
	for i, score := range sorted {
		out = append(out, GameHighScore{Position: i + 1, UserID: score.UserID, Score: score.Score})
	}
	return out
}

// GameHighScoresAround is the getGameHighScores window: the user and up to
// GameHighScoreNeighbours neighbours on each side, plus the top
// GameHighScoreTop when they are not already in it. A user without a score
// gets the top only.
func GameHighScoresAround(ranked []GameHighScore, userID int64) []GameHighScore {
	index := -1
	for i, row := range ranked {
		if row.UserID == userID {
			index = i
			break
		}
	}
	include := make(map[int]bool, GameHighScoreTop+2*GameHighScoreNeighbours+1)
	for i := 0; i < GameHighScoreTop && i < len(ranked); i++ {
		include[i] = true
	}
	if index >= 0 {
		for i := index - GameHighScoreNeighbours; i <= index+GameHighScoreNeighbours; i++ {
			if i >= 0 && i < len(ranked) {
				include[i] = true
			}
		}
	}
	out := make([]GameHighScore, 0, len(include))
	for i, row := range ranked {
		if include[i] {
			out = append(out, row)
		}
	}
	return out
}

// GameScoreboardText is the text of a game message edited by setGameScore:
// the best scores, one per line ("1. Alice — 120").
func GameScoreboardText(ranked []GameHighScore, name func(userID int64) string) string {
	var b strings.Builder
	for i, row := range ranked {
		if i >= GameScoreboardLines {
			break
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d. %s — %d", row.Position, name(row.UserID), row.Score)
	}
	return b.String()
}
