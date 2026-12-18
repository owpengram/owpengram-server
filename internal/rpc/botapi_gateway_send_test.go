package rpc

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

// Bot API send options (audit P1-2, P1-3, P1-13, P2-19): reply_parameters,
// allow_sending_without_reply, protect_content, disable_notification,
// message_effect_id and message_thread_id reach the stored message.
func TestBotAPISendMessageAppliesSendOptions(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	botAPITestStartBot(t, fixture.router, fixture.owner.ID, fixture.bot.ID)
	files := &fakeFiles{effects: []domain.AvailableEffect{{ID: 5104841245755180586}}}
	fixture.router.deps.Files = files
	bot, user := fixture.bot.ID, fixture.owner.ID

	first, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "first", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send first: %v", err)
	}
	reply, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "second", nil, nil, domain.BotAPISendOptions{
		Silent: true, NoForwards: true, EffectID: 5104841245755180586,
		Reply: domain.BotAPIReplyParameters{MessageID: first.ID, Quote: "fir", QuotePosition: 0},
	})
	if err != nil {
		t.Fatalf("send reply: %v", err)
	}
	if reply.ReplyTo == nil || reply.ReplyTo.MessageID != first.ID || reply.ReplyTo.QuoteText != "fir" || !reply.Silent || !reply.NoForwards {
		t.Fatalf("reply = %+v reply_to=%+v, want a silent protected quote reply to %d", reply, reply.ReplyTo, first.ID)
	}
	if owner := privateBotAPIHistory(t, fixture, user, bot); owner.ReplyTo == nil || !owner.NoForwards {
		t.Fatalf("recipient copy = %+v, want reply and protect_content", owner)
	}

	if _, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "lost", nil, nil, domain.BotAPISendOptions{
		Reply: domain.BotAPIReplyParameters{MessageID: 999999},
	}); err == nil || !strings.Contains(err.Error(), "REPLY_MESSAGE_ID_INVALID") {
		t.Fatalf("reply to a missing message err = %v, want REPLY_MESSAGE_ID_INVALID", err)
	}
	sent, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "anyway", nil, nil, domain.BotAPISendOptions{
		Reply: domain.BotAPIReplyParameters{MessageID: 999999, AllowSendingWithoutReply: true},
	})
	if err != nil || sent.ReplyTo != nil || sent.Body != "anyway" {
		t.Fatalf("allow_sending_without_reply = %+v err=%v, want a plain message", sent, err)
	}

	if _, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "x", nil, nil, domain.BotAPISendOptions{EffectID: 42}); err == nil || !strings.Contains(err.Error(), "EFFECT_ID_INVALID") {
		t.Fatalf("unknown effect err = %v, want EFFECT_ID_INVALID", err)
	}
	if _, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "x", nil, nil, domain.BotAPISendOptions{TopMessageID: 7}); err == nil || !strings.Contains(err.Error(), "MESSAGE_THREAD_ID_INVALID") {
		t.Fatalf("private message_thread_id err = %v, want MESSAGE_THREAD_ID_INVALID", err)
	}

	chatID := -botAPIChannelChatIDBase - fixture.channel.ID
	if _, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, chatID, "x", nil, nil, domain.BotAPISendOptions{EffectID: 5104841245755180586}); err == nil || !strings.Contains(err.Error(), "EFFECT_ID_INVALID") {
		t.Fatalf("group effect err = %v, want EFFECT_ID_INVALID (private chats only)", err)
	}
	// Outside forums Telegram ignores message_thread_id.
	plain, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, chatID, "no forum", nil, nil, domain.BotAPISendOptions{TopMessageID: 77, NoForwards: true})
	if err != nil || plain.ReplyTo != nil || !plain.NoForwards {
		t.Fatalf("non-forum thread send = %+v err=%v, want an ordinary protected message", plain, err)
	}
	groupReply, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, chatID, "answer", nil, nil, domain.BotAPISendOptions{
		Reply: domain.BotAPIReplyParameters{MessageID: plain.ID},
	})
	if err != nil || groupReply.ReplyTo == nil || groupReply.ReplyTo.MessageID != plain.ID {
		t.Fatalf("group reply = %+v err=%v", groupReply, err)
	}
	// reply_parameters.chat_id into a group is checked against what the bot
	// can read there before the send. (Storing such a reply is a postgres
	// store feature; the memory store refuses channel sources.)
	if _, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "x", nil, nil, domain.BotAPISendOptions{
		Reply: domain.BotAPIReplyParameters{ChatID: chatID, MessageID: 999999},
	}); err == nil || !strings.Contains(err.Error(), "REPLY_MESSAGE_ID_INVALID") {
		t.Fatalf("reply to a missing group message err = %v", err)
	}
	if _, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, "x", nil, nil, domain.BotAPISendOptions{
		Reply: domain.BotAPIReplyParameters{ChatID: -botAPIChannelChatIDBase - 987654, MessageID: 1},
	}); err == nil || !strings.Contains(err.Error(), "REPLY_MESSAGE_ID_INVALID") {
		t.Fatalf("reply into an unknown chat err = %v", err)
	}
}

