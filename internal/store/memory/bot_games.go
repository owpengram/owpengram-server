package memory

import (
	"context"
	"sort"
	"strings"
	"sync"

	"telesrv/internal/domain"
)

// wave3-games: in-memory games and game scores, with the postgres semantics
// callers rely on (case-insensitive unique short name per bot, scores per
// game message and user, "must grow unless forced").

type botGameRegistry struct {
	mu     sync.Mutex
	nextID int64
	byID   map[int64]domain.BotGame
	scores map[domain.GameScoreScope]map[int64]domain.GameScore
}

func (r *botGameRegistry) init() {
	if r.byID == nil {
		r.byID = make(map[int64]domain.BotGame)
		r.scores = make(map[domain.GameScoreScope]map[int64]domain.GameScore)
	}
}

func cloneBotGame(g domain.BotGame) domain.BotGame {
	g.Photo = domain.ClonePhotoPtr(g.Photo)
	if g.Document != nil {
		doc := domain.CloneDocument(*g.Document)
		g.Document = &doc
	}
	return g
}

func (r *botGameRegistry) shortNameTakenLocked(botUserID, exceptID int64, shortName string) bool {
	for id, game := range r.byID {
		if id != exceptID && game.BotUserID == botUserID && strings.EqualFold(game.ShortName, shortName) {
			return true
		}
	}
	return false
}

func (s *BotStore) CreateBotGame(_ context.Context, game domain.BotGame) (domain.BotGame, error) {
	if err := game.Validate(); err != nil || game.AccessHash == 0 {
		return domain.BotGame{}, domain.ErrBotGameInvalid
	}
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	r.init()
	if r.shortNameTakenLocked(game.BotUserID, 0, game.ShortName) {
		return domain.BotGame{}, domain.ErrBotGameShortNameOccupied
	}
	count := 0
	for _, existing := range r.byID {
		if existing.BotUserID == game.BotUserID {
			count++
		}
	}
	if count >= domain.MaxBotGamesPerBot {
		return domain.BotGame{}, domain.ErrBotGamesTooMany
	}
	r.nextID++
	game.ID = r.nextID
	if game.UpdatedAt == 0 {
		game.UpdatedAt = game.CreatedAt
	}
	r.byID[game.ID] = cloneBotGame(game)
	return cloneBotGame(game), nil
}

func (s *BotStore) UpdateBotGame(_ context.Context, game domain.BotGame) (domain.BotGame, error) {
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	r.init()
	current, ok := r.byID[game.ID]
	if !ok || current.BotUserID != game.BotUserID {
		return domain.BotGame{}, domain.ErrBotGameNotFound
	}
	current.Title, current.Description = game.Title, game.Description
	current.Photo, current.Document = game.Photo, game.Document
	current.UpdatedAt = game.UpdatedAt
	if err := current.Validate(); err != nil {
		return domain.BotGame{}, err
	}
	r.byID[game.ID] = cloneBotGame(current)
	return cloneBotGame(current), nil
}

func (s *BotStore) DeleteBotGame(_ context.Context, botUserID, gameID int64) error {
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	r.init()
	current, ok := r.byID[gameID]
	if !ok || current.BotUserID != botUserID {
		return domain.ErrBotGameNotFound
	}
	delete(r.byID, gameID)
	return nil
}

func (s *BotStore) ListBotGames(_ context.Context, botUserID int64) ([]domain.BotGame, error) {
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.BotGame
	for _, game := range r.byID {
		if game.BotUserID == botUserID {
			out = append(out, cloneBotGame(game))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *BotStore) BotGameByShortName(_ context.Context, botUserID int64, shortName string) (domain.BotGame, bool, error) {
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, game := range r.byID {
		if game.BotUserID == botUserID && strings.EqualFold(game.ShortName, shortName) {
			return cloneBotGame(game), true, nil
		}
	}
	return domain.BotGame{}, false, nil
}

func (s *BotStore) BotGameByID(_ context.Context, gameID int64) (domain.BotGame, bool, error) {
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	game, ok := r.byID[gameID]
	if !ok {
		return domain.BotGame{}, false, nil
	}
	return cloneBotGame(game), true, nil
}

func (s *BotStore) SetGameScore(_ context.Context, req domain.SetGameScoreRequest) (domain.SetGameScoreResult, error) {
	if !req.Scope.Valid() || req.UserID <= 0 {
		return domain.SetGameScoreResult{}, domain.ErrBotGameInvalid
	}
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	r.init()
	byUser := r.scores[req.Scope]
	current, has := byUser[req.UserID]
	res, err := domain.ApplyGameScore(current, has, req)
	if err != nil {
		return res, err
	}
	if !res.Changed {
		return res, nil
	}
	if byUser == nil {
		byUser = make(map[int64]domain.GameScore)
		r.scores[req.Scope] = byUser
	}
	byUser[req.UserID] = domain.GameScore{UserID: req.UserID, Score: req.Score, Date: req.Date}
	return res, nil
}

func (s *BotStore) GameScores(_ context.Context, scope domain.GameScoreScope) ([]domain.GameScore, error) {
	r := &s.games
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.GameScore, 0, len(r.scores[scope]))
	for _, score := range r.scores[scope] {
		out = append(out, score)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}
