package domain

import (
	"regexp"
	"strings"
	"unicode"
)

// For You quality gates. Ranking only orders posts; these decide which posts
// may be recommended at all, so a channel nobody reads, a sticker or a bare
// "@someone" never reaches strangers' feeds.
const (
	// ForYouMinChannelMembers is the least number of ordinary subscribers
	// (creator and admins not counted) a channel needs to be recommended,
	// unless it is verified.
	ForYouMinChannelMembers = 3
	// ForYouMinChannelAgeSeconds keeps brand-new channels out of For You.
	ForYouMinChannelAgeSeconds = 2 * 24 * 3600
	// ForYouMinTitleLetters is the least number of letters or digits in a
	// recommended channel's title ("." or "hb" is not a name).
	ForYouMinTitleLetters = 3
	// ForYouMinPostLetters is the least number of letters or digits a post
	// without a photo or video must have, mentions and links not counted.
	ForYouMinPostLetters = 12
	// ForYouCandidateTextRunes is how much of a post's text the candidate
	// query reads to judge it.
	ForYouCandidateTextRunes = 400
)

// ForYouMediaClass is what a post's media is worth to For You.
type ForYouMediaClass string

const (
	// ForYouMediaNone: a text post.
	ForYouMediaNone ForYouMediaClass = ""
	// ForYouMediaVisual: a photo or a video; enough on its own.
	ForYouMediaVisual ForYouMediaClass = "visual"
	// ForYouMediaOther: files, music, polls, link previews; needs text.
	ForYouMediaOther ForYouMediaClass = "other"
	// ForYouMediaJunk: stickers, dice and forwarded stories; never recommended.
	ForYouMediaJunk ForYouMediaClass = "junk"
)

// ForYouMediaClassOf classifies a post's media. The Postgres candidate query
// mirrors it in SQL; keep the two in step.
func ForYouMediaClassOf(m *MessageMedia) ForYouMediaClass {
	if m == nil || m.Kind == MessageMediaKindNone {
		return ForYouMediaNone
	}
	switch m.Kind {
	case MessageMediaKindPhoto:
		return ForYouMediaVisual
	case MessageMediaKindDice, MessageMediaKindStory:
		return ForYouMediaJunk
	case MessageMediaKindDocument:
		if m.Document == nil {
			return ForYouMediaOther
		}
		video := strings.HasPrefix(m.Document.MimeType, "video/")
		for _, attr := range m.Document.Attributes {
			switch attr.Kind {
			case DocAttrSticker, DocAttrCustomEmoji:
				return ForYouMediaJunk
			case DocAttrVideo:
				video = true
			}
		}
		if video {
			return ForYouMediaVisual
		}
	}
	return ForYouMediaOther
}

var forYouNoiseRE = regexp.MustCompile(`(?i)(https?://\S+|\b[a-z0-9.-]+\.[a-z]{2,}/\S*|@\w+)`)

// ForYouTextLetters counts the letters and digits of a post's text, leaving
// out @mentions and links.
func ForYouTextLetters(text string) int {
	return countLettersDigits(forYouNoiseRE.ReplaceAllString(text, " "))
}

// ForYouPostQualifies reports whether a post may be recommended: a photo or
// a video, or enough real text; never a sticker, dice or a forwarded story.
func ForYouPostQualifies(class ForYouMediaClass, text string) bool {
	switch class {
	case ForYouMediaJunk:
		return false
	case ForYouMediaVisual:
		return true
	}
	return ForYouTextLetters(text) >= ForYouMinPostLetters
}

// ForYouTitleQualifies reports whether a channel's title is a real name.
func ForYouTitleQualifies(title string) bool {
	return countLettersDigits(title) >= ForYouMinTitleLetters
}

func countLettersDigits(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}