func TestBotAPISendMessageIntoForumTopic(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	if _, err := fixture.channels.SetForum(fixture.ctx, fixture.owner.ID, fixture.channel.ID, true, false, false); err != nil {
		t.Fatalf("enable forum: %v", err)
	}
	topic, err := fixture.channels.CreateForumTopic(fixture.ctx, fixture.owner.ID, domain.CreateChannelForumTopicRequest{
		UserID: fixture.owner.ID, ChannelID: fixture.channel.ID, Title: "Bugs", RandomID: 9101, Date: 20,
	})
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	chatID := -botAPIChannelChatIDBase - fixture.channel.ID
	sent, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, chatID, "in topic", nil, nil, domain.BotAPISendOptions{TopMessageID: topic.Topic.TopicID})
	if err != nil {
		t.Fatalf("send into topic: %v", err)
	}
	if sent.ReplyTo == nil || sent.ReplyTo.TopMessageID != topic.Topic.TopicID || !sent.ReplyTo.ForumTopic {
		t.Fatalf("topic message reply_to = %+v, want forum topic %d", sent.ReplyTo, topic.Topic.TopicID)
	}
	reply, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, chatID, "reply in topic", nil, nil, domain.BotAPISendOptions{
		TopMessageID: topic.Topic.TopicID, Reply: domain.BotAPIReplyParameters{MessageID: 999999, AllowSendingWithoutReply: true},
	})
	if err != nil || reply.ReplyTo == nil || reply.ReplyTo.TopMessageID != topic.Topic.TopicID {
		t.Fatalf("allow_sending_without_reply in a topic = %+v err=%v, want it to stay in the topic", reply.ReplyTo, err)
	}
	for _, thread := range []int{1, 888888} {
		if _, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, chatID, "x", nil, nil, domain.BotAPISendOptions{TopMessageID: thread}); err == nil || !strings.Contains(err.Error(), "MESSAGE_THREAD_ID_INVALID") {
			t.Fatalf("thread %d err = %v, want MESSAGE_THREAD_ID_INVALID", thread, err)
		}
	}
}

// link_preview_options (audit P1-3): a link gets a preview unless disabled;
// url, prefer_*_media and show_above_text shape it.
func TestBotAPISendMessageLinkPreviewOptions(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	botAPITestStartBot(t, fixture.router, fixture.owner.ID, fixture.bot.ID)
	fixture.router.deps.Files = &fakeFiles{webPagePreviewOn: true}
	bot, user := fixture.bot.ID, fixture.owner.ID
	text := "see https://example.com/page"

	sent, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, text, nil, nil, domain.BotAPISendOptions{})
	if err != nil || sent.Media == nil || sent.Media.WebPage == nil || sent.Media.WebPage.URL != "https://example.com/page" {
		t.Fatalf("default preview = %+v err=%v", sent.Media, err)
	}
	disabled, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, text, nil, nil, domain.BotAPISendOptions{
		LinkPreview: domain.BotAPILinkPreviewOptions{Disabled: true},
	})
	if err != nil || disabled.Media != nil {
		t.Fatalf("disabled preview = %+v err=%v, want no media", disabled.Media, err)
	}
	shaped, err := fixture.router.BotAPISendMessage(fixture.ctx, bot, user, text, nil, nil, domain.BotAPISendOptions{
		LinkPreview: domain.BotAPILinkPreviewOptions{URL: "https://other.example.org/", PreferLargeMedia: true, ShowAboveText: true},
	})
	if err != nil || shaped.Media == nil || shaped.Media.WebPage == nil || !strings.HasPrefix(shaped.Media.WebPage.URL, "https://other.example.org") ||
		!shaped.Media.WebPage.ForceLargeMedia || !shaped.Media.InvertMedia {
		t.Fatalf("shaped preview = %+v err=%v", shaped.Media, err)
	}
}

