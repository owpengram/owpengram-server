package bots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/links"
	"telesrv/internal/store"
)

// wave3-games: bot games. The store side (store.BotGames) is reached through
// the bot store; the rpc layer uses the methods below through Deps.Bots.
// BotFather manages games with /newgame, /listgames, /editgame and
// /deletegame, in the same steps as Telegram's BotFather.

func (s *Service) gameStore() (store.BotGames, bool) {
	if s == nil || s.bots == nil {
		return nil, false
	}
	st, ok := s.bots.(store.BotGames)
	return st, ok
}

func (s *Service) CreateBotGame(ctx context.Context, game domain.BotGame) (domain.BotGame, error) {
	st, ok := s.gameStore()
	if !ok {
		return domain.BotGame{}, domain.ErrBotGameInvalid
	}
	return st.CreateBotGame(ctx, game)
}

func (s *Service) UpdateBotGame(ctx context.Context, game domain.BotGame) (domain.BotGame, error) {
	st, ok := s.gameStore()
	if !ok {
		return domain.BotGame{}, domain.ErrBotGameNotFound
	}
	return st.UpdateBotGame(ctx, game)
}

func (s *Service) DeleteBotGame(ctx context.Context, botUserID, gameID int64) error {
	st, ok := s.gameStore()
	if !ok {
		return domain.ErrBotGameNotFound
	}
	return st.DeleteBotGame(ctx, botUserID, gameID)
}

func (s *Service) ListBotGames(ctx context.Context, botUserID int64) ([]domain.BotGame, error) {
	st, ok := s.gameStore()
	if !ok {
		return nil, nil
	}
	return st.ListBotGames(ctx, botUserID)
}

func (s *Service) BotGameByShortName(ctx context.Context, botUserID int64, shortName string) (domain.BotGame, bool, error) {
	st, ok := s.gameStore()
	if !ok {
		return domain.BotGame{}, false, nil
	}
	return st.BotGameByShortName(ctx, botUserID, shortName)
}

func (s *Service) BotGameByID(ctx context.Context, gameID int64) (domain.BotGame, bool, error) {
	st, ok := s.gameStore()
	if !ok {
		return domain.BotGame{}, false, nil
	}
	return st.BotGameByID(ctx, gameID)
}

func (s *Service) SetGameScore(ctx context.Context, req domain.SetGameScoreRequest) (domain.SetGameScoreResult, error) {
	st, ok := s.gameStore()
	if !ok {
		return domain.SetGameScoreResult{}, domain.ErrBotGameInvalid
	}
	return st.SetGameScore(ctx, req)
}

func (s *Service) GameScores(ctx context.Context, scope domain.GameScoreScope) ([]domain.GameScore, error) {
	st, ok := s.gameStore()
	if !ok {
		return nil, nil
	}
	return st.GameScores(ctx, scope)
}

// --- BotFather ---

const (
	botFatherCmdNewGame    = "newgame"
	botFatherCmdListGames  = "listgames"
	botFatherCmdEditGame   = "editgame"
	botFatherCmdDeleteGame = "deletegame"

	// botFatherDraftGameStep is the step inside a game command; the chat
	// state stays in botFatherStepValue so that /empty reaches it.
	botFatherDraftGameStep  = "game_step"
	botFatherDraftGameID    = "game_id"
	botFatherDraftGameField = "game_field"
	botFatherDraftGameTitle = "game_title"
	botFatherDraftGameDesc  = "game_description"
	botFatherDraftGamePhoto = "game_photo"
	botFatherDraftGameDoc   = "game_document"

	gameStepTitle       = "title"
	gameStepDescription = "description"
	gameStepPhoto       = "photo"
	gameStepAnimation   = "animation"
	gameStepShortName   = "short_name"
	gameStepChooseGame  = "choose_game"
	gameStepChooseField = "choose_field"
	gameStepEditValue   = "edit_value"
	gameStepConfirm     = "confirm"

	gameFieldTitle       = "Edit title"
	gameFieldDescription = "Edit description"
	gameFieldPhoto       = "Edit photo"
	gameFieldAnimation   = "Edit GIF"
	gameDeleteConfirm    = "Yes, I am totally sure."
)

