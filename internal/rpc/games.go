package rpc

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave3-games: bot games over MTProto and the Bot API.
//
// A game message is messageMediaGame plus an inline keyboard whose first
// button is the game button. Pressing it is messages.getBotCallbackAnswer
// with game=true: the bot gets a callback query carrying the game short name
// and answers it with the URL of the game. Scores are stored per game
// message and user (store.BotGames).

func botScoreNotModifiedErr() error   { return tgerr.New(400, "BOT_SCORE_NOT_MODIFIED") }
func replyMarkupGameEmptyErr() error  { return tgerr.New(400, "REPLY_MARKUP_GAME_EMPTY") }
func gameBotInvalidErr() error        { return tgerr.New(400, "GAME_BOT_INVALID") }
func chatSendGameForbiddenErr() error { return tgerr.New(403, "CHAT_SEND_GAME_FORBIDDEN") }

// gameBotsService is the part of the bots service games use; the app bots
// service implements it when its store supports games.
type gameBotsService interface {
	BotGameByShortName(ctx context.Context, botUserID int64, shortName string) (domain.BotGame, bool, error)
	BotGameByID(ctx context.Context, gameID int64) (domain.BotGame, bool, error)
	SetGameScore(ctx context.Context, req domain.SetGameScoreRequest) (domain.SetGameScoreResult, error)
	GameScores(ctx context.Context, scope domain.GameScoreScope) ([]domain.GameScore, error)
}

// gameScoreMessageService posts the "scored N" service message in a supergroup.
type gameScoreMessageService interface {
	AppendGameScoreMessage(ctx context.Context, channelID, senderUserID int64, date int, action domain.ChannelMessageAction, reply *domain.MessageReply) (domain.SendChannelMessageResult, error)
}

func (r *Router) gameBots() (gameBotsService, bool) {
	if r == nil || r.deps.Bots == nil {
		return nil, false
	}
	games, ok := r.deps.Bots.(gameBotsService)
	return games, ok
}

func tgGame(g domain.MessageGame) tg.Game {
	out := tg.Game{
		ID: g.ID, AccessHash: g.AccessHash, ShortName: g.ShortName,
		Title: g.Title, Description: g.Description, Photo: &tg.PhotoEmpty{},
	}
	if g.Photo != nil {
		out.Photo = tgPhoto(*g.Photo)
	}
	if g.Document != nil {
		out.SetDocument(tgDocument(*g.Document))
	}
	return out
}

func gameReplyMarkupErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrReplyMarkupGameEmpty):
		return replyMarkupGameEmptyErr()
	default:
		return replyMarkupErr(err)
	}
}

// checkGameReplyMarkup is the keyboard rule of every send: a game message
// starts with its game button, any other message has none.
func checkGameReplyMarkup(media *domain.MessageMedia, markup *domain.MessageReplyMarkup) error {
	if media.IsGame() {
		return gameReplyMarkupErr(domain.ValidateGameReplyMarkup(markup))
	}
	if domain.ReplyMarkupHasGameButton(markup) {
		return buttonTypeInvalidErr()
	}
	return nil
}

// resolveInputGame resolves inputGameShortName / inputGameID.
func (r *Router) resolveInputGame(ctx context.Context, userID int64, input tg.InputGameClass) (domain.BotGame, error) {
	games, ok := r.gameBots()
	if !ok {
		return domain.BotGame{}, mediaInvalidErr()
	}
	var (
		game  domain.BotGame
		found bool
		err   error
	)
	switch in := input.(type) {
	case *tg.InputGameShortName:
		botUserID := int64(0)
		switch bot := in.BotID.(type) {
		case *tg.InputUserSelf:
			botUserID = userID
		case *tg.InputUser:
			botUserID = bot.UserID
		default:
			return domain.BotGame{}, gameBotInvalidErr()
		}
		if botUserID <= 0 || !r.userIsBot(ctx, botUserID) {
			return domain.BotGame{}, gameBotInvalidErr()
		}
		if botUserID != userID {
			if err := r.validateInputUser(ctx, in.BotID); err != nil {
				return domain.BotGame{}, gameBotInvalidErr()
			}
		}
		game, found, err = games.BotGameByShortName(ctx, botUserID, in.ShortName)
	case *tg.InputGameID:
		game, found, err = games.BotGameByID(ctx, in.ID)
		if found && game.AccessHash != in.AccessHash {
			found = false
		}
	default:
		return domain.BotGame{}, mediaInvalidErr()
	}
	if err != nil {
		return domain.BotGame{}, internalErr()
	}
	if !found {
		return domain.BotGame{}, mediaInvalidErr()
	}
	return game, nil
}

