package bots

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Shared pieces of the built-in bots' inline menus (@premiumbot's menu in
// premiumbot_menu.go, @BotFather's /mybots in botfather_menu.go): one message
// whose text and inline keyboard are edited in place on every button tap.
//
// The RPC edge answers taps on a built-in bot's message synchronously through
// OnCallbackQuery (rpc.ServiceBotCallbacks); before that it has already checked
// that the tapped message is in the tapper's own box, is from the bot, and that
// the callback data really is one of that message's buttons.

// serviceBotMenuEditMaxAge: a menu message older than this is not edited in
// place (it has long scrolled out of view); the tap posts a new page instead.
const serviceBotMenuEditMaxAge = 48 * time.Hour

// serviceBotMenuStaleText is the toast for a button of an older menu layout
// (another version segment, a page that no longer exists) or data nobody
// rendered; the menu is refreshed to its start page together with it.
const serviceBotMenuStaleText = "This menu is out of date. Here is the current one."

// menuText builds message text together with its entities, tracking the
// UTF-16 offsets Telegram entities are measured in.
type menuText struct {
	b    strings.Builder
	ents []domain.MessageEntity
	off  int
}

func (t *menuText) plain(s string) {
	t.b.WriteString(s)
	_, n := utf16Range(s, 0, len(s))
	t.off += n
}

func (t *menuText) styled(s string, typ domain.MessageEntityType) {
	start := t.off
	t.plain(s)
	if t.off > start {
		t.ents = append(t.ents, domain.MessageEntity{Type: typ, Offset: start, Length: t.off - start})
	}
}

func (t *menuText) bold(s string)    { t.styled(s, domain.MessageEntityBold) }
func (t *menuText) italic(s string)  { t.styled(s, domain.MessageEntityItalic) }
func (t *menuText) code(s string)    { t.styled(s, domain.MessageEntityCode) }
func (t *menuText) mention(s string) { t.styled(s, domain.MessageEntityMention) }

// link adds s as a text link to rawURL.
func (t *menuText) link(s, rawURL string) {
	start := t.off
	t.plain(s)
	if t.off > start {
		t.ents = append(t.ents, domain.MessageEntity{Type: domain.MessageEntityTextURL, Offset: start, Length: t.off - start, URL: rawURL})
	}
}

func (t *menuText) reply(markup *domain.MessageReplyMarkup) botReply {
	return botReply{Text: t.b.String(), Entities: append([]domain.MessageEntity(nil), t.ents...), ReplyMarkup: markup}
}

func menuCallbackButton(text, data string) domain.MarkupButton {
	return domain.MarkupButton{Type: domain.MarkupButtonCallback, Text: text, Data: []byte(data)}
}

func menuKeyboard(rows ...[]domain.MarkupButton) *domain.MessageReplyMarkup {
	return &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: rows}
}

// allowServiceBotMenu rate-limits menu taps of one user on one built-in bot.
// Menu navigation is cheaper and naturally faster than a form dialog, so it
// gets twice the @verifybot dialog budget under the bot's own key.
func (s *Service) allowServiceBotMenu(ctx context.Context, botUserID, userID int64) (bool, int) {
	if s == nil || s.dialogLimiter == nil || s.dialogRateLimit <= 0 || s.dialogRateWindow <= 0 {
		return true, 0
	}
	key := fmt.Sprintf("bot-dialog:%d:%d", botUserID, userID)
	allowed, retryAfter, err := s.dialogLimiter.Allow(ctx, key, s.dialogRateLimit*2, s.dialogRateWindow)
	if err != nil {
		s.log.Warn("service bot menu: rate limit check failed", zap.Int64("bot_user_id", botUserID), zap.Int64("user_id", userID), zap.Error(err))
		return true, 0
	}
	return allowed, retryAfter
}

// showServiceBotMenuPage edits the bot's menu message msgID (an id in the
// bot's own message box, as BotCallbackQuery.MessageID carries it) to page.
// When that message is gone, is not a plain menu message, or is older than
// serviceBotMenuEditMaxAge, page is posted as a new message instead.
func (s *Service) showServiceBotMenuPage(ctx context.Context, botUserID, userID int64, msgID int, page botReply) {
	if s.editServiceBotMenu(ctx, botUserID, userID, msgID, page) {
		return
	}
	s.sendServiceBotReply(ctx, botUserID, userID, page)
}

func (s *Service) editServiceBotMenu(ctx context.Context, botUserID, userID int64, msgID int, page botReply) bool {
	if s.messages == nil || msgID <= 0 || page.Text == "" || page.Media != nil {
		return false
	}
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: userID}
	list, err := s.messages.GetByIDs(ctx, botUserID, []int{msgID})
	if err != nil {
		s.log.Warn("service bot menu: load menu message", zap.Int64("bot_user_id", botUserID), zap.Int64("user_id", userID), zap.Int("msg_id", msgID), zap.Error(err))
		return false
	}
	var current domain.Message
	for _, m := range list.Messages {
		if m.ID == msgID {
			current = m
			break
		}
	}
	if current.ID == 0 || current.Peer != peer || current.From.ID != botUserID || !current.Media.IsZero() {
		return false
	}
	now := s.now()
	if time.Unix(int64(current.Date), 0).Before(now.Add(-serviceBotMenuEditMaxAge)) {
		return false
	}
	markup := page.ReplyMarkup
	if err := domain.ValidateReplyMarkup(markup); err != nil {
		s.log.Error("service bot menu: invalid menu markup", zap.Int64("bot_user_id", botUserID), zap.Int64("user_id", userID), zap.Error(err))
		markup = nil
	}
	if markup.IsZero() {
		markup = nil
	}
	entities := serviceBotReplyEntities(page.Text, page.Entities)
	if current.Body == page.Text && reflect.DeepEqual(current.ReplyMarkup, markup) && equalMenuEntities(current.Entities, entities) {
		return true // already showing this page
	}
	_, err = s.messages.EditMessage(ctx, domain.EditMessageRequest{
		OwnerUserID:    botUserID,
		Peer:           peer,
		ID:             msgID,
		Message:        page.Text,
		Entities:       entities,
		EditDate:       int(now.Unix()),
		HideEdited:     true,
		SetReplyMarkup: true,
		ReplyMarkup:    markup,
		SetRichMessage: true,
	})
	if err == nil || errors.Is(err, domain.ErrMessageNotModified) {
		return true
	}
	s.log.Warn("service bot menu: edit menu in place", zap.Int64("bot_user_id", botUserID), zap.Int64("user_id", userID), zap.Int("msg_id", msgID), zap.Error(err))
	return false
}

func equalMenuEntities(a, b []domain.MessageEntity) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}
