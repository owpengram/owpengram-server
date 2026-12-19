package rpc

import (
	"context"
	"errors"
	"strings"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-games: games as inline results (inputBotInlineResultGame and Bot API
// InlineQueryResultGame). The result carries the game snapshot as its media
// and the game keyboard; sending it posts the game via the bot.

const inlineGameResultType = "game"

// inlineGameResult builds the inline result of the bot's game shortName.
func (r *Router) inlineGameResult(ctx context.Context, botID int64, id, shortName string, markup *domain.MessageReplyMarkup) (domain.BotInlineResult, error) {
	games, ok := r.gameBots()
	if !ok {
		return domain.BotInlineResult{}, resultTypeInvalidErr()
	}
	game, found, err := games.BotGameByShortName(ctx, botID, strings.TrimSpace(shortName))
	if err != nil {
		return domain.BotInlineResult{}, internalErr()
	}
	if !found {
		return domain.BotInlineResult{}, mediaInvalidErr()
	}
	if markup == nil || markup.IsZero() {
		markup = domain.GameReplyMarkup(game.Title)
	}
	if err := gameReplyMarkupErr(domain.ValidateGameReplyMarkup(markup)); err != nil {
		return domain.BotInlineResult{}, err
	}
	return domain.BotInlineResult{
		ID: id, Type: inlineGameResultType, Title: game.Title, Description: game.Description,
		ReplyMarkup: markup, Media: gameMessageMedia(game),
	}, nil
}

// domainInlineGameResultFromTG converts inputBotInlineResultGame.
func (r *Router) domainInlineGameResultFromTG(ctx context.Context, botID int64, result *tg.InputBotInlineResultGame) (domain.BotInlineResult, error) {
	if result.ID == "" {
		return domain.BotInlineResult{}, resultIDEmptyErr()
	}
	if len(result.ID) > domain.MaxBotInlineResultIDLen {
		return domain.BotInlineResult{}, resultIDInvalidErr()
	}
	msg, ok := result.SendMessage.(*tg.InputBotInlineMessageGame)
	if !ok {
		return domain.BotInlineResult{}, sendMessageTypeInvalidErr()
	}
	markup, err := domainReplyMarkupForSender(msg.ReplyMarkup, true)
	if err != nil {
		return domain.BotInlineResult{}, replyMarkupErr(err)
	}
	return r.inlineGameResult(ctx, botID, result.ID, result.ShortName, markup)
}

// resolveBotAPIInlineGameResult fills a Bot API "game" result, whose media
// only names the game, from the bot's games.
func (r *Router) resolveBotAPIInlineGameResult(ctx context.Context, botID int64, result domain.BotInlineResult) (domain.BotInlineResult, error) {
	shortName := ""
	if result.Media != nil && result.Media.Game != nil {
		shortName = result.Media.Game.ShortName
	}
	resolved, err := r.inlineGameResult(ctx, botID, result.ID, shortName, result.ReplyMarkup)
	if err != nil {
		if rpcErr := botAPIMsgsRPCErr(err); rpcErr != nil && rpcErr.Error() == "MEDIA_INVALID" {
			return domain.BotInlineResult{}, errors.New("GAME_SHORT_NAME_INVALID")
		}
		return domain.BotInlineResult{}, botAPIMsgsRPCErr(err)
	}
	return resolved, nil
}

// tgBotInlineGameResult is a game result as clients expect it: a media
// result of type "game" with the game photo and animation.
func tgBotInlineGameResult(in domain.BotInlineResult) tg.BotInlineResultClass {
	game := in.Media.Game
	msg := &tg.BotInlineMessageMediaAuto{Message: in.Message, Entities: tgMessageEntities(in.Entities)}
	if markup := tgReplyMarkup(in.ReplyMarkup); markup != nil {
		msg.SetReplyMarkup(markup)
	}
	out := &tg.BotInlineMediaResult{
		ID: in.ID, Type: inlineGameResultType, SendMessage: msg,
	}
	out.SetTitle(game.Title)
	if game.Description != "" {
		out.SetDescription(game.Description)
	}
	if game.Photo != nil {
		out.SetPhoto(tgPhoto(*game.Photo))
	}
	if game.Document != nil {
		out.SetDocument(tgDocument(*game.Document))
	}
	return out
}