// sendLocation/sendVenue/sendContact are ordinary messages (audit P0-2).
func TestBotAPISendDirectMediaAsOrdinaryMessages(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	botAPITestStartBot(t, fixture.router, fixture.owner.ID, fixture.bot.ID)
	bot, user := fixture.bot.ID, fixture.owner.ID
	geo := domain.MessageGeoPoint{Lat: 50.45, Long: 30.52}
	tests := []struct {
		name  string
		media domain.MessageMedia
		check func(*domain.MessageMedia) bool
	}{
		{"location", domain.MessageMedia{Kind: domain.MessageMediaKindGeo, Geo: &geo}, func(m *domain.MessageMedia) bool {
			return m.Geo != nil && m.Geo.Lat == 50.45 && m.Geo.AccessHash != 0
		}},
		{"live", domain.MessageMedia{Kind: domain.MessageMediaKindGeoLive, GeoLive: &domain.MessageGeoLive{Geo: geo, Period: 900, Heading: 90}}, func(m *domain.MessageMedia) bool {
			return m.GeoLive != nil && m.GeoLive.Period == 900 && m.GeoLive.Heading == 90 && m.GeoLive.Geo.AccessHash != 0
		}},
		{"venue", domain.MessageMedia{Kind: domain.MessageMediaKindVenue, Venue: &domain.MessageVenue{Geo: geo, Title: "Office", Address: "Main st"}}, func(m *domain.MessageMedia) bool {
			return m.Venue != nil && m.Venue.Title == "Office" && m.Venue.Geo.AccessHash != 0
		}},
		{"contact", domain.MessageMedia{Kind: domain.MessageMediaKindContact, Contact: &domain.MessageContact{PhoneNumber: "+100", FirstName: "Alice"}}, func(m *domain.MessageMedia) bool {
			return m.Contact != nil && m.Contact.FirstName == "Alice"
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			media := test.media
			sent, err := fixture.router.BotAPISendMedia(fixture.ctx, bot, user, domain.BotAPISendMediaInput{Kind: test.name, DirectMedia: &media}, nil, domain.BotAPISendOptions{})
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			if sent.Media == nil || sent.Media.Kind != test.media.Kind || !test.check(sent.Media) {
				t.Fatalf("sent media = %+v", sent.Media)
			}
			if owner := privateBotAPIHistory(t, fixture, user, bot); owner.Media == nil || owner.Media.Kind != test.media.Kind {
				t.Fatalf("recipient copy = %+v", owner)
			}
		})
	}
	if test := tests[0]; test.media.Geo.AccessHash != 0 {
		t.Fatal("the caller's media was modified")
	}
	chatID := -botAPIChannelChatIDBase - fixture.channel.ID
	venue := tests[2].media
	sent, err := fixture.router.BotAPISendMedia(fixture.ctx, bot, chatID, domain.BotAPISendMediaInput{Kind: "location", DirectMedia: &venue}, nil, domain.BotAPISendOptions{})
	if err != nil || sent.Media == nil || sent.Media.Venue == nil {
		t.Fatalf("group venue = %+v err=%v", sent, err)
	}
}

