package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/tlprofile"

	"telesrv/internal/domain"
)

// A quoted reply whose quote has no formatting used to go out with the
// quote_entities flag set and a nil vector. The canonical encoder rejects that,
// and one such message failed the whole getHistory / getChannelDifference
// response, so clients saw an empty chat.
func TestTgMessageReplyHeaderPlainQuoteEncodesOnEveryLayer(t *testing.T) {
	header := tgMessageReplyHeader(domain.Message{
		ReplyTo: &domain.MessageReply{MessageID: 820, QuoteText: "@onysd someone here"},
	})
	if header == nil {
		t.Fatal("reply header is nil")
	}
	for profile := tlprofile.Profile225; profile <= tlprofile.ProfileCanonical; profile++ {
		wire := &bin.Buffer{}
		if err := tlprofile.EncodeObject(profile, header, wire); err != nil {
			t.Fatalf("encode layer %d plain-quote reply header: %v", profile, err)
		}
	}

	withEntities := tgMessageReplyHeader(domain.Message{
		ReplyTo: &domain.MessageReply{MessageID: 820, QuoteText: "bold", QuoteEntities: []domain.MessageEntity{{Type: domain.MessageEntityBold, Offset: 0, Length: 4}}},
	})
	if err := tlprofile.EncodeObject(tlprofile.ProfileCanonical, withEntities, &bin.Buffer{}); err != nil {
		t.Fatalf("encode formatted quote: %v", err)
	}
}

// solution and solution_entities share flags.4; layers up to 234 reject the
// flag with a nil vector, which a quiz explanation without formatting produced.
func TestPollResultsPlainSolutionEncodesOnEveryLayer(t *testing.T) {
	out := tgPollResults(domain.MessagePoll{Results: &domain.MessagePollResults{Solution: "plain"}})
	for profile := tlprofile.Profile225; profile <= tlprofile.ProfileCanonical; profile++ {
		if err := tlprofile.EncodeObject(profile, &out, &bin.Buffer{}); err != nil {
			t.Fatalf("encode layer %d plain solution: %v", profile, err)
		}
	}
}
