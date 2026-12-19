package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// wave3-games: bot_games and bot_game_scores (migration 20261223110000).

const botGameColumns = `id, access_hash, bot_user_id, short_name, title, description, photo, document, created_at, updated_at`

func scanBotGame(row interface{ Scan(dest ...any) error }) (domain.BotGame, error) {
	var (
		game          domain.BotGame
		photo, docRaw []byte
	)
	if err := row.Scan(&game.ID, &game.AccessHash, &game.BotUserID, &game.ShortName, &game.Title,
		&game.Description, &photo, &docRaw, &game.CreatedAt, &game.UpdatedAt); err != nil {
		return domain.BotGame{}, err
	}
	if len(photo) > 0 {
		var p domain.Photo
		if err := json.Unmarshal(photo, &p); err != nil {
			return domain.BotGame{}, fmt.Errorf("decode bot game photo: %w", err)
		}
		game.Photo = &p
	}
	if len(docRaw) > 0 {
		var d domain.Document
		if err := json.Unmarshal(docRaw, &d); err != nil {
			return domain.BotGame{}, fmt.Errorf("decode bot game document: %w", err)
		}
		game.Document = &d
	}
	return game, nil
}

func encodeBotGameFiles(game domain.BotGame) ([]byte, []byte, error) {
	photo, err := json.Marshal(game.Photo)
	if err != nil {
		return nil, nil, fmt.Errorf("encode bot game photo: %w", err)
	}
	var doc []byte
	if game.Document != nil {
		if doc, err = json.Marshal(game.Document); err != nil {
			return nil, nil, fmt.Errorf("encode bot game document: %w", err)
		}
	}
	return photo, doc, nil
}

func (s *BotStore) CreateBotGame(ctx context.Context, game domain.BotGame) (domain.BotGame, error) {
	if err := game.Validate(); err != nil || game.AccessHash == 0 {
		return domain.BotGame{}, domain.ErrBotGameInvalid
	}
	photo, doc, err := encodeBotGameFiles(game)
	if err != nil {
		return domain.BotGame{}, err
	}
	if game.UpdatedAt == 0 {
		game.UpdatedAt = game.CreatedAt
	}
	// The count and the insert are one statement, so two concurrent
	// /newgame flows cannot both pass the limit check.
	row := s.db.QueryRow(ctx, `
INSERT INTO bot_games (access_hash, bot_user_id, short_name, title, description, photo, document, created_at, updated_at)
SELECT $1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8, $9
WHERE (SELECT count(*) FROM bot_games WHERE bot_user_id = $2) < $10
RETURNING `+botGameColumns,
		game.AccessHash, game.BotUserID, game.ShortName, game.Title, game.Description, photo, doc,
		game.CreatedAt, game.UpdatedAt, domain.MaxBotGamesPerBot)
	stored, err := scanBotGame(row)
	switch {
	case err == nil:
		return stored, nil
	case errors.Is(err, pgx.ErrNoRows):
		return domain.BotGame{}, domain.ErrBotGamesTooMany
	case isUniqueViolation(err):
		return domain.BotGame{}, domain.ErrBotGameShortNameOccupied
	default:
		return domain.BotGame{}, fmt.Errorf("create bot game: %w", err)
	}
}

func (s *BotStore) UpdateBotGame(ctx context.Context, game domain.BotGame) (domain.BotGame, error) {
	if game.ID <= 0 || game.BotUserID <= 0 {
		return domain.BotGame{}, domain.ErrBotGameNotFound
	}
	current, found, err := s.BotGameByID(ctx, game.ID)
	if err != nil {
		return domain.BotGame{}, err
	}
	if !found || current.BotUserID != game.BotUserID {
		return domain.BotGame{}, domain.ErrBotGameNotFound
	}
	current.Title, current.Description = game.Title, game.Description
	current.Photo, current.Document = game.Photo, game.Document
	current.UpdatedAt = game.UpdatedAt
	if err := current.Validate(); err != nil {
		return domain.BotGame{}, err
	}
	photo, doc, err := encodeBotGameFiles(current)
	if err != nil {
		return domain.BotGame{}, err
	}
	row := s.db.QueryRow(ctx, `
UPDATE bot_games SET title = $3, description = $4, photo = $5::jsonb, document = $6::jsonb, updated_at = $7
WHERE id = $1 AND bot_user_id = $2
RETURNING `+botGameColumns,
		current.ID, current.BotUserID, current.Title, current.Description, photo, doc, current.UpdatedAt)
	stored, err := scanBotGame(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BotGame{}, domain.ErrBotGameNotFound
	}
	if err != nil {
		return domain.BotGame{}, fmt.Errorf("update bot game: %w", err)
	}
	return stored, nil
}

