package rpc

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// Bot API wave 2, "msgs" area: forwardMessage(s), copyMessage(s),
// sendMediaGroup, sendPoll / stopPoll, sendDice, editMessageMedia,
// editMessageLiveLocation / stopMessageLiveLocation and setMessageReaction.
// Every new message goes through botAPIDeliver, so the private-recipient
// check, thread/reply handling and update delivery stay the ones of the other
// send methods; edits go through the same durable edit paths as
// editMessageCaption.

// Error codes of this file that internal/botapi maps to Telegram's texts.
const (
	botAPIErrForwardRestricted = "CHAT_FORWARDS_RESTRICTED" // message can't be forwarded / copied (protected content)
	botAPIErrCopyForbidden     = "MESSAGE_COPY_FORBIDDEN"   // message can't be copied (service, invoice, giveaway, ...)
	botAPIErrMediaGroupInvalid = "MEDIA_GROUPED_INVALID"    // album mixes kinds that can't be grouped
	botAPIErrMediaGroupSize    = "MEDIA_GROUP_SIZE_INVALID" // album needs 2-10 items
	botAPIErrPollClosed        = "MESSAGE_POLL_CLOSED"      // poll has already been closed
	botAPIErrPublicPollChannel = "BROADCAST_PUBLIC_VOTERS_FORBIDDEN"
	botAPIErrPrevMediaInvalid  = "MEDIA_PREV_INVALID" // the message has no media that can be replaced
	botAPIErrEditExpired       = "MESSAGE_EDIT_TIME_EXPIRED"
	botAPIErrReactionInvalid   = "REACTION_INVALID"
	botAPIErrReactionsTooMany  = "REACTIONS_TOO_MANY"
	botAPIMaxMediaGroupItems   = 10
	botAPIMinMediaGroupItems   = 2
	botAPIMaxForwardMessageIDs = 100
)

// botAPIMsgsRPCErr turns an MTProto error of a reused handler into its bare code
// (MEDIA_INVALID, REACTION_INVALID, ...), which the Bot API layer maps.
func botAPIMsgsRPCErr(err error) error {
	if err == nil {
		return nil
	}
	if rpcErr, ok := tgerr.As(err); ok && rpcErr.Type != "" {
		return errors.New(rpcErr.Type)
	}
	return err
}

// botAPIDocumentThumbnail is the uploaded thumbnail of a new file of a kind
// that has one in the Bot API (Telegram ignores it for file_id and URL sends).
func botAPIDocumentThumbnail(kind string, file domain.BotAPIFileInput) []byte {
	if len(file.Bytes) == 0 || len(file.Thumbnail) == 0 {
		return nil
	}
	switch kind {
	case "document", "audio", "video", "animation", "video_note":
		return file.Thumbnail
	}
	return nil
}

// botAPIApplyVideoCover stores cover and start_timestamp of a video on its
// media, as messageMediaDocument.video_cover / video_timestamp.
func (r *Router) botAPIApplyVideoCover(ctx context.Context, botID int64, kind string, file domain.BotAPIFileInput, media *domain.MessageMedia) error {
	if kind != "video" || media == nil {
		return nil
	}
	if file.StartTimestamp > 0 {
		media.VideoTimestamp = file.StartTimestamp
	}
	if file.Cover == nil {
		return nil
	}
	cover, err := r.botAPIMedia(ctx, botID, "photo", file.Cover.LocationKey, file.Cover.RemoteURL, file.Cover.FileName, file.Cover.MimeType, file.Cover.Bytes)
	if err != nil {
		return err
	}
	media.VideoCover = cover.Photo
	return nil
}

// botAPISourceMessage is one message a bot forwards or copies, as the bot
// sees it.
type botAPISourceMessage struct {
	id        int
	source    forwardSource
	groupedID int64
	date      int
	// failure is why the message can't be forwarded: missing, protected or
	// a service message. Nil means it can be used.
	failure error
}