// sendAudio/sendVideo/... (audit P0-1): every file kind is sent with the
// attributes of its kind, from an upload, a file_id or a URL.
func TestBotAPISendMediaFileKinds(t *testing.T) {
	fixture := newBotAPIReceiveFixture(t, false)
	botAPITestStartBot(t, fixture.router, fixture.owner.ID, fixture.bot.ID)
	files := &fakeFiles{}
	fixture.router.deps.Files = files
	bot, user := fixture.bot.ID, fixture.owner.ID
	tests := []struct {
		kind  string
		file  domain.BotAPIFileInput
		check func(domain.Document) bool
	}{
		{"audio", domain.BotAPIFileInput{Bytes: []byte("mp3"), MimeType: "audio/mpeg", FileName: "song.mp3", Duration: 200, Title: "Song", Performer: "Band"}, func(d domain.Document) bool {
			a := documentAttribute(d, domain.DocAttrAudio)
			return a != nil && !a.Voice && a.AudioDuration == 200 && a.Title == "Song" && a.Performer == "Band"
		}},
		{"voice", domain.BotAPIFileInput{Bytes: []byte("ogg"), Duration: 7}, func(d domain.Document) bool {
			a := documentAttribute(d, domain.DocAttrAudio)
			return a != nil && a.Voice && a.AudioDuration == 7 && d.MimeType == "audio/ogg"
		}},
		{"video", domain.BotAPIFileInput{Bytes: []byte("mp4"), MimeType: "video/mp4", Width: 1280, Height: 720, Duration: 12}, func(d domain.Document) bool {
			a := documentAttribute(d, domain.DocAttrVideo)
			return a != nil && !a.RoundMessage && a.W == 1280 && a.H == 720 && a.Duration == 12
		}},
		{"animation", domain.BotAPIFileInput{Bytes: []byte("mp4"), MimeType: "video/mp4", Width: 320, Height: 240, Duration: 3}, func(d domain.Document) bool {
			return documentAttribute(d, domain.DocAttrAnimated) != nil && documentAttribute(d, domain.DocAttrVideo) != nil
		}},
		{"video_note", domain.BotAPIFileInput{Bytes: []byte("mp4"), MimeType: "video/mp4", Width: 240, Height: 240, Duration: 5}, func(d domain.Document) bool {
			a := documentAttribute(d, domain.DocAttrVideo)
			return a != nil && a.RoundMessage
		}},
		{"sticker", domain.BotAPIFileInput{Bytes: []byte("RIFF....WEBP"), FileName: "s.webp", Emoji: "🙂"}, func(d domain.Document) bool {
			a := documentAttribute(d, domain.DocAttrSticker)
			return a != nil && a.Alt == "🙂" && a.W == botAPIDefaultStickerSide && d.MimeType == "image/webp"
		}},
		{"document", domain.BotAPIFileInput{Bytes: []byte("pdf"), MimeType: "application/pdf", FileName: "a.pdf"}, func(d domain.Document) bool {
			a := documentAttribute(d, domain.DocAttrFilename)
			return a != nil && a.FileName == "a.pdf"
		}},
	}
	for _, test := range tests {
		t.Run(test.kind, func(t *testing.T) {
			sent, err := fixture.router.BotAPISendMedia(fixture.ctx, bot, user, domain.BotAPISendMediaInput{
				Kind: test.kind, File: test.file, Caption: "cap",
			}, nil, domain.BotAPISendOptions{Spoiler: true})
			if err != nil {
				t.Fatalf("send %s: %v", test.kind, err)
			}
			if sent.Media == nil || sent.Media.Document == nil || !test.check(*sent.Media.Document) {
				t.Fatalf("%s media = %+v", test.kind, sent.Media)
			}
			if sent.Body != "cap" {
				t.Fatalf("%s caption = %q", test.kind, sent.Body)
			}
			if wantSpoiler := test.kind == "video" || test.kind == "animation"; sent.Media.Spoiler != wantSpoiler {
				t.Fatalf("%s spoiler = %v, want %v", test.kind, sent.Media.Spoiler, wantSpoiler)
			}
			// The file_id of what was just sent resends it as the same kind.
			again, err := fixture.router.BotAPISendMedia(fixture.ctx, bot, user, domain.BotAPISendMediaInput{
				Kind: test.kind, File: domain.BotAPIFileInput{LocationKey: "doc:" + itoa64(sent.Media.Document.ID)},
			}, nil, domain.BotAPISendOptions{})
			if err != nil || again.Media == nil || again.Media.Document == nil || again.Media.Document.ID != sent.Media.Document.ID {
				t.Fatalf("%s resend by file_id = %+v err=%v", test.kind, again.Media, err)
			}
		})
	}
	voice := tests[1]
	if _, err := fixture.router.BotAPISendMedia(fixture.ctx, bot, user, domain.BotAPISendMediaInput{
		Kind: "video", File: domain.BotAPIFileInput{LocationKey: "doc:" + itoa64(lastDocumentID(files, voice.kind))},
	}, nil, domain.BotAPISendOptions{}); err == nil || !strings.Contains(err.Error(), "MEDIA_INVALID") {
		t.Fatalf("voice file_id sent as video err = %v, want MEDIA_INVALID", err)
	}
	photo, err := fixture.router.BotAPISendMedia(fixture.ctx, bot, user, domain.BotAPISendMediaInput{
		Kind: "photo", File: domain.BotAPIFileInput{Bytes: []byte("jpeg")}, Caption: "above",
	}, nil, domain.BotAPISendOptions{Spoiler: true, InvertMedia: true})
	if err != nil || photo.Media == nil || photo.Media.Photo == nil || !photo.Media.Spoiler || !photo.Media.InvertMedia {
		t.Fatalf("photo = %+v err=%v, want spoiler and caption above", photo.Media, err)
	}
}