func init() {
	for _, cmd := range []string{botFatherCmdNewGame, botFatherCmdListGames, botFatherCmdEditGame, botFatherCmdDeleteGame} {
		botFatherGlobalCommands[cmd] = true
	}
	pickerPrompts[botFatherCmdNewGame] = "Choose a bot to create a new game for."
	pickerPrompts[botFatherCmdListGames] = "Choose a bot to list its games."
	pickerPrompts[botFatherCmdEditGame] = "Choose a bot to edit one of its games."
	pickerPrompts[botFatherCmdDeleteGame] = "Choose a bot to delete one of its games."
}

func isBotFatherGameCommand(cmd string) bool {
	switch cmd {
	case botFatherCmdNewGame, botFatherCmdListGames, botFatherCmdEditGame, botFatherCmdDeleteGame:
		return true
	}
	return false
}

// botFatherGameHelp is the "Games" section of /help.
const botFatherGameHelp = `Games
/newgame - create a new game
/listgames - get a list of your games
/editgame - edit a game
/deletegame - delete an existing game`

func (s *Service) gameLink(botUsername, shortName string) string {
	baseURL := links.DefaultPublicBaseURL
	if s.publicBaseURL != "" {
		baseURL = s.publicBaseURL
	}
	return links.Build(baseURL, botUsername, url.Values{"game": {shortName}})
}

func (s *Service) saveGameState(ctx context.Context, state domain.BotChatState) bool {
	if err := s.bots.UpsertBotChatState(ctx, state); err != nil {
		s.log.Error("botfather: save game state", zap.Int64("user_id", state.UserID), zap.Error(err))
		return false
	}
	return true
}