func (s *BotStore) DeleteBotGame(ctx context.Context, botUserID, gameID int64) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM bot_games WHERE id = $1 AND bot_user_id = $2`, gameID, botUserID)
	if err != nil {
		return fmt.Errorf("delete bot game: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrBotGameNotFound
	}
	return nil
}

func (s *BotStore) ListBotGames(ctx context.Context, botUserID int64) ([]domain.BotGame, error) {
	rows, err := s.db.Query(ctx, `SELECT `+botGameColumns+` FROM bot_games WHERE bot_user_id = $1 ORDER BY id`, botUserID)
	if err != nil {
		return nil, fmt.Errorf("list bot games: %w", err)
	}
	defer rows.Close()
	var out []domain.BotGame
	for rows.Next() {
		game, err := scanBotGame(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, game)
	}
	return out, rows.Err()
}

func (s *BotStore) BotGameByShortName(ctx context.Context, botUserID int64, shortName string) (domain.BotGame, bool, error) {
	if botUserID <= 0 || shortName == "" {
		return domain.BotGame{}, false, nil
	}
	game, err := scanBotGame(s.db.QueryRow(ctx, `SELECT `+botGameColumns+`
FROM bot_games WHERE bot_user_id = $1 AND lower(short_name) = lower($2)`, botUserID, shortName))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BotGame{}, false, nil
	}
	if err != nil {
		return domain.BotGame{}, false, fmt.Errorf("get bot game by short name: %w", err)
	}
	return game, true, nil
}

func (s *BotStore) BotGameByID(ctx context.Context, gameID int64) (domain.BotGame, bool, error) {
	if gameID <= 0 {
		return domain.BotGame{}, false, nil
	}
	game, err := scanBotGame(s.db.QueryRow(ctx, `SELECT `+botGameColumns+` FROM bot_games WHERE id = $1`, gameID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BotGame{}, false, nil
	}
	if err != nil {
		return domain.BotGame{}, false, fmt.Errorf("get bot game: %w", err)
	}
	return game, true, nil
}

// SetGameScore reads and writes the score under a row lock, so two
// concurrent setGameScore calls for one user serialize: the second sees the
// first one's score and "must grow" holds.
func (s *BotStore) SetGameScore(ctx context.Context, req domain.SetGameScoreRequest) (domain.SetGameScoreResult, error) {
	if !req.Scope.Valid() || req.UserID <= 0 {
		return domain.SetGameScoreResult{}, domain.ErrBotGameInvalid
	}
	if _, err := domain.ApplyGameScore(domain.GameScore{}, false, req); err != nil {
		return domain.SetGameScoreResult{}, err
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.SetGameScoreResult{}, fmt.Errorf("set game score: db does not support transactions")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.SetGameScoreResult{}, fmt.Errorf("set game score: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scope := req.Scope
	key := []any{scope.BotUserID, scope.Kind, scope.ScopeID, scope.MessageID, req.UserID}
	// A first score is inserted directly; when a concurrent call inserted it
	// first, the row is locked and compared below like any existing score.
	tag, err := tx.Exec(ctx, `
INSERT INTO bot_game_scores (bot_user_id, scope_kind, scope_id, message_id, user_id, score, date)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT DO NOTHING`, append(key, req.Score, req.Date)...)
	if err != nil {
		return domain.SetGameScoreResult{}, fmt.Errorf("insert game score: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return domain.SetGameScoreResult{}, fmt.Errorf("set game score: commit: %w", err)
		}
		return domain.SetGameScoreResult{Changed: true}, nil
	}
	var current domain.GameScore
	if err := tx.QueryRow(ctx, `
SELECT score, date FROM bot_game_scores
WHERE bot_user_id = $1 AND scope_kind = $2 AND scope_id = $3 AND message_id = $4 AND user_id = $5
FOR UPDATE`, key...).Scan(&current.Score, &current.Date); err != nil {
		return domain.SetGameScoreResult{}, fmt.Errorf("lock game score: %w", err)
	}
	current.UserID = req.UserID
	res, err := domain.ApplyGameScore(current, true, req)
	if err != nil {
		return res, err
	}
	if res.Changed {
		if _, err := tx.Exec(ctx, `
UPDATE bot_game_scores SET score = $6, date = $7
WHERE bot_user_id = $1 AND scope_kind = $2 AND scope_id = $3 AND message_id = $4 AND user_id = $5`,
			append(key, req.Score, req.Date)...); err != nil {
			return domain.SetGameScoreResult{}, fmt.Errorf("update game score: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.SetGameScoreResult{}, fmt.Errorf("set game score: commit: %w", err)
	}
	return res, nil
}

func (s *BotStore) GameScores(ctx context.Context, scope domain.GameScoreScope) ([]domain.GameScore, error) {
	if !scope.Valid() {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
SELECT user_id, score, date FROM bot_game_scores
WHERE bot_user_id = $1 AND scope_kind = $2 AND scope_id = $3 AND message_id = $4
ORDER BY user_id`, scope.BotUserID, scope.Kind, scope.ScopeID, scope.MessageID)
	if err != nil {
		return nil, fmt.Errorf("list game scores: %w", err)
	}
	defer rows.Close()
	var out []domain.GameScore
	for rows.Next() {
		var score domain.GameScore
		if err := rows.Scan(&score.UserID, &score.Score, &score.Date); err != nil {
			return nil, err
		}
		out = append(out, score)
	}
	return out, rows.Err()
}