// botAPILoadSourceMessages reads the messages of from_chat_id the bot may
// forward. Each id gets its own verdict, so forwardMessages can skip the ones
// that can't be forwarded as Telegram does.
func (r *Router) botAPILoadSourceMessages(ctx context.Context, botID int64, from domain.Peer, ids []int) ([]botAPISourceMessage, error) {
	out := make([]botAPISourceMessage, 0, len(ids))
	switch from.Type {
	case domain.PeerTypeUser:
		if r.deps.Messages == nil {
			return nil, errors.New("CHAT_ID_INVALID")
		}
		if from.ID != botID && r.deps.Users != nil {
			if _, found, err := r.deps.Users.ByID(ctx, botID, from.ID); err != nil {
				return nil, err
			} else if !found {
				return nil, errors.New("CHAT_ID_INVALID")
			}
		}
		list, err := r.deps.Messages.GetMessages(ctx, botID, ids)
		if err != nil {
			return nil, errors.New("MESSAGE_ID_INVALID")
		}
		byID := make(map[int]domain.Message, len(list.Messages))
		for _, msg := range list.Messages {
			byID[msg.ID] = msg
		}
		for _, id := range ids {
			item := botAPISourceMessage{id: id}
			msg, ok := byID[id]
			switch {
			case !ok || msg.Peer != from:
				item.failure = errors.New("MESSAGE_ID_INVALID")
			case msg.Media != nil && msg.Media.Kind == domain.MessageMediaKindService,
				msg.Body == "" && msg.Media.IsZero() && msg.RichMessage == nil:
				item.failure = errors.New("MESSAGE_ID_INVALID")
			default:
				sources, err := r.forwardSourcesFromPrivateMessages(ctx, botID, from, []int{id}, []domain.Message{msg})
				switch {
				case errors.Is(err, domain.ErrChatForwardsRestricted):
					item.failure = errors.New(botAPIErrForwardRestricted)
				case err != nil || len(sources) != 1:
					item.failure = errors.New("MESSAGE_ID_INVALID")
				default:
					item.source, item.groupedID, item.date = sources[0], msg.GroupedID, msg.Date
				}
			}
			out = append(out, item)
		}
		return out, nil
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return nil, errors.New("CHAT_ID_INVALID")
		}
		history, err := r.botAPIForwardSourceChannelMessages(ctx, botID, from.ID, ids) // wave3-small
		if err != nil {
			if mapped, ok := r.botAPIChannelAccessErr(ctx, from.ID, err); ok {
				return nil, mapped
			}
			return nil, errors.New("CHAT_ID_INVALID")
		}
		byID := make(map[int]domain.ChannelMessage, len(history.Messages))
		for _, msg := range history.Messages {
			byID[msg.ID] = msg
		}
		for _, id := range ids {
			item := botAPISourceMessage{id: id}
			msg, ok := byID[id]
			switch {
			case !ok:
				item.failure = errors.New("MESSAGE_ID_INVALID")
			case msg.Action != nil || (msg.Body == "" && msg.Media.IsZero() && msg.RichMessage == nil):
				item.failure = errors.New("MESSAGE_ID_INVALID")
			case msg.NoForwards || history.Channel.NoForwards:
				item.failure = errors.New(botAPIErrForwardRestricted)
			default:
				// Same forward header as messages.forwardMessages (forwardSources).
				forward := cloneDomainMessageForward(msg.Forward)
				fromPeer := msg.From
				if fromPeer.ID == 0 && msg.SenderUserID != 0 {
					fromPeer = domain.Peer{Type: domain.PeerTypeUser, ID: msg.SenderUserID}
				}
				if msg.Post {
					fromPeer = domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID}
				}
				if forward == nil {
					forward = &domain.MessageForward{From: fromPeer, Date: msg.Date}
					if fromPeer.Type == domain.PeerTypeChannel {
						forward.ChannelPost = msg.ID
					}
					r.applyForwardAuthorPrivacy(ctx, botID, forward)
				}
				item.source = forwardSource{
					body: msg.Body, entities: append([]domain.MessageEntity(nil), msg.Entities...),
					media: msg.Media, forward: forward, from: fromPeer, date: msg.Date,
				}
				item.groupedID, item.date = msg.GroupedID, msg.Date
			}
			out = append(out, item)
		}
		return out, nil
	default:
		return nil, errors.New("CHAT_ID_INVALID")
	}
}

// botAPIAlbumGroups gives every album that has at least two messages in the
// batch a new grouped id, so forwarded or copied albums stay albums.
func botAPIAlbumGroups(items []botAPISourceMessage) map[int64]int64 {
	counts := make(map[int64]int)
	for _, item := range items {
		if item.failure == nil && item.groupedID != 0 {
			counts[item.groupedID]++
		}
	}
	out := make(map[int64]int64)
	for old, count := range counts {
		if count >= 2 {
			out[old] = randomNonZeroInt64()
		}
	}
	return out
}

// botAPISortedMessageIDs sorts and de-duplicates message ids (Telegram wants
// them in increasing order and sends them in that order).
func botAPISortedMessageIDs(ids []int) ([]int, error) {
	if len(ids) == 0 || len(ids) > botAPIMaxForwardMessageIDs {
		return nil, errors.New(botAPIErrMessageIDsInvalid)
	}
	out := append([]int(nil), ids...)
	sort.Ints(out)
	unique := out[:0]
	for i, id := range out {
		if id <= 0 || id > domain.MaxMessageBoxID {
			return nil, errors.New(botAPIErrMessageIDsInvalid)
		}
		if i > 0 && id == out[i-1] {
			continue
		}
		unique = append(unique, id)
	}
	return unique, nil
}

// BotAPIForwardMessages implements forwardMessage (one id, failures are
// errors) and forwardMessages (failures are skipped). Protected content
// (protect_content, a protected chat or a chat with forwarding restricted) is
// refused like Telegram does.
func (r *Router) BotAPIForwardMessages(ctx context.Context, botID, chatID, fromChatID int64, messageIDs []int, skipFailures bool, videoStartTimestamp int, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	return r.botAPIResendMessages(ctx, botID, chatID, fromChatID, messageIDs, skipFailures, false, domain.BotAPICopyOptions{VideoStartTimestamp: videoStartTimestamp}, nil, opts)
}

// BotAPICopyMessages implements copyMessage and copyMessages: the content is
// sent again without a forward header; polls become new polls and dice are
// thrown again, as in TDLib.
func (r *Router) BotAPICopyMessages(ctx context.Context, botID, chatID, fromChatID int64, messageIDs []int, skipFailures bool, copyOpts domain.BotAPICopyOptions, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	return r.botAPIResendMessages(ctx, botID, chatID, fromChatID, messageIDs, skipFailures, true, copyOpts, replyMarkup, opts)
}

func (r *Router) botAPIResendMessages(ctx context.Context, botID, chatID, fromChatID int64, messageIDs []int, skipFailures, copyMode bool, copyOpts domain.BotAPICopyOptions, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	if r == nil || botID == 0 {
		return nil, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	from, ok := botAPIPeerFromChatID(fromChatID)
	if !ok {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	ids, err := botAPISortedMessageIDs(messageIDs)
	if err != nil {
		return nil, err
	}
	if replyMarkup != nil {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return nil, replyMarkupErr(err)
		}
		if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
			return nil, err
		}
	}
	if peer.Type == domain.PeerTypeUser && r.deps.Messages != nil {
		if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
			return nil, err
		}
	}
	sources, err := r.botAPILoadSourceMessages(ctx, botID, from, ids)
	if err != nil {
		return nil, err
	}
	groups := botAPIAlbumGroups(sources)
	sent := make([]domain.Message, 0, len(sources))
	for i, item := range sources {
		if item.failure == nil {
			if err := r.checkMessageTextPolicy(ctx, "messages.forwardMessages", item.source.body); err != nil {
				item.failure = botAPIMsgsRPCErr(err)
			}
		}
		var out botAPIOutgoing
		if item.failure == nil {
			if copyMode {
				out, item.failure = r.botAPICopyContent(ctx, botID, peer, item, copyOpts)
			} else {
				out = botAPIOutgoing{text: item.source.body, entities: item.source.entities, media: item.source.media, forward: item.source.forward}
				if copyOpts.VideoStartTimestamp > 0 {
					out.media = botAPIMediaWithStart(out.media, copyOpts.VideoStartTimestamp)
				}
			}
		}
		if item.failure != nil {
			if skipFailures {
				continue
			}
			return nil, item.failure
		}
		out.groupedID = groups[item.groupedID]
		itemOpts := opts
		if i > 0 && len(sent) > 0 {
			itemOpts.EffectID = 0
		}
		var markup *domain.MessageReplyMarkup
		if copyMode {
			markup = replyMarkup
		}
		msg, err := r.botAPIDeliver(ctx, botID, peer, out, markup, itemOpts)
		if err != nil {
			return nil, err
		}
		sent = append(sent, msg)
	}
	if len(sent) == 0 {
		return nil, errors.New("MESSAGE_ID_INVALID")
	}
	return sent, nil
}

