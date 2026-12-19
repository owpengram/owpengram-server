package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
)

func (r *Router) onMessagesGetEmojiGameInfo(ctx context.Context) (tg.MessagesEmojiGameInfoClass, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	return &tg.MessagesEmojiGameUnavailable{}, nil
}

// wave3-games: score methods of bot games (core in games.go).

func (r *Router) onMessagesGetGameHighScores(ctx context.Context, req *tg.MessagesGetGameHighScoresRequest) (*tg.MessagesHighScores, error) {
	botID, err := r.callerBotID(ctx)
	if err != nil {
		return nil, err
	}
	if req.ID <= 0 {
		return nil, messageIDInvalidErr()
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, botID, req.Peer)
	if err != nil {
		return nil, err
	}
	userID, err := r.gameInputUserID(ctx, botID, req.UserID)
	if err != nil {
		return nil, err
	}
	target, err := r.resolveGameScoreTarget(ctx, botID, peer, req.ID)
	if err != nil {
		return nil, err
	}
	rows, err := r.gameHighScores(ctx, target, userID)
	if err != nil {
		return nil, err
	}
	return r.tgHighScores(ctx, botID, rows), nil
}

func (r *Router) onMessagesGetInlineGameHighScores(ctx context.Context, req *tg.MessagesGetInlineGameHighScoresRequest) (*tg.MessagesHighScores, error) {
	botID, err := r.callerBotID(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateInputBotInlineMessageID(req.ID); err != nil {
		return nil, err
	}
	userID, err := r.gameInputUserID(ctx, botID, req.UserID)
	if err != nil {
		return nil, err
	}
	target, err := r.resolveInlineGameScoreTarget(ctx, botID, req.ID)
	if err != nil {
		return nil, err
	}
	rows, err := r.gameHighScores(ctx, target, userID)
	if err != nil {
		return nil, err
	}
	return r.tgHighScores(ctx, botID, rows), nil
}

func (r *Router) onMessagesSetGameScore(ctx context.Context, req *tg.MessagesSetGameScoreRequest) (tg.UpdatesClass, error) {
	botID, err := r.callerBotID(ctx)
	if err != nil {
		return nil, err
	}
	if req.ID <= 0 {
		return nil, messageIDInvalidErr()
	}
	if req.Score < 0 {
		return nil, scoreInvalidErr()
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, botID, req.Peer)
	if err != nil {
		return nil, err
	}
	userID, err := r.gameInputUserID(ctx, botID, req.UserID)
	if err != nil {
		return nil, err
	}
	target, err := r.resolveGameScoreTarget(ctx, botID, peer, req.ID)
	if err != nil {
		return nil, err
	}
	if _, err := r.setGameScore(ctx, target, userID, req.Score, req.Force, req.EditMessage); err != nil {
		return nil, err
	}
	// The edit reaches the bot's sessions as a normal edit update.
	return tgEmptyUpdates(int(r.clock.Now().Unix())), nil
}

func (r *Router) onMessagesSetInlineGameScore(ctx context.Context, req *tg.MessagesSetInlineGameScoreRequest) (bool, error) {
	botID, err := r.callerBotID(ctx)
	if err != nil {
		return false, err
	}
	if err := validateInputBotInlineMessageID(req.ID); err != nil {
		return false, err
	}
	if req.Score < 0 {
		return false, scoreInvalidErr()
	}
	userID, err := r.gameInputUserID(ctx, botID, req.UserID)
	if err != nil {
		return false, err
	}
	target, err := r.resolveInlineGameScoreTarget(ctx, botID, req.ID)
	if err != nil {
		return false, err
	}
	if _, err := r.setGameScore(ctx, target, userID, req.Score, req.Force, req.EditMessage); err != nil {
		return false, err
	}
	return true, nil
}

func validateInputBotInlineMessageID(id tg.InputBotInlineMessageIDClass) error {
	switch v := id.(type) {
	case *tg.InputBotInlineMessageID:
		if v.ID == 0 || v.AccessHash == 0 {
			return messageIDInvalidErr()
		}
	case *tg.InputBotInlineMessageID64:
		if v.OwnerID == 0 || v.ID <= 0 || v.AccessHash == 0 {
			return messageIDInvalidErr()
		}
	default:
		return messageIDInvalidErr()
	}
	return nil
}
