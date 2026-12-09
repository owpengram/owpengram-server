package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
)

// Layers 234-237 retag or extend objects the server already builds (dialogs
// and difference results gain topics, dialog/peerSettings gain spam flags,
// authorization gains sim_bind_primary, sponsored messages gain
// first_after_posts, ...). Every supported profile must still encode them
// without error or panic and decode them back to the canonical type, and the
// new optional members must only survive on the layers that define them.
func TestLayer237ChangedObjectsEncodeForEveryProfile(t *testing.T) {
	dialog := func() *tg.Dialog {
		return &tg.Dialog{Spam: true, Peer: &tg.PeerUser{UserID: 2}, TopMessage: 1}
	}
	state := tg.UpdatesState{Pts: 1, Qts: 0, Date: 3, Seq: 0}
	objects := map[string]func() bin.Object{
		"messages.dialogs": func() bin.Object {
			return &tg.MessagesDialogs{Dialogs: []tg.DialogClass{dialog()}}
		},
		"messages.dialogsSlice": func() bin.Object {
			return &tg.MessagesDialogsSlice{Count: 1, Dialogs: []tg.DialogClass{dialog()}}
		},
		"messages.peerDialogs": func() bin.Object {
			return &tg.MessagesPeerDialogs{Dialogs: []tg.DialogClass{dialog()}, State: state}
		},
		"updates.difference": func() bin.Object {
			return &tg.UpdatesDifference{State: state}
		},
		"updates.differenceSlice": func() bin.Object {
			return &tg.UpdatesDifferenceSlice{IntermediateState: state}
		},
		"updates.channelDifference": func() bin.Object {
			return &tg.UpdatesChannelDifference{Pts: 2}
		},
		"updates.channelDifferenceTooLong": func() bin.Object {
			return &tg.UpdatesChannelDifferenceTooLong{Dialog: dialog()}
		},
		"messages.forumTopics": func() bin.Object {
			return &tg.MessagesForumTopics{TopIcons: []int64{5}, Pts: 1}
		},
		"peerSettings": func() bin.Object {
			return &tg.PeerSettings{Spam: true, ReportSpam: true, BotOwnerID: 9}
		},
		"authorization": func() bin.Object {
			return &tg.Authorization{
				Current: true, SimBindPrimary: true, Hash: 1, DeviceModel: "d", Platform: "p",
				SystemVersion: "s", APIID: 1, AppName: "a", AppVersion: "v", DateCreated: 1,
				DateActive: 2, IP: "127.0.0.1", Country: "UA", Region: "",
			}
		},
		"messages.sponsoredMessages": func() bin.Object {
			return &tg.MessagesSponsoredMessages{FirstAfterPosts: 3}
		},
		"updateChannelTooLong": func() bin.Object {
			return &tg.UpdateChannelTooLong{ChannelID: 7, Pts: 2, LastMsgID: 4, LastMsgDate: 5}
		},
		"draftMessage": func() bin.Object {
			return &tg.DraftMessage{Message: "draft", Date: 1}
		},
	}

	for profile := tlprofile.Profile225; profile <= tlprofile.ProfileCanonical; profile++ {
		if _, ok := tlprofile.ResolveProfile(int(profile)); !ok {
			t.Fatalf("profile %d is not admitted by the TL library", profile)
		}
		for name, build := range objects {
			var buf bin.Buffer
			if err := tlprofile.EncodeObject(profile, build(), &buf); err != nil {
				t.Fatalf("profile %d %s encode: %v", profile, name, err)
			}
			if _, err := tlprofile.DecodeObject(profile, &buf, tlprofile.Limits{}); err != nil {
				t.Fatalf("profile %d %s decode: %v", profile, name, err)
			}
		}
	}

	roundTrip := func(profile tlprofile.Profile, obj bin.Object) bin.Object {
		t.Helper()
		var buf bin.Buffer
		if err := tlprofile.EncodeObject(profile, obj, &buf); err != nil {
			t.Fatalf("profile %d encode %T: %v", profile, obj, err)
		}
		decoded, err := tlprofile.DecodeObject(profile, &buf, tlprofile.Limits{})
		if err != nil {
			t.Fatalf("profile %d decode %T: %v", profile, obj, err)
		}
		return decoded
	}
	// dialog.spam is Layer 235: dropped for 234, kept for 235+.
	for _, tc := range []struct {
		profile tlprofile.Profile
		want    bool
	}{{tlprofile.Profile233, false}, {tlprofile.Profile234, false}, {tlprofile.Profile235, true}, {tlprofile.ProfileCanonical, true}} {
		got, ok := roundTrip(tc.profile, &tg.MessagesDialogs{Dialogs: []tg.DialogClass{dialog()}}).(*tg.MessagesDialogs)
		if !ok || len(got.Dialogs) != 1 {
			t.Fatalf("profile %d messages.dialogs decoded %#v", tc.profile, got)
		}
		if spam := got.Dialogs[0].(*tg.Dialog).Spam; spam != tc.want {
			t.Fatalf("profile %d dialog.spam = %v, want %v", tc.profile, spam, tc.want)
		}
	}
	// authorization.sim_bind_primary is Layer 237 only.
	for _, tc := range []struct {
		profile tlprofile.Profile
		want    bool
	}{{tlprofile.Profile225, false}, {tlprofile.Profile236, false}, {tlprofile.ProfileCanonical, true}} {
		auth, ok := roundTrip(tc.profile, objects["authorization"]()).(*tg.Authorization)
		if !ok {
			t.Fatalf("profile %d authorization decoded to %T", tc.profile, auth)
		}
		if auth.SimBindPrimary != tc.want || !auth.Current {
			t.Fatalf("profile %d authorization = %+v, want sim_bind_primary %v", tc.profile, auth, tc.want)
		}
	}
}

// Layer 235 retags channels.joinChannel (adds for_news). Older clients still
// send the historical ID; both must decode to the canonical request the
// router registers.
func TestLayer237JoinChannelRequestDecodesForEveryProfile(t *testing.T) {
	for profile := tlprofile.Profile225; profile <= tlprofile.ProfileCanonical; profile++ {
		req := &tg.ChannelsJoinChannelRequest{Channel: &tg.InputChannel{ChannelID: 11, AccessHash: 12}}
		var buf bin.Buffer
		if err := tlprofile.EncodeObject(profile, req, &buf); err != nil {
			t.Fatalf("profile %d encode: %v", profile, err)
		}
		decoded, err := tlprofile.DecodeObject(profile, &buf, tlprofile.Limits{})
		if err != nil {
			t.Fatalf("profile %d decode: %v", profile, err)
		}
		got, ok := decoded.(*tg.ChannelsJoinChannelRequest)
		if !ok {
			t.Fatalf("profile %d decoded %T, want *tg.ChannelsJoinChannelRequest", profile, decoded)
		}
		channel, ok := got.Channel.(*tg.InputChannel)
		if !ok || channel.ChannelID != 11 || channel.AccessHash != 12 {
			t.Fatalf("profile %d channel = %#v", profile, got.Channel)
		}
	}
}