func gameMessageMedia(game domain.BotGame) *domain.MessageMedia {
	return &domain.MessageMedia{Kind: domain.MessageMediaKindGame, Game: game.MessageGame()}
}

// resolveSendMediaInput is resolveInputMedia for messages.sendMedia, which
// also accepts inputMediaGame. Other paths (edits, albums, polls) keep
// rejecting games through resolveInputMedia.
func (r *Router) resolveSendMediaInput(ctx context.Context, userID int64, input tg.InputMediaClass) (*domain.MessageMedia, error) {
	in, ok := input.(*tg.InputMediaGame)
	if !ok {
		return r.resolveInputMedia(ctx, userID, input)
	}
	game, err := r.resolveInputGame(ctx, userID, in.ID)
	if err != nil {
		return nil, err
	}
	return gameMessageMedia(game), nil
}

// prepareGameSend applies the Telegram rules of sending a game: never into a
// broadcast channel; a bot sends only its own games and its keyboard must
// start with the game button (a "Play" button is added when it sends none);
// a user shares a game as a via_bot message with the default keyboard.
func (r *Router) prepareGameSend(ctx context.Context, userID int64, peer domain.Peer, media *domain.MessageMedia, markup *domain.MessageReplyMarkup, scheduled bool) (*domain.MessageReplyMarkup, int64, error) {
	game := media.Game
	if scheduled {
		return nil, 0, mediaInvalidErr()
	}
	if err := r.checkGamePeer(ctx, userID, peer); err != nil {
		return nil, 0, err
	}
	if r.userIsBot(ctx, userID) {
		if game.BotUserID != userID {
			return nil, 0, gameBotInvalidErr()
		}
		if markup == nil || markup.IsZero() {
			markup = domain.GameReplyMarkup(game.Title)
		}
		if err := gameReplyMarkupErr(domain.ValidateGameReplyMarkup(markup)); err != nil {
			return nil, 0, err
		}
		return markup, 0, nil
	}
	return domain.GameReplyMarkup(game.Title), game.BotUserID, nil
}

// checkGamePeer refuses broadcast channels: games are for private chats and
// groups.
func (r *Router) checkGamePeer(ctx context.Context, userID int64, peer domain.Peer) error {
	if peer.Type != domain.PeerTypeChannel {
		return nil
	}
	if r.deps.Channels == nil {
		return peerIDInvalidErr()
	}
	view, err := r.deps.Channels.ResolveChannel(ctx, userID, peer.ID)
	if err != nil {
		return channelInvalidErr(err)
	}
	if view.Channel.Broadcast && !view.Channel.Megagroup {
		return chatSendGameForbiddenErr()
	}
	return nil
}

// --- Play button ---