// applyGameBotChoice continues a game command once the bot is chosen.
func (s *Service) applyGameBotChoice(ctx context.Context, state domain.BotChatState, chosen domain.User) botReply {
	if _, ok := s.gameStore(); !ok {
		s.clearState(ctx, state.UserID)
		return botReply{Text: "Games are not available on this server."}
	}
	if state.Command == botFatherCmdListGames {
		defer s.clearState(ctx, state.UserID)
		games, err := s.ListBotGames(ctx, chosen.ID)
		if err != nil {
			s.log.Error("botfather: list games", zap.Int64("bot_user_id", chosen.ID), zap.Error(err))
			return internalReply()
		}
		if len(games) == 0 {
			return botReply{Text: fmt.Sprintf("@%s has no games yet. Use /newgame to create one.", chosen.Username)}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Here are the games of @%s:\n", chosen.Username)
		for _, game := range games {
			fmt.Fprintf(&b, "\n%s – %s\n%s", game.ShortName, game.Title, s.gameLink(chosen.Username, game.ShortName))
		}
		return botReply{Text: b.String()}
	}
	state.Step = botFatherStepValue
	state.Draft = map[string]string{
		botFatherDraftBotID:       strconv.FormatInt(chosen.ID, 10),
		botFatherDraftBotUsername: chosen.Username,
	}
	if state.Command == botFatherCmdNewGame {
		games, err := s.ListBotGames(ctx, chosen.ID)
		if err != nil {
			s.log.Error("botfather: list games", zap.Int64("bot_user_id", chosen.ID), zap.Error(err))
			return internalReply()
		}
		if len(games) >= domain.MaxBotGamesPerBot {
			s.clearState(ctx, state.UserID)
			return botReply{Text: fmt.Sprintf("Sorry, a bot can have at most %d games.", domain.MaxBotGamesPerBot)}
		}
		state.Draft[botFatherDraftGameStep] = gameStepTitle
		if !s.saveGameState(ctx, state) {
			return internalReply()
		}
		return botReply{Text: gameStepPrompt(state)}
	}
	return s.startGameChoice(ctx, state, chosen.ID)
}

// startGameChoice offers the bot's games as reply keyboard buttons.
func (s *Service) startGameChoice(ctx context.Context, state domain.BotChatState, botID int64) botReply {
	games, err := s.ListBotGames(ctx, botID)
	if err != nil {
		s.log.Error("botfather: list games", zap.Int64("bot_user_id", botID), zap.Error(err))
		return internalReply()
	}
	if len(games) == 0 {
		s.clearState(ctx, state.UserID)
		return botReply{Text: fmt.Sprintf("@%s has no games yet. Use /newgame to create one.", state.Draft[botFatherDraftBotUsername])}
	}
	state.Draft[botFatherDraftGameStep] = gameStepChooseGame
	if !s.saveGameState(ctx, state) {
		return internalReply()
	}
	rows := make([][]domain.MarkupButton, 0, len(games))
	for i, game := range games {
		if i >= domain.MaxMarkupRows {
			break
		}
		rows = append(rows, []domain.MarkupButton{{Type: domain.MarkupButtonText, Text: game.ShortName}})
	}
	return botReply{Text: gameStepPrompt(state), ReplyMarkup: &domain.MessageReplyMarkup{
		Type: domain.MessageReplyMarkupKeyboard, Keyboard: rows, Resize: true, SingleUse: true,
	}}
}

func gameStepPrompt(state domain.BotChatState) string {
	switch state.Draft[botFatherDraftGameStep] {
	case gameStepTitle:
		return "OK. Please enter a title for the game."
	case gameStepDescription:
		return "Please enter a short description of the game, or send /empty to leave it empty."
	case gameStepPhoto:
		return "Please upload a photo, 640x360 pixels."
	case gameStepAnimation:
		return "Now upload a demo GIF or send /empty to skip this step."
	case gameStepShortName:
		return fmt.Sprintf("Now please choose a short name for your game. 3-64 characters, Latin letters, numbers and underscores. You will use it as an identifier for the game. Users will see it in URLs like %s.",
			"t.me/"+state.Draft[botFatherDraftBotUsername]+"?game=short_name")
	case gameStepChooseGame:
		return "Choose a game from the list below."
	case gameStepChooseField:
		return "Select what you want to edit."
	case gameStepEditValue:
		switch state.Draft[botFatherDraftGameField] {
		case gameFieldTitle:
			return "OK. Send me the new title for the game."
		case gameFieldDescription:
			return "OK. Send me the new description for the game."
		case gameFieldPhoto:
			return "OK. Upload a new photo, 640x360 pixels."
		default:
			return "OK. Upload a new demo GIF, or send /empty to remove it."
		}
	case gameStepConfirm:
		return fmt.Sprintf("OK, you selected %s. Are you sure you want to delete it?\n\nSend '%s' to confirm you really want to delete this game, or /cancel.",
			state.Draft[botFatherDraftGameTitle], gameDeleteConfirm)
	default:
		return "Send /help for a list of commands."
	}
}

// handleGameStep handles a text sent during a game command.
func (s *Service) handleGameStep(ctx context.Context, state domain.BotChatState, text string) botReply {
	botID, err := strconv.ParseInt(state.Draft[botFatherDraftBotID], 10, 64)
	if err != nil || botID == 0 || !s.ownsBot(ctx, state.UserID, botID) {
		s.clearState(ctx, state.UserID)
		return botReply{Text: "That bot is no longer available."}
	}
	switch state.Draft[botFatherDraftGameStep] {
	case gameStepTitle:
		if text == "" || utf8.RuneCountInString(text) > domain.BotGameMaxTitle {
			return botReply{Text: fmt.Sprintf("Sorry, the title must be 1-%d characters long. Please enter a different title.", domain.BotGameMaxTitle)}
		}
		state.Draft[botFatherDraftGameTitle] = text
		state.Draft[botFatherDraftGameStep] = gameStepDescription
	case gameStepDescription:
		if utf8.RuneCountInString(text) > domain.BotGameMaxDescription {
			return botReply{Text: fmt.Sprintf("Sorry, the description must be at most %d characters long.", domain.BotGameMaxDescription)}
		}
		if strings.EqualFold(text, "/empty") {
			text = ""
		}
		state.Draft[botFatherDraftGameDesc] = text
		state.Draft[botFatherDraftGameStep] = gameStepPhoto
	case gameStepPhoto:
		return botReply{Text: "Please upload a photo, 640x360 pixels. Send it as a photo, not as a file."}
	case gameStepAnimation:
		if strings.EqualFold(text, "/empty") {
			delete(state.Draft, botFatherDraftGameDoc)
			state.Draft[botFatherDraftGameStep] = gameStepShortName
			break
		}
		return botReply{Text: "Please upload a demo GIF or send /empty to skip this step."}
	case gameStepShortName:
		return s.finishNewGame(ctx, state, botID, text)
	case gameStepChooseGame:
		game, found, err := s.BotGameByShortName(ctx, botID, strings.TrimSpace(text))
		if err != nil {
			s.log.Error("botfather: get game", zap.Int64("bot_user_id", botID), zap.Error(err))
			return internalReply()
		}
		if !found {
			return botReply{Text: "I don't see a game with that short name. Choose one from the list, or /cancel."}
		}
		state.Draft[botFatherDraftGameID] = strconv.FormatInt(game.ID, 10)
		state.Draft[botFatherDraftGameTitle] = game.Title
		if state.Command == botFatherCmdDeleteGame {
			state.Draft[botFatherDraftGameStep] = gameStepConfirm
			if !s.saveGameState(ctx, state) {
				return internalReply()
			}
			return botReply{Text: gameStepPrompt(state), ReplyMarkup: &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupHide}}
		}
		state.Draft[botFatherDraftGameStep] = gameStepChooseField
		if !s.saveGameState(ctx, state) {
			return internalReply()
		}
		return botReply{Text: gameStepPrompt(state), ReplyMarkup: &domain.MessageReplyMarkup{
			Type: domain.MessageReplyMarkupKeyboard, Resize: true, SingleUse: true,
			Keyboard: [][]domain.MarkupButton{
				{{Type: domain.MarkupButtonText, Text: gameFieldTitle}, {Type: domain.MarkupButtonText, Text: gameFieldDescription}},
				{{Type: domain.MarkupButtonText, Text: gameFieldPhoto}, {Type: domain.MarkupButtonText, Text: gameFieldAnimation}},
			},
		}}
	case gameStepChooseField:
		switch text {
		case gameFieldTitle, gameFieldDescription, gameFieldPhoto, gameFieldAnimation:
		default:
			return botReply{Text: "Please choose one of the options below, or /cancel."}
		}
		state.Draft[botFatherDraftGameField] = text
		state.Draft[botFatherDraftGameStep] = gameStepEditValue
		if !s.saveGameState(ctx, state) {
			return internalReply()
		}
		return botReply{Text: gameStepPrompt(state), ReplyMarkup: &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupHide}}
	case gameStepEditValue:
		return s.applyGameEdit(ctx, state, botID, text, nil)
	case gameStepConfirm:
		if text != gameDeleteConfirm {
			return botReply{Text: gameStepPrompt(state)}
		}
		gameID, _ := strconv.ParseInt(state.Draft[botFatherDraftGameID], 10, 64)
		s.clearState(ctx, state.UserID)
		if err := s.DeleteBotGame(ctx, botID, gameID); err != nil {
			if errors.Is(err, domain.ErrBotGameNotFound) {
				return botReply{Text: "That game no longer exists."}
			}
			s.log.Error("botfather: delete game", zap.Int64("bot_user_id", botID), zap.Error(err))
			return internalReply()
		}
		return botReply{Text: "The game is gone. /help"}
	default:
		s.clearState(ctx, state.UserID)
		return internalReply()
	}
	if !s.saveGameState(ctx, state) {
		return internalReply()
	}
	return botReply{Text: gameStepPrompt(state)}
}

