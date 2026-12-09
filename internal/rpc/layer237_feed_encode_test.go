package rpc

import (
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"

	"telesrv/internal/domain"
)

// The news feed results the server builds (feed.*, channelParticipantSelf for
// a news-only subscriber, channel.in_news, updateReadFeed) must encode without
// error or panic on every profile that defines them and decode back to the
// canonical type. Required nested objects (feedPosition.peer, feedSettings)
// are always set: a nil one would panic the encoder.
func TestLayer237FeedResultsEncode(t *testing.T) {
	pos := tgFeedPosition(domain.FeedPosition{Date: 10, ChannelID: 7, MsgID: 3})
	settings := tgFeedSettings(domain.FeedSettings{
		ExcludeArchive: true, OpenAdded: true, FilterIDs: []int{2},
		TranslateToLang: "uk", DoNotTranslateLangs: []string{"en"},
	})
	channel := func() *tg.Channel {
		ch := &tg.Channel{ID: 7, AccessHash: 8, Title: "news", Broadcast: true, Left: true, Photo: &tg.ChatPhotoEmpty{}}
		ch.SetInNews(true)
		return ch
	}
	feed := func() *tg.FeedFeedMessages {
		out := &tg.FeedFeedMessages{
			Settings: *settings,
			Messages: []tg.MessageClass{&tg.Message{ID: 3, PeerID: &tg.PeerChannel{ChannelID: 7}, Date: 10, Message: "post", Post: true}},
			Chats:    []tg.ChatClass{channel()},
			Users:    []tg.UserClass{},
		}
		out.SetMaxPosition(pos)
		out.SetMinPosition(pos)
		out.SetReadMaxPosition(pos)
		return out
	}
	objects := map[string]func() bin.Object{
		"feed.feedMessages": func() bin.Object { return feed() },
		"feed.feedMessages empty": func() bin.Object {
			return &tg.FeedFeedMessages{Settings: *tgFeedSettings(domain.FeedSettings{}), Messages: []tg.MessageClass{}, Chats: []tg.ChatClass{}, Users: []tg.UserClass{}}
		},
		"feedSettings": func() bin.Object { return tgFeedSettings(domain.FeedSettings{}) },
		"updates(updateReadFeed)": func() bin.Object {
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateReadFeed{FilterID: 0, MaxPosition: pos}}, Date: 1}
		},
		"feed.forYouFeed": func() bin.Object {
			return &tg.FeedForYouFeed{Items: []tg.FeedItemClass{}, Chats: []tg.ChatClass{}, Users: []tg.UserClass{}}
		},
		"feed.interestCategories": func() bin.Object {
			return &tg.FeedInterestCategories{Categories: []tg.FeedInterestCategory{}, Selected: []int{}}
		},
		"feed.hiddenChannels": func() bin.Object {
			return &tg.FeedHiddenChannels{
				Count: 1, Items: []tg.FeedHiddenChannel{{Peer: &tg.PeerChannel{ChannelID: 7}, HiddenAt: 5}},
				Chats: []tg.ChatClass{channel()}, Users: []tg.UserClass{}, NextOffset: "",
			}
		},
		"channels.channelParticipant(self)": func() bin.Object {
			return &tg.ChannelsChannelParticipant{
				Participant: &tg.ChannelParticipantSelf{UserID: 1, InviterID: 1, Date: 2},
				Chats:       []tg.ChatClass{}, Users: []tg.UserClass{},
			}
		},
		"updates(join for_news)": func() bin.Object {
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateChannel{ChannelID: 7}}, Chats: []tg.ChatClass{channel()}, Date: 1}
		},
	}
	for _, profile := range []tlprofile.Profile{tlprofile.Profile235, tlprofile.Profile236, tlprofile.ProfileCanonical} {
		for name, build := range objects {
			var buf bin.Buffer
			if err := tlprofile.EncodeObject(profile, build(), &buf); err != nil {
				// Older profiles may not define a feed constructor at all;
				// only clients on those layers' successors call feed.*.
				if profile != tlprofile.ProfileCanonical && strings.Contains(err.Error(), "is unavailable in exact profile") {
					t.Logf("profile %d %s: not defined", profile, name)
					continue
				}
				t.Fatalf("profile %d %s encode: %v", profile, name, err)
			}
			if _, err := tlprofile.DecodeObject(profile, &buf, tlprofile.Limits{}); err != nil {
				t.Fatalf("profile %d %s decode: %v", profile, name, err)
			}
		}
	}

	// in_news survives on the newest profile.
	var buf bin.Buffer
	if err := tlprofile.EncodeObject(tlprofile.ProfileCanonical, feed(), &buf); err != nil {
		t.Fatalf("encode feed: %v", err)
	}
	decoded, err := tlprofile.DecodeObject(tlprofile.ProfileCanonical, &buf, tlprofile.Limits{})
	if err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	got, ok := decoded.(*tg.FeedFeedMessages)
	if !ok || len(got.Chats) != 1 || !got.Chats[0].(*tg.Channel).InNews {
		t.Fatalf("decoded feed = %#v, want channel with in_news", decoded)
	}
	if read, ok := got.GetReadMaxPosition(); !ok || read.ID != 3 {
		t.Fatalf("decoded read_max_position = %+v %v", read, ok)
	}
}