// onGameCallbackAnswer handles getBotCallbackAnswer(game=true): it gives the
// bot a callback query with the game short name and returns its answer,
// whose URL opens the game.
func (r *Router) onGameCallbackAnswer(ctx context.Context, userID int64, peer domain.Peer, msgID int) (*tg.MessagesBotCallbackAnswer, error) {
	if msgID <= 0 || msgID > domain.MaxMessageBoxID {
		return nil, messageIDInvalidErr()
	}
	callback, err := r.resolveGameCallbackQuery(ctx, userID, peer, msgID)
	if err != nil {
		return nil, err
	}
	callback.ClientSession = clientSessionMetadataFromContext(ctx)
	botUserID := callback.BotUserID
	queryID, pending, err := r.callbacks.registerContext(ctx, r.clock.Now(), botUserID, userID, botCallbackTimeout)
	if err != nil {
		r.log.Warn("register game callback query", zap.Int64("bot_user_id", botUserID), zap.Error(err))
		return nil, internalErr()
	}
	defer r.callbacks.deregisterContext(context.Background(), botUserID, queryID)
	callback.ID = queryID
	if r.deps.BotAPIUpdates != nil {
		if _, created, err := r.deps.BotAPIUpdates.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{
			BotUserID: botUserID,
			Kind:      domain.BotAPIUpdateCallbackQuery,
			Peer:      callback.Peer,
			MessageID: callback.MessageID,
			Date:      int(r.clock.Now().Unix()),
			Callback:  &callback,
		}); err != nil {
			r.log.Warn("enqueue bot api game callback query",
				zap.Int64("bot_user_id", botUserID), zap.Int64("query_id", queryID), zap.Error(err))
			return nil, internalErr()
		} else if created {
			r.notifyBotAPIUpdate(botUserID)
		}
	}
	var update tg.UpdateClass
	if callback.InlineMessage != nil {
		inline := &tg.UpdateInlineBotCallbackQuery{
			QueryID: queryID, UserID: userID,
			MsgID: tgInputBotInlineMessageID(*callback.InlineMessage), ChatInstance: callback.ChatInstance,
		}
		inline.SetGameShortName(callback.GameShortName)
		update = inline
	} else {
		direct := &tg.UpdateBotCallbackQuery{
			QueryID: queryID, UserID: userID, Peer: tgPeer(callback.Peer),
			MsgID: callback.MessageID, ChatInstance: callback.ChatInstance,
		}
		direct.SetGameShortName(callback.GameShortName)
		update = direct
	}
	r.pushUserMessage(ctx, botUserID, "push bot game callback query", &tg.Updates{
		Updates: []tg.UpdateClass{update},
		Date:    int(r.clock.Now().Unix()),
	})
	answer, err := r.waitBotCallbackAnswer(ctx, botUserID, queryID, pending)
	if err != nil {
		return nil, err
	}
	if rawURL, ok := answer.GetURL(); ok && !gameURLAllowed(rawURL) {
		// Only an https page can be opened as a game; anything else is
		// dropped rather than handed to the client's game browser.
		answer.URL = ""
		answer.HasURL = false
		answer.Flags.Unset(2) // url
		answer.Flags.Unset(3) // has_url
	}
	return answer, nil
}

// gameURLAllowed reports whether a callback answer URL may open as a game:
// any https URL, as the server owner chose (Telegram also accepts any URL for
// a registered game).
func gameURLAllowed(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != ""
}