func (s *Service) ownsBot(ctx context.Context, ownerID, botID int64) bool {
	owns, err := s.OwnsBot(ctx, ownerID, botID)
	return err == nil && owns
}

// handleGameMedia handles a photo or animation sent during a game command.
// It reports false when the chat is not at a game media step.
func (s *Service) handleGameMedia(ctx context.Context, userID int64, media *domain.MessageMedia) (botReply, bool) {
	if media.IsZero() {
		return botReply{}, false
	}
	state, found, err := s.bots.GetBotChatState(ctx, domain.BotFatherUserID, userID)
	if err != nil || !found || !isBotFatherGameCommand(state.Command) || state.Step != botFatherStepValue {
		return botReply{}, false
	}
	step := state.Draft[botFatherDraftGameStep]
	field := state.Draft[botFatherDraftGameField]
	wantPhoto := step == gameStepPhoto || (step == gameStepEditValue && field == gameFieldPhoto)
	wantAnimation := step == gameStepAnimation || (step == gameStepEditValue && field == gameFieldAnimation)
	if !wantPhoto && !wantAnimation {
		return botReply{}, false
	}
	botID, err := strconv.ParseInt(state.Draft[botFatherDraftBotID], 10, 64)
	if err != nil || botID == 0 || !s.ownsBot(ctx, userID, botID) {
		s.clearState(ctx, userID)
		return botReply{Text: "That bot is no longer available."}, true
	}
	if wantPhoto {
		if media.Kind != domain.MessageMediaKindPhoto || media.Photo == nil || media.Photo.ID == 0 {
			return botReply{Text: "Please upload a photo, 640x360 pixels. Send it as a photo, not as a file."}, true
		}
		if step == gameStepEditValue {
			return s.applyGameEdit(ctx, state, botID, "", media), true
		}
		raw, err := json.Marshal(media.Photo)
		if err != nil {
			return internalReply(), true
		}
		state.Draft[botFatherDraftGamePhoto] = string(raw)
		state.Draft[botFatherDraftGameStep] = gameStepAnimation
	} else {
		if !gameAnimationMedia(media) {
			return botReply{Text: "Please upload a GIF animation, or send /empty."}, true
		}
		if step == gameStepEditValue {
			return s.applyGameEdit(ctx, state, botID, "", media), true
		}
		raw, err := json.Marshal(media.Document)
		if err != nil {
			return internalReply(), true
		}
		state.Draft[botFatherDraftGameDoc] = string(raw)
		state.Draft[botFatherDraftGameStep] = gameStepShortName
	}
	if !s.saveGameState(ctx, state) {
		return internalReply(), true
	}
	return botReply{Text: gameStepPrompt(state)}, true
}