// botAPIMediaWithStart returns a copy of a video media with a new
// start timestamp; other media are returned unchanged.
func botAPIMediaWithStart(media *domain.MessageMedia, start int) *domain.MessageMedia {
	if media == nil || media.Kind != domain.MessageMediaKindDocument || !media.Video || media.Round {
		return media
	}
	copied := *media
	copied.VideoTimestamp = start
	return &copied
}

// botAPICopyContent builds the content of a copy: the same text or media
// without the forward header, with the caption replaced or removed. Service
// messages, invoices and giveaways can't be copied; a quiz can only be copied
// by its creator (the only one who knows the right answer).
func (r *Router) botAPICopyContent(ctx context.Context, botID int64, peer domain.Peer, item botAPISourceMessage, copyOpts domain.BotAPICopyOptions) (botAPIOutgoing, error) {
	src := item.source
	out := botAPIOutgoing{text: src.body, entities: append([]domain.MessageEntity(nil), src.entities...)}
	if src.media != nil && !src.media.IsZero() {
		media := *src.media
		switch {
		case media.Kind == domain.MessageMediaKindService, media.Kind == domain.MessageMediaKindGiveaway,
			media.Kind == domain.MessageMediaKindInvoice, media.ProductInvoice != nil, media.PremiumInvoice != nil,
			media.Kind == domain.MessageMediaKindPaidMedia, // wave3-paidmedia: paid media can't be copied
			media.Kind == domain.MessageMediaKindWidget: // wave4-content: nor widgets (Bot API 10.4)
			return botAPIOutgoing{}, errors.New(botAPIErrCopyForbidden)
		case media.Kind == domain.MessageMediaKindPoll:
			poll, err := r.botAPICopyPoll(ctx, botID, media.Poll)
			if err != nil {
				return botAPIOutgoing{}, err
			}
			media = *poll
		case media.Kind == domain.MessageMediaKindDice && media.Dice != nil:
			dice, err := r.resolveInputMedia(ctx, botID, &tg.InputMediaDice{Emoticon: media.Dice.Emoticon})
			if err != nil {
				return botAPIOutgoing{}, botAPIMsgsRPCErr(err)
			}
			media = *dice
		}
		captionable := media.Kind == domain.MessageMediaKindPhoto || media.Kind == domain.MessageMediaKindDocument
		if captionable {
			switch {
			case copyOpts.SetCaption:
				out.text, out.entities = copyOpts.Caption, append([]domain.MessageEntity(nil), copyOpts.Entities...)
			case copyOpts.RemoveCaption:
				out.text, out.entities = "", nil
			}
			if copyOpts.SetInvertMedia {
				media.InvertMedia = copyOpts.InvertMedia && out.text != ""
			}
			if copyOpts.VideoStartTimestamp > 0 && media.Video && !media.Round {
				media.VideoTimestamp = copyOpts.VideoStartTimestamp
			}
		}
		out.media = &media
	}
	if out.text == "" && out.media.IsZero() {
		return botAPIOutgoing{}, errors.New(botAPIErrCopyForbidden)
	}
	if utf8.RuneCountInString(out.text) > domain.MaxMessageTextLength {
		return botAPIOutgoing{}, errors.New("MESSAGE_TOO_LONG")
	}
	// The copy is the bot's own message: its custom emoji follow the bot's
	// rights, as in any other send.
	entities, err := r.gateCustomEmojiDomainEntities(ctx, botID, peer, out.entities)
	if err != nil {
		return botAPIOutgoing{}, err
	}
	out.entities = entities
	return out, nil
}