// resolveGameCallbackQuery checks the pressed game message (the caller's own
// copy, with a game button) and builds the callback query of its bot: the
// bot that sent it, or the via_bot of a shared or inline game.
func (r *Router) resolveGameCallbackQuery(ctx context.Context, userID int64, peer domain.Peer, msgID int) (domain.BotCallbackQuery, error) {
	if peer.Type == domain.PeerTypeUser {
		msg, found, err := r.lookupOwnerMessage(ctx, userID, msgID)
		if err != nil {
			return domain.BotCallbackQuery{}, internalErr()
		}
		if !found || msg.Peer != peer || !msg.Media.IsGame() || !domain.ReplyMarkupHasGameButton(msg.ReplyMarkup) {
			return domain.BotCallbackQuery{}, messageIDInvalidErr()
		}
		game := msg.Media.Game
		if msg.ViaBotID != 0 {
			if msg.ViaBotID != game.BotUserID || !r.userIsBot(ctx, msg.ViaBotID) {
				return domain.BotCallbackQuery{}, dataInvalidErr()
			}
			inlineID, ok := r.inputInlineMessageIDForPrivateMessage(msg.ViaBotID, msg).(*tg.InputBotInlineMessageID64)
			if !ok {
				return domain.BotCallbackQuery{}, messageIDInvalidErr()
			}
			return domain.BotCallbackQuery{
				BotUserID: msg.ViaBotID, UserID: userID,
				ChatInstance:  chatInstanceFor(msg.ViaBotID, userID),
				InlineMessage: domainInlineMessageID(inlineID), GameShortName: game.ShortName,
			}, nil
		}
		if msg.From.Type != domain.PeerTypeUser || msg.From.ID != game.BotUserID || !r.userIsBot(ctx, msg.From.ID) {
			return domain.BotCallbackQuery{}, dataInvalidErr()
		}
		provider, ok := r.deps.Messages.(privateMessageByUIDService)
		if !ok || msg.UID == 0 {
			return domain.BotCallbackQuery{}, internalErr()
		}
		botMessage, found, err := provider.GetMessageByUID(ctx, msg.From.ID, msg.UID)
		if err != nil {
			return domain.BotCallbackQuery{}, internalErr()
		}
		if !found || botMessage.ID <= 0 || botMessage.OwnerUserID != msg.From.ID ||
			botMessage.Peer != (domain.Peer{Type: domain.PeerTypeUser, ID: userID}) {
			return domain.BotCallbackQuery{}, messageIDInvalidErr()
		}
		return domain.BotCallbackQuery{
			BotUserID: msg.From.ID, UserID: userID, Peer: botMessage.Peer, MessageID: botMessage.ID,
			ChatInstance: chatInstanceFor(msg.From.ID, userID), GameShortName: game.ShortName,
		}, nil
	}
	if peer.Type != domain.PeerTypeChannel || r.deps.Channels == nil {
		return domain.BotCallbackQuery{}, peerIDInvalidErr()
	}
	history, err := r.deps.Channels.GetMessages(ctx, userID, peer.ID, []int{msgID})
	if err != nil {
		return domain.BotCallbackQuery{}, channelInvalidErr(err)
	}
	if len(history.Messages) != 1 {
		return domain.BotCallbackQuery{}, messageIDInvalidErr()
	}
	msg := history.Messages[0]
	if msg.ID != msgID || msg.Deleted || !msg.Media.IsGame() || !domain.ReplyMarkupHasGameButton(msg.ReplyMarkup) {
		return domain.BotCallbackQuery{}, messageIDInvalidErr()
	}
	game := msg.Media.Game
	if msg.ViaBotID != 0 {
		if msg.ViaBotID != game.BotUserID || !r.userIsBot(ctx, msg.ViaBotID) {
			return domain.BotCallbackQuery{}, dataInvalidErr()
		}
		inlineID, ok := r.inputInlineMessageIDForChannelMessage(msg.ViaBotID, msg).(*tg.InputBotInlineMessageID64)
		if !ok {
			return domain.BotCallbackQuery{}, messageIDInvalidErr()
		}
		return domain.BotCallbackQuery{
			BotUserID: msg.ViaBotID, UserID: userID,
			ChatInstance:  chatInstanceForPeer(msg.ViaBotID, peer),
			InlineMessage: domainInlineMessageID(inlineID), GameShortName: game.ShortName,
		}, nil
	}
	if msg.SenderUserID != game.BotUserID || !r.userIsBot(ctx, msg.SenderUserID) {
		return domain.BotCallbackQuery{}, dataInvalidErr()
	}
	return domain.BotCallbackQuery{
		BotUserID: msg.SenderUserID, UserID: userID, Peer: peer, MessageID: msg.ID,
		ChatInstance: chatInstanceForPeer(msg.SenderUserID, peer), GameShortName: game.ShortName,
	}, nil
}

// --- Scores ---

// gameScoreTarget is a game message a bot sets or reads scores of.
type gameScoreTarget struct {
	botID int64
	game  domain.MessageGame
	scope domain.GameScoreScope
	// private is the message in the bot's box (direct) or in the box of the
	// user who sent it (inline); channel/channelID are set for supergroups
	// and channels.
	private   *domain.Message
	channel   *domain.ChannelMessage
	channelID int64
	// inline is set for a message sent via the bot (inline_message_id).
	inline *domain.BotInlineMessageID
	// messageID is the bot's message id of a direct message.
	messageID int
}

func (t gameScoreTarget) peer() domain.Peer {
	if t.channel != nil {
		return domain.Peer{Type: domain.PeerTypeChannel, ID: t.channelID}
	}
	return t.private.Peer
}