// gameAnimationMedia reports whether media is a GIF or an MP4 animation.
func gameAnimationMedia(media *domain.MessageMedia) bool {
	if media == nil || media.Kind != domain.MessageMediaKindDocument || media.Document == nil || media.Document.ID == 0 {
		return false
	}
	mime := strings.ToLower(media.Document.MimeType)
	return mime == "image/gif" || mime == "video/mp4"
}

func (s *Service) finishNewGame(ctx context.Context, state domain.BotChatState, botID int64, shortName string) botReply {
	shortName = strings.TrimSpace(shortName)
	if !domain.ValidBotGameShortName(shortName) {
		return botReply{Text: "Sorry, this short name is invalid. It must be 3-64 characters long, start with a letter and contain only Latin letters, numbers and underscores."}
	}
	var photo domain.Photo
	if err := json.Unmarshal([]byte(state.Draft[botFatherDraftGamePhoto]), &photo); err != nil || photo.ID == 0 {
		state.Draft[botFatherDraftGameStep] = gameStepPhoto
		if !s.saveGameState(ctx, state) {
			return internalReply()
		}
		return botReply{Text: gameStepPrompt(state)}
	}
	game := domain.BotGame{
		BotUserID: botID, ShortName: shortName,
		Title: state.Draft[botFatherDraftGameTitle], Description: state.Draft[botFatherDraftGameDesc],
		Photo: &photo, CreatedAt: int(s.now().Unix()),
	}
	if raw := state.Draft[botFatherDraftGameDoc]; raw != "" {
		var doc domain.Document
		if err := json.Unmarshal([]byte(raw), &doc); err == nil && doc.ID != 0 {
			game.Document = &doc
		}
	}
	accessHash, err := randomInt64()
	if err != nil || accessHash == 0 {
		accessHash = s.now().UnixNano() | 1
	}
	game.AccessHash = accessHash
	created, err := s.CreateBotGame(ctx, game)
	switch {
	case errors.Is(err, domain.ErrBotGameShortNameOccupied):
		return botReply{Text: "Sorry, this short name is already taken by another game of this bot. Please choose a different one."}
	case errors.Is(err, domain.ErrBotGamesTooMany):
		s.clearState(ctx, state.UserID)
		return botReply{Text: fmt.Sprintf("Sorry, a bot can have at most %d games.", domain.MaxBotGamesPerBot)}
	case err != nil:
		s.log.Error("botfather: create game", zap.Int64("bot_user_id", botID), zap.Error(err))
		return internalReply()
	}
	s.clearState(ctx, state.UserID)
	username := state.Draft[botFatherDraftBotUsername]
	return botReply{Text: fmt.Sprintf("Done! Congratulations on your new game. You will find it at %s. To send it, use the Bot API method sendGame with game_short_name %q. To edit your game, use /editgame.",
		s.gameLink(username, created.ShortName), created.ShortName)}
}