// botAPICopyPoll creates a new poll with the question and options of poll.
func (r *Router) botAPICopyPoll(ctx context.Context, botID int64, poll *domain.MessagePoll) (*domain.MessageMedia, error) {
	if poll == nil || r.deps.Polls == nil {
		return nil, errors.New(botAPIErrCopyForbidden)
	}
	input := &tg.InputMediaPoll{Poll: tg.Poll{
		Question:              tgTextWithEntities(poll.Question, poll.QuestionEntities),
		PublicVoters:          poll.PublicVoters,
		MultipleChoice:        poll.MultipleChoice,
		Quiz:                  poll.Quiz,
		RevotingDisabled:      poll.RevotingDisabled,
		ShuffleAnswers:        poll.ShuffleAnswers,
		HideResultsUntilClose: poll.HideResultsUntilClose,
	}}
	for _, answer := range poll.Answers {
		in := &tg.InputPollAnswer{Text: tgTextWithEntities(answer.Text, answer.Entities)}
		if media := tgInputMediaForStoredMedia(answer.Media); media != nil {
			in.SetMedia(media)
		}
		input.Poll.Answers = append(input.Poll.Answers, in)
	}
	if poll.ClosePeriod >= domain.MinPollClosePeriod && poll.ClosePeriod <= domain.MaxPollClosePeriod {
		input.Poll.SetClosePeriod(poll.ClosePeriod)
	}
	if media := tgInputMediaForStoredMedia(poll.AttachedMedia); media != nil {
		input.SetAttachedMedia(media)
	}
	if poll.Quiz {
		def, found, err := r.deps.Polls.GetPollDefinition(ctx, poll.ID)
		if err != nil {
			return nil, err
		}
		// Only the creator knows the correct answer of a quiz (Bot API:
		// "a quiz poll can be copied only if the value of the field
		// correct_option_id is known to the bot").
		if !found || def.CreatorUserID != botID || len(def.CorrectOptions) == 0 {
			return nil, errors.New(botAPIErrCopyForbidden)
		}
		var correct []int
		for index, answer := range poll.Answers {
			for _, option := range def.CorrectOptions {
				if string(option) == string(answer.Option) {
					correct = append(correct, index)
				}
			}
		}
		input.SetCorrectAnswers(correct)
		if def.Solution != "" {
			input.SetSolution(def.Solution)
			if len(def.SolutionEntities) > 0 {
				input.SetSolutionEntities(tgMessageEntities(def.SolutionEntities))
			}
		}
	}
	media, err := r.resolveInputMedia(ctx, botID, input)
	if err != nil {
		return nil, botAPIMsgsRPCErr(err)
	}
	return media, nil
}

// tgInputMediaForStoredMedia references a stored photo or document again
// (poll answer media of a copied poll, inline media edits).
func tgInputMediaForStoredMedia(media *domain.MessageMedia) tg.InputMediaClass {
	if media == nil {
		return nil
	}
	switch {
	case media.Kind == domain.MessageMediaKindPhoto && media.Photo != nil:
		return &tg.InputMediaPhoto{ID: &tg.InputPhoto{ID: media.Photo.ID, AccessHash: media.Photo.AccessHash, FileReference: media.Photo.FileReference}, Spoiler: media.Spoiler}
	case media.Kind == domain.MessageMediaKindDocument && media.Document != nil:
		return &tg.InputMediaDocument{ID: &tg.InputDocument{ID: media.Document.ID, AccessHash: media.Document.AccessHash, FileReference: media.Document.FileReference}, Spoiler: media.Spoiler}
	}
	return nil
}

// botAPIMediaGroupClass is how sendMediaGroup groups kinds: photos and videos
// mix; documents and audio only group with their own kind.
func botAPIMediaGroupClass(kind string) string {
	switch kind {
	case "photo", "video":
		return "visual"
	case "document", "audio":
		return kind
	}
	return ""
}

// BotAPISendMediaGroup implements sendMediaGroup: 2-10 photos/videos, or
// documents, or audio files, sent as one album (a shared grouped id).
func (r *Router) BotAPISendMediaGroup(ctx context.Context, botID, chatID int64, items []domain.BotAPIMediaGroupItem, opts domain.BotAPISendOptions) ([]domain.Message, error) {
	if r == nil || botID == 0 || r.deps.Files == nil {
		return nil, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	// wave3-small: one item is a valid album, as in Telegram.
	if len(items) == 0 {
		return nil, errors.New(botAPIErrMediaGroupEmpty)
	}
	if len(items) > botAPIMaxMediaGroupItems {
		return nil, errors.New(botAPIErrMediaGroupTooMany)
	}
	class := ""
	for _, item := range items {
		itemClass := botAPIMediaGroupClass(item.Kind)
		if itemClass == "" || (class != "" && itemClass != class) {
			return nil, errors.New(botAPIErrMediaGroupInvalid)
		}
		class = itemClass
		if utf8.RuneCountInString(item.Caption) > domain.BotCaptionLengthLimit() {
			return nil, errors.New("MEDIA_CAPTION_TOO_LONG")
		}
	}
	if opts.EffectID != 0 && (peer.Type != domain.PeerTypeUser || r.messageEffectInvalid(ctx, opts.EffectID)) {
		return nil, effectIDInvalidErr()
	}
	// Refuse a private recipient before fetching or storing any media.
	if peer.Type == domain.PeerTypeUser && r.deps.Messages != nil {
		if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
			return nil, err
		}
	}
	outgoing := make([]botAPIOutgoing, 0, len(items))
	for _, item := range items {
		media, err := r.botAPIFileMedia(ctx, botID, item.Kind, item.File, domain.BotAPIFileInput{})
		if err != nil {
			return nil, err
		}
		if item.Kind == "photo" || item.Kind == "video" {
			media.Spoiler = item.Spoiler
			media.InvertMedia = item.InvertMedia && item.Caption != ""
		}
		entities := r.augmentBotAPIAutoEntities(item.Caption, item.Entities)
		if entities, err = r.gateCustomEmojiDomainEntities(ctx, botID, peer, entities); err != nil {
			return nil, err
		}
		outgoing = append(outgoing, botAPIOutgoing{text: item.Caption, entities: entities, media: media})
	}
	groupedID := randomNonZeroInt64()
	sent := make([]domain.Message, 0, len(outgoing))
	for i, out := range outgoing {
		out.groupedID = groupedID
		itemOpts := opts
		if i > 0 {
			itemOpts.EffectID = 0
		}
		msg, err := r.botAPIDeliver(ctx, botID, peer, out, nil, itemOpts)
		if err != nil {
			return nil, err
		}
		sent = append(sent, msg)
	}
	return sent, nil
}

// BotAPISendDice implements sendDice: the value is thrown by the server, as
// in Telegram (messages.sendMedia inputMediaDice).
func (r *Router) BotAPISendDice(ctx context.Context, botID, chatID int64, emoji string, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	if strings.TrimSpace(emoji) == "" {
		emoji = "\U0001F3B2"
	}
	if _, ok := diceValueSides(normalizeDiceEmoticon(emoji)); !ok {
		return domain.Message{}, errors.New("EMOTICON_INVALID")
	}
	media, err := r.resolveInputMedia(ctx, botID, &tg.InputMediaDice{Emoticon: emoji})
	if err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	return r.botAPISendBuiltMedia(ctx, botID, chatID, media, "", nil, replyMarkup, opts)
}