// resolveGameScoreTarget resolves a game message the bot sent itself.
func (r *Router) resolveGameScoreTarget(ctx context.Context, botID int64, peer domain.Peer, msgID int) (gameScoreTarget, error) {
	if msgID <= 0 || msgID > domain.MaxMessageBoxID {
		return gameScoreTarget{}, messageIDInvalidErr()
	}
	switch peer.Type {
	case domain.PeerTypeUser:
		msg, found, err := r.lookupOwnerMessage(ctx, botID, msgID)
		if err != nil {
			return gameScoreTarget{}, internalErr()
		}
		if !found || msg.Peer != peer || !msg.Out || msg.ViaBotID != 0 || !msg.Media.IsGame() || msg.Media.Game.BotUserID != botID || msg.UID == 0 {
			return gameScoreTarget{}, messageIDInvalidErr()
		}
		return gameScoreTarget{
			botID: botID, game: *msg.Media.Game, private: &msg, messageID: msg.ID,
			scope: domain.PrivateGameScoreScope(botID, msg.UID),
		}, nil
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return gameScoreTarget{}, peerIDInvalidErr()
		}
		history, err := r.deps.Channels.GetMessages(ctx, botID, peer.ID, []int{msgID})
		if err != nil {
			return gameScoreTarget{}, channelInvalidErr(err)
		}
		if len(history.Messages) != 1 {
			return gameScoreTarget{}, messageIDInvalidErr()
		}
		msg := history.Messages[0]
		if msg.ID != msgID || msg.Deleted || msg.SenderUserID != botID || msg.ViaBotID != 0 || !msg.Media.IsGame() || msg.Media.Game.BotUserID != botID {
			return gameScoreTarget{}, messageIDInvalidErr()
		}
		return gameScoreTarget{
			botID: botID, game: *msg.Media.Game, channel: &msg, channelID: peer.ID, messageID: msg.ID,
			scope: domain.ChannelGameScoreScope(botID, peer.ID, msg.ID),
		}, nil
	default:
		return gameScoreTarget{}, peerIDInvalidErr()
	}
}

// resolveInlineGameScoreTarget resolves a game message sent via the bot.
func (r *Router) resolveInlineGameScoreTarget(ctx context.Context, botID int64, id tg.InputBotInlineMessageIDClass) (gameScoreTarget, error) {
	if err := validateInputBotInlineMessageID(id); err != nil {
		return gameScoreTarget{}, err
	}
	in, _ := id.(*tg.InputBotInlineMessageID64)
	msg, found, err := r.privateMessageFromInlineID(ctx, botID, id)
	if err != nil {
		return gameScoreTarget{}, err
	}
	if found {
		if !msg.Media.IsGame() || msg.Media.Game.BotUserID != botID || msg.UID == 0 {
			return gameScoreTarget{}, messageIDInvalidErr()
		}
		return gameScoreTarget{
			botID: botID, game: *msg.Media.Game, private: &msg, inline: domainInlineMessageID(in),
			scope: domain.PrivateGameScoreScope(botID, msg.UID),
		}, nil
	}
	_, channelMsg, found, err := r.channelMessageFromInlineID(ctx, botID, id)
	if err != nil {
		return gameScoreTarget{}, err
	}
	if !found || !channelMsg.Media.IsGame() || channelMsg.Media.Game.BotUserID != botID {
		return gameScoreTarget{}, messageIDInvalidErr()
	}
	return gameScoreTarget{
		botID: botID, game: *channelMsg.Media.Game, channel: &channelMsg, channelID: channelMsg.ChannelID,
		inline: domainInlineMessageID(in),
		scope:  domain.ChannelGameScoreScope(botID, channelMsg.ChannelID, channelMsg.ID),
	}, nil
}

// checkGameScoreUser checks the user a score is set for: an existing user who
// takes part in the chat of the game message (the other side of a private
// chat; a member of a supergroup the bot posted in).
func (r *Router) checkGameScoreUser(ctx context.Context, target gameScoreTarget, userID int64) (domain.User, error) {
	if userID <= 0 || r.deps.Users == nil {
		return domain.User{}, userIDInvalidErr()
	}
	users, err := r.deps.Users.ByIDs(ctx, target.botID, []int64{userID})
	if err != nil {
		return domain.User{}, internalErr()
	}
	if len(users) != 1 || users[0].ID != userID || users[0].Deleted {
		return domain.User{}, userIDInvalidErr()
	}
	switch {
	case target.private != nil && target.inline == nil:
		if target.private.Peer.ID != userID {
			return domain.User{}, userIDInvalidErr()
		}
	case target.private != nil:
		if userID != target.private.OwnerUserID && userID != target.private.Peer.ID {
			return domain.User{}, userIDInvalidErr()
		}
	case target.channel != nil && target.inline == nil:
		if r.deps.Channels == nil {
			return domain.User{}, userIDInvalidErr()
		}
		if _, err := r.deps.Channels.GetParticipant(ctx, target.botID, target.channelID, userID); err != nil {
			return domain.User{}, userIDInvalidErr()
		}
	}
	return users[0], nil
}