func (s *Service) applyGameEdit(ctx context.Context, state domain.BotChatState, botID int64, text string, media *domain.MessageMedia) botReply {
	gameID, _ := strconv.ParseInt(state.Draft[botFatherDraftGameID], 10, 64)
	game, found, err := s.BotGameByID(ctx, gameID)
	if err != nil {
		s.log.Error("botfather: get game", zap.Int64("bot_user_id", botID), zap.Error(err))
		return internalReply()
	}
	if !found || game.BotUserID != botID {
		s.clearState(ctx, state.UserID)
		return botReply{Text: "That game no longer exists."}
	}
	switch state.Draft[botFatherDraftGameField] {
	case gameFieldTitle:
		if text == "" || utf8.RuneCountInString(text) > domain.BotGameMaxTitle {
			return botReply{Text: fmt.Sprintf("Sorry, the title must be 1-%d characters long.", domain.BotGameMaxTitle)}
		}
		game.Title = text
	case gameFieldDescription:
		if utf8.RuneCountInString(text) > domain.BotGameMaxDescription {
			return botReply{Text: fmt.Sprintf("Sorry, the description must be at most %d characters long.", domain.BotGameMaxDescription)}
		}
		game.Description = text
	case gameFieldPhoto:
		if media == nil || media.Photo == nil {
			return botReply{Text: "Please upload a photo, 640x360 pixels. Send it as a photo, not as a file."}
		}
		game.Photo = domain.ClonePhotoPtr(media.Photo)
	case gameFieldAnimation:
		switch {
		case media != nil && media.Document != nil:
			doc := domain.CloneDocument(*media.Document)
			game.Document = &doc
		case strings.EqualFold(text, "/empty"):
			game.Document = nil
		default:
			return botReply{Text: "Please upload a GIF animation, or send /empty to remove it."}
		}
	default:
		s.clearState(ctx, state.UserID)
		return internalReply()
	}
	game.UpdatedAt = int(s.now().Unix())
	if _, err := s.UpdateBotGame(ctx, game); err != nil {
		s.log.Error("botfather: update game", zap.Int64("bot_user_id", botID), zap.Error(err))
		return internalReply()
	}
	s.clearState(ctx, state.UserID)
	return botReply{Text: "Success! Game updated. /help"}
}

// respondAsBotFatherMessage is respondAsBotFather for a message that may
// carry media: a photo or animation during a game command is taken by the
// game steps, anything else goes through the text flow.
func (s *Service) respondAsBotFatherMessage(userID int64, msg domain.Message) {
	if msg.Media.IsZero() {
		s.respondAsBotFather(userID, msg.Body)
		return
	}
	mu := s.serviceBotReplyLock(domain.BotFatherUserID, userID)
	mu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	reply, handled := s.handleGameMedia(ctx, userID, msg.Media)
	if !handled {
		reply = s.handleBotFather(ctx, userID, msg.Body)
	}
	s.sendServiceBotReply(ctx, domain.BotFatherUserID, userID, reply)
	cancel()
	mu.Unlock()
}