func documentAttribute(document domain.Document, kind domain.DocumentAttributeKind) *domain.DocumentAttribute {
	for i := range document.Attributes {
		if document.Attributes[i].Kind == kind {
			return &document.Attributes[i]
		}
	}
	return nil
}

func lastDocumentID(files *fakeFiles, kind string) int64 {
	for id, document := range files.docs {
		if kind == "voice" {
			if a := documentAttribute(document, domain.DocAttrAudio); a != nil && a.Voice {
				return id
			}
		}
	}
	return 0
}

func itoa64(value int64) string { return strconv.FormatInt(value, 10) }

func TestBotAPIProbeUpload(t *testing.T) {
	mp4 := testMP4(t, 1920, 1080, 90000, 900000, true)
	probed := botAPIProbeUpload("video", domain.BotAPIFileInput{Bytes: mp4, FileName: "clip.mp4", MimeType: "application/octet-stream"})
	if probed.Width != 1080 || probed.Height != 1920 || probed.Duration != 10 || probed.MimeType != "video/mp4" {
		t.Fatalf("rotated mp4 probe = %dx%d %ds %q, want 1080x1920 10s video/mp4", probed.Width, probed.Height, probed.Duration, probed.MimeType)
	}
	explicit := botAPIProbeUpload("video", domain.BotAPIFileInput{Bytes: mp4, Width: 640, Height: 360, Duration: 4, MimeType: "video/quicktime"})
	if explicit.Width != 640 || explicit.Height != 360 || explicit.Duration != 4 || explicit.MimeType != "video/quicktime" {
		t.Fatalf("explicit values were overridden: %+v", explicit)
	}

	ogg := testOggOpus(48000*3 + 312)
	if voice := botAPIProbeUpload("voice", domain.BotAPIFileInput{Bytes: ogg}); voice.Duration != 3 || voice.MimeType != "audio/ogg" {
		t.Fatalf("ogg probe = %ds %q, want 3s audio/ogg", voice.Duration, voice.MimeType)
	}

	cbr := append([]byte{0xff, 0xfb, 0x90, 0x44}, make([]byte, 128000/8*5-4)...) // MPEG-1 L3 128 kbit/s, 5 s
	if audio := botAPIProbeUpload("audio", domain.BotAPIFileInput{Bytes: cbr, FileName: "a.mp3"}); audio.Duration != 5 || audio.MimeType != "audio/mpeg" {
		t.Fatalf("cbr mp3 probe = %ds %q, want 5s audio/mpeg", audio.Duration, audio.MimeType)
	}
	xing := make([]byte, 4+32+12+400)
	copy(xing, []byte{0xff, 0xfb, 0x90, 0x44})
	copy(xing[36:], "Xing")
	binary.BigEndian.PutUint32(xing[40:], 1)
	binary.BigEndian.PutUint32(xing[44:], 2297) // 2297 frames * 1152 / 44100 = 60 s
	if audio := botAPIProbeUpload("audio", domain.BotAPIFileInput{Bytes: xing}); audio.Duration != 60 {
		t.Fatalf("vbr mp3 probe = %ds, want 60s", audio.Duration)
	}

	if sticker := botAPIProbeUpload("sticker", domain.BotAPIFileInput{Bytes: []byte("not an image"), FileName: "s.tgs"}); sticker.Width != 512 || sticker.Height != 512 || sticker.MimeType != "application/x-tgsticker" {
		t.Fatalf("tgs sticker probe = %+v", sticker)
	}
	if photoless := botAPIProbeUpload("document", domain.BotAPIFileInput{LocationKey: "doc:1"}); photoless.MimeType != "" {
		t.Fatalf("file_id input was changed: %+v", photoless)
	}
}