func (r *Router) gameInputUserID(ctx context.Context, botID int64, input tg.InputUserClass) (int64, error) {
	if r.deps.Users == nil {
		return 0, userIDInvalidErr()
	}
	user, found, err := r.userFromInput(ctx, botID, input)
	if err != nil || !found || user.ID == 0 {
		return 0, userIDInvalidErr()
	}
	return user.ID, nil
}

// gameScoreResult is what setGameScore did.
type gameScoreResult struct {
	changed bool
	// edited is the bot's copy of the edited direct message (zero when the
	// message was not edited or is an inline message).
	edited domain.Message
}

// setGameScore stores the score and, with editMessage, rewrites the game
// message text to the scoreboard and (for a message the bot sent into the
// chat) posts the "scored N" service message.
func (r *Router) setGameScore(ctx context.Context, target gameScoreTarget, userID int64, score int, force, editMessage bool) (gameScoreResult, error) {
	games, ok := r.gameBots()
	if !ok {
		return gameScoreResult{}, messageIDInvalidErr()
	}
	if score < 0 || score > domain.MaxGameScore {
		return gameScoreResult{}, scoreInvalidErr()
	}
	if _, err := r.checkGameScoreUser(ctx, target, userID); err != nil {
		return gameScoreResult{}, err
	}
	res, err := games.SetGameScore(ctx, domain.SetGameScoreRequest{
		Scope: target.scope, UserID: userID, Score: score, Force: force, Date: int(r.clock.Now().Unix()),
	})
	switch {
	case errors.Is(err, domain.ErrGameScoreNotModified):
		return gameScoreResult{}, botScoreNotModifiedErr()
	case errors.Is(err, domain.ErrBotGameInvalid):
		return gameScoreResult{}, scoreInvalidErr()
	case err != nil:
		r.log.Warn("set game score", zap.Int64("bot_user_id", target.botID), zap.Error(err))
		return gameScoreResult{}, internalErr()
	}
	out := gameScoreResult{changed: res.Changed}
	if !res.Changed || !editMessage {
		return out, nil
	}
	edited, err := r.editGameScoreboard(ctx, target)
	if err != nil {
		return out, err
	}
	out.edited = edited
	if target.inline == nil {
		r.postGameScoreMessage(ctx, target, userID, score)
	}
	return out, nil
}

// editGameScoreboard sets the game message text to the best scores.
func (r *Router) editGameScoreboard(ctx context.Context, target gameScoreTarget) (domain.Message, error) {
	ranked, err := r.rankedGameScores(ctx, target)
	if err != nil {
		return domain.Message{}, err
	}
	names := r.gameScoreNames(ctx, target.botID, ranked)
	text := domain.GameScoreboardText(ranked, func(id int64) string { return names[id] })
	if text == "" {
		return domain.Message{}, nil
	}
	if target.inline != nil {
		_, err := r.BotAPIEditInlineMessageText(ctx, target.botID, *target.inline, text, nil, false, nil, true)
		if err != nil && !gameEditNotModified(err) {
			return domain.Message{}, gameRPCErr(err)
		}
		return domain.Message{}, nil
	}
	chatID := target.peer().ID
	if target.channel != nil {
		chatID = -botAPIChannelChatIDBase - target.channelID
	}
	edited, err := r.BotAPIEditMessageText(ctx, target.botID, chatID, target.messageID, text, nil, false, nil, true)
	if err != nil {
		if gameEditNotModified(err) {
			return domain.Message{}, nil
		}
		return domain.Message{}, gameRPCErr(err)
	}
	return edited, nil
}

func gameEditNotModified(err error) bool {
	if rpcErr, ok := tgerr.As(err); ok {
		return rpcErr.Type == "MESSAGE_NOT_MODIFIED"
	}
	return err != nil && strings.Contains(err.Error(), "MESSAGE_NOT_MODIFIED")
}

// gameRPCErr turns a Bot API gateway error ("MESSAGE_ID_INVALID") into an
// MTProto error.
func gameRPCErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := tgerr.As(err); ok {
		return err
	}
	marker := strings.TrimSpace(err.Error())
	if marker != "" && strings.ToUpper(marker) == marker && !strings.ContainsAny(marker, " :") {
		return tgerr.New(400, marker)
	}
	return internalErr()
}