// botAPISendBuiltMedia sends server-built media (dice, poll) with optional
// text through botAPIDeliver.
func (r *Router) botAPISendBuiltMedia(ctx context.Context, botID, chatID int64, media *domain.MessageMedia, text string, entities []domain.MessageEntity, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
		return domain.Message{}, replyMarkupErr(err)
	}
	if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
		return domain.Message{}, err
	}
	if text != "" {
		entities = r.augmentBotAPIAutoEntities(text, entities)
		var err error
		if entities, err = r.gateCustomEmojiDomainEntities(ctx, botID, peer, entities); err != nil {
			return domain.Message{}, err
		}
	}
	return r.botAPIDeliver(ctx, botID, peer, botAPIOutgoing{text: text, entities: entities, media: media}, replyMarkup, opts)
}

// BotAPISendPoll implements sendPoll through the same poll pipeline as
// messages.sendMedia(inputMediaPoll): the poll row with the quiz answer and
// explanation is stored server-side, the message carries the safe snapshot.
// Votes and closing then reach clients through the normal poll updates.
func (r *Router) BotAPISendPoll(ctx context.Context, botID, chatID int64, input domain.BotAPIPollInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if r.deps.Polls == nil {
		return domain.Message{}, errors.New("MEDIA_INVALID")
	}
	if !input.Anonymous && peer.Type == domain.PeerTypeChannel && r.deps.Channels != nil {
		if view, err := r.deps.Channels.GetChannel(ctx, botID, peer.ID); err == nil && view.Channel.Broadcast && !view.Channel.Megagroup {
			return domain.Message{}, errors.New(botAPIErrPublicPollChannel)
		}
	}
	// Refuse a private recipient before a poll row is created.
	if peer.Type == domain.PeerTypeUser && r.deps.Messages != nil {
		if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
			return domain.Message{}, err
		}
	}
	wire := &tg.InputMediaPoll{Poll: tg.Poll{
		Question:       tgTextWithEntities(input.Question, input.QuestionEntities),
		PublicVoters:   !input.Anonymous,
		MultipleChoice: input.MultipleAnswer,
		Quiz:           input.Quiz,
	}}
	for _, option := range input.Options {
		wire.Poll.Answers = append(wire.Poll.Answers, &tg.InputPollAnswer{Text: tgTextWithEntities(option.Text, option.Entities)})
	}
	if input.OpenPeriod > 0 {
		wire.Poll.SetClosePeriod(input.OpenPeriod)
	} else if input.CloseDate > 0 {
		wire.Poll.SetCloseDate(input.CloseDate)
	}
	if input.Quiz {
		wire.SetCorrectAnswers(append([]int(nil), input.CorrectOptionIDs...))
		if input.Explanation != "" {
			wire.SetSolution(input.Explanation)
			if len(input.ExplanationEntities) > 0 {
				wire.SetSolutionEntities(tgMessageEntities(input.ExplanationEntities))
			}
		}
	}
	media, err := r.resolveInputMedia(ctx, botID, wire)
	if err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	msg, err := r.botAPISendBuiltMedia(ctx, botID, chatID, media, input.Description, input.DescriptionEntities, replyMarkup, opts)
	if err != nil || !input.Closed {
		return msg, err
	}
	// is_closed: Telegram sends the poll already closed.
	closed, err := r.botAPIClosePoll(ctx, botID, peer, msg.ID)
	if err != nil {
		return msg, nil
	}
	if closed != nil {
		msg.Media = closed
	}
	return msg, nil
}

// BotAPIStopPoll implements stopPoll: the bot closes a poll it sent (only the
// creator can), optionally replacing the inline keyboard, and gets the final
// poll. Voters see it closed through the normal poll updates.
func (r *Router) BotAPIStopPoll(ctx context.Context, botID, chatID int64, messageID int, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	target, err := r.botAPILoadEditTarget(ctx, botID, peer, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	if target.media == nil || target.media.Kind != domain.MessageMediaKindPoll || target.media.Poll == nil {
		return domain.Message{}, errors.New(botAPIErrMessagePollNotFound) // wave3-small
	}
	if r.deps.Polls != nil {
		// Closing is idempotent in the store; Telegram refuses a second stop.
		if def, found, err := r.deps.Polls.GetPollDefinition(ctx, target.media.Poll.ID); err == nil && found {
			if def.CreatorUserID != botID {
				return domain.Message{}, errors.New("MESSAGE_AUTHOR_REQUIRED")
			}
			if def.Closed {
				return domain.Message{}, errors.New(botAPIErrPollClosed)
			}
		}
	}
	closed, err := r.botAPIClosePoll(ctx, botID, peer, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	msg := target.message
	if setReplyMarkup {
		if edited, err := r.botAPIEditSentMessage(ctx, botID, chatID, messageID, true, "", nil, true, replyMarkup); err != nil {
			return domain.Message{}, err
		} else {
			msg = edited
		}
	}
	if closed != nil {
		msg.Media = closed
	}
	return msg, nil
}

// botAPIClosePoll closes the poll of a bot message and pushes the closed poll
// to everyone who sees it; it returns the bot's view of the closed poll.
func (r *Router) botAPIClosePoll(ctx context.Context, botID int64, peer domain.Peer, messageID int) (*domain.MessageMedia, error) {
	now := int(r.clock.Now().Unix())
	var media *domain.MessageMedia
	switch peer.Type {
	case domain.PeerTypeChannel:
		if r.deps.Channels == nil {
			return nil, errors.New("MESSAGE_ID_INVALID")
		}
		res, err := r.deps.Channels.CloseMessagePoll(ctx, botID, domain.CloseChannelMessagePollRequest{
			UserID: botID, ChannelID: peer.ID, MessageID: messageID, Date: now,
		})
		if err != nil {
			return nil, botAPIPollErr(err)
		}
		r.channelPollUpdates(ctx, botID, peer, messageID, res, true)
		media = res.Message.Media
	case domain.PeerTypeUser:
		if r.deps.Messages == nil {
			return nil, errors.New("MESSAGE_ID_INVALID")
		}
		res, err := r.deps.Messages.CloseMessagePoll(ctx, botID, domain.ClosePrivateMessagePollRequest{
			UserID: botID, Peer: peer, MessageID: messageID, Date: now,
		})
		if err != nil {
			return nil, botAPIPollErr(err)
		}
		r.privatePollUpdates(ctx, botID, res)
		for _, msg := range res.Messages {
			if msg.OwnerUserID == botID {
				media = msg.Media
			}
		}
	default:
		return nil, errors.New("CHAT_ID_INVALID")
	}
	if media != nil && media.Poll != nil {
		poll := *media.Poll
		poll.Closed = true
		copied := *media
		copied.Poll = &poll
		media = &copied
	}
	return media, nil
}

func botAPIPollErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrPollClosed):
		return errors.New(botAPIErrPollClosed)
	case errors.Is(err, domain.ErrPollNotCreator):
		return errors.New("MESSAGE_AUTHOR_REQUIRED")
	case errors.Is(err, domain.ErrPollNotFound), errors.Is(err, domain.ErrPollInvalid), errors.Is(err, domain.ErrMessageIDInvalid):
		return errors.New("MESSAGE_ID_INVALID")
	default:
		return botAPIChannelSendErr(err)
	}
}