// testMP4 builds a minimal ISO-BMFF file: ftyp + moov(mvhd, trak(tkhd)).
func testMP4(t *testing.T, width, height int, timescale, duration uint32, rotate bool) []byte {
	t.Helper()
	box := func(kind string, payload ...[]byte) []byte {
		body := bytes.Join(payload, nil)
		out := make([]byte, 8, 8+len(body))
		binary.BigEndian.PutUint32(out, uint32(8+len(body)))
		copy(out[4:], kind)
		return append(out, body...)
	}
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], timescale)
	binary.BigEndian.PutUint32(mvhd[16:], duration)
	tkhd := make([]byte, 84)
	matrix := tkhd[40:76]
	if rotate {
		binary.BigEndian.PutUint32(matrix[4:], 0x00010000)
		binary.BigEndian.PutUint32(matrix[12:], 0xffff0000)
	} else {
		binary.BigEndian.PutUint32(matrix[0:], 0x00010000)
		binary.BigEndian.PutUint32(matrix[16:], 0x00010000)
	}
	binary.BigEndian.PutUint32(matrix[32:], 0x40000000)
	binary.BigEndian.PutUint32(tkhd[76:], uint32(width)<<16)
	binary.BigEndian.PutUint32(tkhd[80:], uint32(height)<<16)
	audioTkhd := make([]byte, 84)
	return bytes.Join([][]byte{
		box("ftyp", []byte("isom\x00\x00\x02\x00isomiso2mp41")),
		box("moov", box("mvhd", mvhd), box("trak", box("tkhd", audioTkhd)), box("trak", box("tkhd", tkhd))),
		box("mdat", make([]byte, 32)),
	}, nil)
}

// testOggOpus builds two Ogg pages: OpusHead (pre-skip 312) and a last page
// whose granule position is granule.
func testOggOpus(granule int64) []byte {
	page := func(position int64, payload []byte) []byte {
		header := make([]byte, 27)
		copy(header, "OggS")
		binary.LittleEndian.PutUint64(header[6:], uint64(position))
		header[26] = 1
		return append(append(header, byte(len(payload))), payload...)
	}
	head := make([]byte, 19)
	copy(head, "OpusHead")
	head[8] = 1
	head[9] = 1
	binary.LittleEndian.PutUint16(head[10:], 312)
	binary.LittleEndian.PutUint32(head[12:], 48000)
	return append(page(0, head), page(granule, []byte{0xfc, 0xff, 0xfe})...)
}

func TestRoundedSeconds(t *testing.T) {
	for _, test := range []struct {
		in   float64
		want int
	}{{0, 0}, {-1, 0}, {math.NaN(), 0}, {0.2, 1}, {2.5, 3}, {59.4, 59}} {
		if got := roundedSeconds(test.in); got != test.want {
			t.Fatalf("roundedSeconds(%v) = %d, want %d", test.in, got, test.want)
		}
	}
}