func (r *Router) gameScoreNames(ctx context.Context, viewerID int64, ranked []domain.GameHighScore) map[int64]string {
	ids := make([]int64, 0, domain.GameScoreboardLines)
	for i, row := range ranked {
		if i >= domain.GameScoreboardLines {
			break
		}
		ids = append(ids, row.UserID)
	}
	names := make(map[int64]string, len(ids))
	if r.deps.Users != nil && len(ids) > 0 {
		if users, err := r.deps.Users.ByIDs(ctx, viewerID, ids); err == nil {
			for _, u := range users {
				name := strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
				if name == "" && u.Username != "" {
					name = "@" + u.Username
				}
				names[u.ID] = name
			}
		}
	}
	for _, id := range ids {
		if names[id] == "" {
			names[id] = "Deleted Account"
		}
	}
	return names
}

// postGameScoreMessage posts "<user> scored N in <game>" as a reply to the
// game message, from the scoring user, like Telegram's messageActionGameScore.
// It is best effort: the score is already stored.
func (r *Router) postGameScoreMessage(ctx context.Context, target gameScoreTarget, userID int64, score int) {
	now := int(r.clock.Now().Unix())
	if target.channel != nil {
		poster, ok := r.deps.Channels.(gameScoreMessageService)
		if !ok {
			return
		}
		res, err := poster.AppendGameScoreMessage(ctx, target.channelID, userID, now,
			domain.ChannelMessageAction{Type: domain.ChannelActionGameScore, GameID: target.game.ID, GameScore: score},
			&domain.MessageReply{MessageID: target.channel.ID})
		if err != nil {
			r.log.Warn("post game score message", zap.Int64("channel_id", target.channelID), zap.Error(err))
			return
		}
		r.enqueueChannelMessageFanout(ctx, userID, res, nil)
		return
	}
	provider, ok := r.deps.Messages.(privateMessageByUIDService)
	if !ok || r.deps.Messages == nil {
		return
	}
	userCopy, found, err := provider.GetMessageByUID(ctx, userID, target.private.UID)
	if err != nil || !found || userCopy.ID <= 0 {
		return
	}
	_, err = r.deps.Messages.SendPrivateText(ctx, userID, domain.SendPrivateTextRequest{
		SenderUserID:    userID,
		RecipientUserID: target.botID,
		RandomID:        randomNonZeroInt64(),
		Media: &domain.MessageMedia{
			Kind: domain.MessageMediaKindService,
			ServiceAction: &domain.MessageServiceAction{
				Kind:      domain.MessageServiceActionGameScore,
				GameScore: &domain.MessageGameScoreAction{GameID: target.game.ID, Score: score},
			},
		},
		ReplyTo: &domain.MessageReply{MessageID: userCopy.ID, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: target.botID}},
		Silent:  true,
		Date:    now,
	})
	if err != nil {
		r.log.Warn("post game score message", zap.Int64("bot_user_id", target.botID), zap.Int64("user_id", userID), zap.Error(err))
	}
}

func (r *Router) rankedGameScores(ctx context.Context, target gameScoreTarget) ([]domain.GameHighScore, error) {
	games, ok := r.gameBots()
	if !ok {
		return nil, messageIDInvalidErr()
	}
	scores, err := games.GameScores(ctx, target.scope)
	if err != nil {
		r.log.Warn("list game scores", zap.Int64("bot_user_id", target.botID), zap.Error(err))
		return nil, internalErr()
	}
	return domain.RankGameScores(scores), nil
}

// gameHighScores is getGameHighScores: the user with neighbours plus the top.
func (r *Router) gameHighScores(ctx context.Context, target gameScoreTarget, userID int64) ([]domain.GameHighScore, error) {
	if _, err := r.checkGameScoreUser(ctx, target, userID); err != nil {
		return nil, err
	}
	ranked, err := r.rankedGameScores(ctx, target)
	if err != nil {
		return nil, err
	}
	return domain.GameHighScoresAround(ranked, userID), nil
}

func (r *Router) tgHighScores(ctx context.Context, botID int64, rows []domain.GameHighScore) *tg.MessagesHighScores {
	out := &tg.MessagesHighScores{Scores: make([]tg.HighScore, 0, len(rows)), Users: []tg.UserClass{}}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		out.Scores = append(out.Scores, tg.HighScore{Pos: row.Position, UserID: row.UserID, Score: row.Score})
		ids = append(ids, row.UserID)
	}
	if users := r.tgUsersForIDs(ctx, botID, ids); users != nil {
		out.Users = users
	}
	return out
}