// botAPIEditTarget is a bot's message about to be edited.
type botAPIEditTarget struct {
	message domain.Message
	media   *domain.MessageMedia
}

func (r *Router) botAPILoadEditTarget(ctx context.Context, botID int64, peer domain.Peer, messageID int) (botAPIEditTarget, error) {
	if peer.Type == domain.PeerTypeChannel {
		if r.deps.Channels == nil {
			return botAPIEditTarget{}, errors.New("CHAT_ID_INVALID")
		}
		history, err := r.deps.Channels.GetMessages(ctx, botID, peer.ID, []int{messageID})
		if err != nil {
			return botAPIEditTarget{}, r.botAPIChannelEditErr(ctx, peer.ID, err)
		}
		for _, msg := range history.Messages {
			if msg.ID == messageID {
				projected := botAPIMessageFromChannel(botID, msg)
				return botAPIEditTarget{message: projected, media: msg.Media}, nil
			}
		}
		return botAPIEditTarget{}, errors.New("MESSAGE_ID_INVALID")
	}
	if r.deps.Messages == nil {
		return botAPIEditTarget{}, errors.New("BOT_INVALID")
	}
	list, err := r.deps.Messages.GetMessages(ctx, botID, []int{messageID})
	if err != nil {
		return botAPIEditTarget{}, messageEditErr(err)
	}
	for _, msg := range list.Messages {
		if msg.ID == messageID && msg.Peer == peer {
			return botAPIEditTarget{message: msg, media: msg.Media}, nil
		}
	}
	return botAPIEditTarget{}, errors.New("MESSAGE_ID_INVALID")
}

