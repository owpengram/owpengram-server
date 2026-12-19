package store

import (
	"context"

	"telesrv/internal/domain"
)

// BotGames stores the games bots registered with BotFather and the scores
// of game messages (wave3-games). The bot store implements it.
type BotGames interface {
	// CreateBotGame stores a new game. A short name already used by the bot
	// (case-insensitively) is domain.ErrBotGameShortNameOccupied.
	CreateBotGame(ctx context.Context, game domain.BotGame) (domain.BotGame, error)
	// UpdateBotGame replaces title, description, photo and document of the
	// bot's game game.ID.
	UpdateBotGame(ctx context.Context, game domain.BotGame) (domain.BotGame, error)
	// DeleteBotGame removes the bot's game; messages keep their snapshot.
	DeleteBotGame(ctx context.Context, botUserID, gameID int64) error
	// ListBotGames lists the bot's games, oldest first.
	ListBotGames(ctx context.Context, botUserID int64) ([]domain.BotGame, error)
	// BotGameByShortName resolves a game of the bot by short name,
	// case-insensitively.
	BotGameByShortName(ctx context.Context, botUserID int64, shortName string) (domain.BotGame, bool, error)
	// BotGameByID resolves a game by id (inputGameID).
	BotGameByID(ctx context.Context, gameID int64) (domain.BotGame, bool, error)
	// SetGameScore stores a user's score of one game message. Without
	// req.Force the score must grow (domain.ErrGameScoreNotModified).
	SetGameScore(ctx context.Context, req domain.SetGameScoreRequest) (domain.SetGameScoreResult, error)
	// GameScores lists every score of one game message.
	GameScores(ctx context.Context, scope domain.GameScoreScope) ([]domain.GameScore, error)
}