// --- Bot API ---

// BotAPISendGame implements sendGame.
func (r *Router) BotAPISendGame(ctx context.Context, botID, chatID int64, shortName string, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	games, ok := r.gameBots()
	if !ok {
		return domain.Message{}, errors.New("GAME_SHORT_NAME_INVALID")
	}
	game, found, err := games.BotGameByShortName(ctx, botID, strings.TrimSpace(shortName))
	if err != nil {
		return domain.Message{}, err
	}
	if !found {
		return domain.Message{}, errors.New("GAME_SHORT_NAME_INVALID")
	}
	if err := r.checkGamePeer(ctx, botID, peer); err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	if replyMarkup == nil || replyMarkup.IsZero() {
		replyMarkup = domain.GameReplyMarkup(game.Title)
	}
	if err := gameReplyMarkupErr(domain.ValidateGameReplyMarkup(replyMarkup)); err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	return r.botAPISendBuiltMedia(ctx, botID, chatID, gameMessageMedia(game), "", nil, replyMarkup, opts)
}

// BotAPISetGameScore implements setGameScore. A direct message returns the
// bot's copy of the (possibly edited) message; an inline one returns nothing.
func (r *Router) BotAPISetGameScore(ctx context.Context, botID, userID int64, score int, force, disableEditMessage bool, chatID int64, messageID int, inlineMessageID *domain.BotInlineMessageID) (domain.Message, error) {
	target, err := r.botAPIGameTarget(ctx, botID, chatID, messageID, inlineMessageID)
	if err != nil {
		return domain.Message{}, err
	}
	res, err := r.setGameScore(ctx, target, userID, score, force, !disableEditMessage)
	if err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	if target.inline != nil {
		return domain.Message{}, nil
	}
	if res.edited.ID != 0 {
		return res.edited, nil
	}
	return r.botAPIGameMessage(ctx, target)
}

// BotAPIGetGameHighScores implements getGameHighScores.
func (r *Router) BotAPIGetGameHighScores(ctx context.Context, botID, userID, chatID int64, messageID int, inlineMessageID *domain.BotInlineMessageID) ([]domain.GameHighScore, []domain.User, error) {
	target, err := r.botAPIGameTarget(ctx, botID, chatID, messageID, inlineMessageID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := r.gameHighScores(ctx, target, userID)
	if err != nil {
		return nil, nil, botAPIMsgsRPCErr(err)
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.UserID)
	}
	var users []domain.User
	if r.deps.Users != nil && len(ids) > 0 {
		if users, err = r.deps.Users.ByIDs(ctx, botID, ids); err != nil {
			return nil, nil, err
		}
	}
	return rows, users, nil
}

func (r *Router) botAPIGameTarget(ctx context.Context, botID, chatID int64, messageID int, inlineMessageID *domain.BotInlineMessageID) (gameScoreTarget, error) {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return gameScoreTarget{}, errors.New("BOT_INVALID")
	}
	if inlineMessageID != nil {
		target, err := r.resolveInlineGameScoreTarget(ctx, botID, tgInputBotInlineMessageID(*inlineMessageID))
		return target, botAPIMsgsRPCErr(err)
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return gameScoreTarget{}, errors.New("CHAT_ID_INVALID")
	}
	target, err := r.resolveGameScoreTarget(ctx, botID, peer, messageID)
	return target, botAPIMsgsRPCErr(err)
}

func (r *Router) botAPIGameMessage(ctx context.Context, target gameScoreTarget) (domain.Message, error) {
	if target.channel != nil {
		history, err := r.deps.Channels.GetMessages(ctx, target.botID, target.channelID, []int{target.messageID})
		if err != nil || len(history.Messages) != 1 {
			return botAPIMessageFromChannel(target.botID, *target.channel), nil
		}
		return botAPIMessageFromChannel(target.botID, history.Messages[0]), nil
	}
	msg, found, err := r.lookupOwnerMessage(ctx, target.botID, target.messageID)
	if err != nil || !found {
		return *target.private, nil
	}
	return msg, nil
}