// botAPIApplyEdit writes an edit of a bot message through the durable
// private/channel edit paths (the same ones editMessageCaption uses).
func (r *Router) botAPIApplyEdit(ctx context.Context, botID int64, peer domain.Peer, messageID int, text string, entities []domain.MessageEntity, media *domain.MessageMedia, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	editDate := int(r.clock.Now().Unix())
	if peer.Type == domain.PeerTypeChannel {
		res, err := r.deps.Channels.EditMessage(ctx, botID, domain.EditChannelMessageRequest{
			UserID: botID, ChannelID: peer.ID, ID: messageID,
			Message: text, Entities: append([]domain.MessageEntity(nil), entities...), Media: media,
			SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup, EditDate: editDate,
		})
		if err != nil {
			return domain.Message{}, r.botAPIChannelEditErr(ctx, peer.ID, err)
		}
		r.enqueueChannelEditMessageFanout(ctx, botID, res)
		return botAPIMessageFromChannel(botID, res.Message), nil
	}
	res, err := r.deps.Messages.EditMessage(ctx, botID, domain.EditMessageRequest{
		OwnerUserID: botID, Peer: peer, ID: messageID,
		Message: text, Entities: append([]domain.MessageEntity(nil), entities...), Media: media,
		SetReplyMarkup: setReplyMarkup, ReplyMarkup: replyMarkup, EditDate: editDate,
	})
	if err != nil {
		return domain.Message{}, messageEditErr(err)
	}
	r.enqueueBotAPIPrivateEditUpdatesAsync(ctx, res)
	self := res.Self()
	if self.Message.ID == 0 {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	return self.Message, nil
}

// botAPIEditableMediaKind reports whether stored media can be replaced by
// editMessageMedia, and its album class.
func botAPIEditableMediaKind(media *domain.MessageMedia) (string, bool) {
	if media == nil {
		return "", false
	}
	switch media.Kind {
	case domain.MessageMediaKindPhoto:
		return "visual", true
	case domain.MessageMediaKindDocument:
		if media.Document == nil || media.Document.IsSticker() || media.Round || media.Voice {
			return "", false
		}
		if media.Video {
			return "visual", true
		}
		if media.IsMusic() || hasDocumentAudioAttribute(*media.Document) {
			return "audio", true
		}
		return "document", true
	}
	return "", false
}

func hasDocumentAudioAttribute(document domain.Document) bool {
	for _, attribute := range document.Attributes {
		if attribute.Kind == domain.DocAttrAudio && !attribute.Voice {
			return true
		}
	}
	return false
}

// botAPIEditMediaContent builds the new media and caption of editMessageMedia.
func (r *Router) botAPIEditMediaContent(ctx context.Context, botID int64, peer domain.Peer, input domain.BotAPIEditMediaInput) (*domain.MessageMedia, []domain.MessageEntity, error) {
	switch input.Kind {
	case "animation", "audio", "document", "photo", "video", "live_photo":
	default:
		return nil, nil, errors.New("MEDIA_INVALID")
	}
	if utf8.RuneCountInString(input.Caption) > domain.BotCaptionLengthLimit() {
		return nil, nil, errors.New("MEDIA_CAPTION_TOO_LONG")
	}
	media, err := r.botAPIFileMedia(ctx, botID, input.Kind, input.File, input.SecondaryFile)
	if err != nil {
		return nil, nil, err
	}
	switch input.Kind {
	case "photo", "live_photo", "video", "animation":
		media.Spoiler = input.Spoiler
		media.InvertMedia = input.InvertMedia && input.Caption != ""
	}
	entities := r.augmentBotAPIAutoEntities(input.Caption, input.Entities)
	entities, err = r.gateCustomEmojiDomainEntities(ctx, botID, peer, entities)
	if err != nil {
		return nil, nil, err
	}
	return media, entities, nil
}

// BotAPIEditMessageMedia implements editMessageMedia for chat_id+message_id:
// the photo, video, animation, audio or document of a bot message is
// replaced, with the caption of the new InputMedia (none removes it). In an
// album, audio stays audio, a document stays a document and photos/videos
// stay photos/videos.
func (r *Router) BotAPIEditMessageMedia(ctx context.Context, botID, chatID int64, messageID int, input domain.BotAPIEditMediaInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if conn, ok := domain.BotAPIBusinessConnectionFrom(ctx); ok { // wave4-business
		return r.businessEditMedia(ctx, botID, conn, chatID, messageID, input, setReplyMarkup, replyMarkup)
	}
	if r == nil || botID == 0 || r.deps.Files == nil {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
		if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
			return domain.Message{}, err
		}
	}
	target, err := r.botAPILoadEditTarget(ctx, botID, peer, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	if !target.message.Out && target.message.From.ID != botID {
		return domain.Message{}, errors.New("MESSAGE_AUTHOR_REQUIRED")
	}
	oldClass, editable := botAPIEditableMediaKind(target.media)
	if !editable {
		return domain.Message{}, errors.New(botAPIErrPrevMediaInvalid)
	}
	if target.message.GroupedID != 0 {
		newClass := botAPIMediaGroupClass(input.Kind)
		if input.Kind == "animation" || input.Kind == "live_photo" || newClass != oldClass {
			return domain.Message{}, errors.New(botAPIErrMediaGroupInvalid)
		}
	}
	media, entities, err := r.botAPIEditMediaContent(ctx, botID, peer, input)
	if err != nil {
		return domain.Message{}, err
	}
	return r.botAPIApplyEdit(ctx, botID, peer, messageID, input.Caption, entities, media, setReplyMarkup, replyMarkup)
}

// BotAPIEditInlineMessageMedia implements editMessageMedia for an
// inline_message_id through messages.editInlineBotMessage, like the other
// inline edits. New uploads are stored first and referenced by id.
func (r *Router) BotAPIEditInlineMessageMedia(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, input domain.BotAPIEditMediaInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error) {
	if r == nil || botID == 0 || r.deps.Files == nil || !r.userIsBot(ctx, botID) {
		return false, errors.New("BOT_INVALID")
	}
	if input.Kind == "live_photo" {
		return false, errors.New("MEDIA_INVALID")
	}
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return false, replyMarkupErr(err)
		}
		if err := r.prepareTelegramLoginMarkup(ctx, botID, replyMarkup); err != nil {
			return false, replyMarkupErr(err)
		}
	}
	if _, err := r.botAPIInlineMessageMedia(ctx, botID, inlineMessageID); err != nil {
		return false, err
	}
	media, entities, err := r.botAPIEditMediaContent(ctx, botID, domain.Peer{}, input)
	if err != nil {
		return false, err
	}
	wire := tgInputMediaForStoredMedia(media)
	if wire == nil {
		return false, errors.New("MEDIA_INVALID")
	}
	req := &tg.MessagesEditInlineBotMessageRequest{ID: tgInputBotInlineMessageID(inlineMessageID)}
	req.SetMedia(wire)
	req.SetMessage(input.Caption)
	if len(entities) > 0 {
		req.SetEntities(tgMessageEntities(entities))
	}
	if media.InvertMedia {
		req.SetInvertMedia(true)
	}
	if setReplyMarkup {
		req.SetReplyMarkup(botAPIInlineEditMarkup(replyMarkup))
	}
	ok, err := r.onMessagesEditInlineBotMessage(WithUserID(ctx, botID), req)
	return ok, botAPIMsgsRPCErr(err)
}

// BotAPIEditMessageLiveLocation implements editMessageLiveLocation and
// stopMessageLiveLocation for chat_id+message_id. Like
// messages.editMessage(inputMediaGeoLive) it keeps the point's access hash
// and stops a live location by shortening its period to the time elapsed; an
// expired or stopped live location can't be edited.
func (r *Router) BotAPIEditMessageLiveLocation(ctx context.Context, botID, chatID int64, messageID int, input domain.BotAPILiveLocationEdit, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	if setReplyMarkup {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
		if err := r.validateReplyMarkupForPeer(ctx, botID, peer, replyMarkup); err != nil {
			return domain.Message{}, err
		}
	}
	target, err := r.botAPILoadEditTarget(ctx, botID, peer, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	if target.media == nil || target.media.Kind != domain.MessageMediaKindGeoLive || target.media.GeoLive == nil {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	now := int(r.clock.Now().Unix())
	next, err := botAPINextLiveLocation(*target.media.GeoLive, target.message.Date, now, input)
	if err != nil {
		return domain.Message{}, err
	}
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindGeoLive, GeoLive: &next}
	return r.botAPIApplyEdit(ctx, botID, peer, messageID, target.message.Body, target.message.Entities, media, setReplyMarkup, replyMarkup)
}

// botAPINextLiveLocation applies an edit or stop to a live location sent at
// date. live_period (Bot API) is counted from the send date; a new period may
// extend the current one by at most a day and must end in the future.
func botAPINextLiveLocation(current domain.MessageGeoLive, date, now int, input domain.BotAPILiveLocationEdit) (domain.MessageGeoLive, error) {
	if current.Period != foreverLiveLocationPeriod && date+current.Period <= now {
		return domain.MessageGeoLive{}, errors.New(botAPIErrEditExpired)
	}
	next := current
	if input.Stop {
		next.Period = max(now-date, 1)
		return next, nil
	}
	if input.Latitude < -90 || input.Latitude > 90 || input.Longitude < -180 || input.Longitude > 180 ||
		input.HorizontalAccuracy < 0 || input.HorizontalAccuracy > maxGeoAccuracyRadiusMeters ||
		input.Heading < 0 || input.Heading > maxLiveLocationHeading ||
		input.ProximityAlertRadius < 0 || input.ProximityAlertRadius > maxProximityRadiusMeters {
		return domain.MessageGeoLive{}, errors.New("MEDIA_INVALID")
	}
	next.Geo = domain.MessageGeoPoint{
		Lat: input.Latitude, Long: input.Longitude, AccessHash: current.Geo.AccessHash, AccuracyRadius: input.HorizontalAccuracy,
	}
	if next.Geo.AccessHash == 0 {
		next.Geo.AccessHash, _ = randomGeoAccessHash()
	}
	next.Heading = input.Heading
	next.ProximityNotificationRadius = input.ProximityAlertRadius
	if input.LivePeriod != 0 {
		if input.LivePeriod != foreverLiveLocationPeriod {
			if input.LivePeriod < minLiveLocationPeriod || date+input.LivePeriod <= now ||
				(current.Period != foreverLiveLocationPeriod && input.LivePeriod > current.Period+86400) {
				return domain.MessageGeoLive{}, errors.New("MEDIA_INVALID")
			}
		}
		next.Period = input.LivePeriod
	}
	return next, nil
}

// BotAPIEditInlineMessageLiveLocation answers editMessageLiveLocation and
// stopMessageLiveLocation for an inline_message_id. Inline results here never
// create live locations, so any existing inline message "can't be edited".
func (r *Router) BotAPIEditInlineMessageLiveLocation(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, _ domain.BotAPILiveLocationEdit, _ bool, _ *domain.MessageReplyMarkup) (bool, error) {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return false, errors.New("BOT_INVALID")
	}
	media, err := r.botAPIInlineMessageMedia(ctx, botID, inlineMessageID)
	if err != nil {
		return false, err
	}
	if media == nil || media.Kind != domain.MessageMediaKindGeoLive {
		return false, errors.New("MESSAGE_ID_INVALID")
	}
	return false, errors.New(botAPIErrEditExpired)
}

// BotAPISetMessageReaction implements setMessageReaction through
// messages.sendReaction, so the reaction is stored and pushed to the chat like
// a user's. Telegram's bot rules: at most one reaction (bots are not
// Premium), no paid reactions, and a custom emoji only when it is already on
// the message or the chat allows it.
func (r *Router) BotAPISetMessageReaction(ctx context.Context, botID, chatID int64, messageID int, reactions []domain.MessageReaction, big bool) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return false, errors.New("MESSAGE_ID_INVALID")
	}
	if len(reactions) > domain.MessageReactionsUserMax(false) {
		return false, errors.New(botAPIErrReactionsTooMany)
	}
	target, err := r.botAPILoadEditTarget(ctx, botID, peer, messageID)
	if err != nil {
		return false, err
	}
	if target.media != nil && target.media.Kind == domain.MessageMediaKindService {
		return false, errors.New(botAPIErrReactionInvalid)
	}
	for _, reaction := range reactions {
		switch reaction.Type {
		case domain.MessageReactionEmoji:
			if peer.Type == domain.PeerTypeUser && !r.botAPIReactionInCatalog(ctx, reaction.Emoticon) {
				return false, errors.New(botAPIErrReactionInvalid)
			}
		case domain.MessageReactionCustomEmoji:
			// In a private chat nothing "allows" a custom emoji: it must
			// already be on the message. Channels apply their own policy.
			if peer.Type == domain.PeerTypeUser && !botAPIReactionOnMessage(target.message, reaction) {
				return false, errors.New(botAPIErrReactionInvalid)
			}
		default:
			return false, errors.New(botAPIErrReactionInvalid)
		}
	}
	inputPeer := r.inputPeerForDomainPeer(ctx, botID, peer)
	if inputPeer == nil {
		return false, errors.New("CHAT_ID_INVALID")
	}
	req := &tg.MessagesSendReactionRequest{Peer: inputPeer, MsgID: messageID, Big: big && len(reactions) > 0}
	wire := make([]tg.ReactionClass, 0, len(reactions))
	for _, reaction := range reactions {
		if reaction.Type == domain.MessageReactionCustomEmoji {
			wire = append(wire, &tg.ReactionCustomEmoji{DocumentID: reaction.DocumentID})
		} else {
			wire = append(wire, &tg.ReactionEmoji{Emoticon: reaction.Emoticon})
		}
	}
	req.SetReaction(wire)
	if _, err := r.onMessagesSendReaction(WithUserID(ctx, botID), req); err != nil {
		return false, botAPIMsgsRPCErr(err)
	}
	return true, nil
}

func (r *Router) botAPIReactionInCatalog(ctx context.Context, emoticon string) bool {
	emoticon = strings.TrimSpace(emoticon)
	for _, item := range r.availableReactionCatalog(ctx, 1000) {
		if item.Emoticon == emoticon {
			return true
		}
	}
	return false
}

func botAPIReactionOnMessage(msg domain.Message, reaction domain.MessageReaction) bool {
	if msg.Reactions == nil {
		return false
	}
	key := reaction.Key()
	for _, count := range msg.Reactions.Results {
		if count.Reaction.Key() == key {
			return true
		}
	}
	return false
}
