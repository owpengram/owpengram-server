package domain

import "testing"

func TestChannelMessageReplyMentionUserID(t *testing.T) {
	const admin, member, channel, group = 10, 20, 2, 1
	channelPeer := Peer{Type: PeerTypeChannel, ID: channel}
	cases := []struct {
		name string
		msg  ChannelMessage
		want int64
	}{
		{"member message", ChannelMessage{SenderUserID: member, From: Peer{Type: PeerTypeUser, ID: member}}, member},
		{"channel post", ChannelMessage{SenderUserID: admin, Post: true, From: Peer{Type: PeerTypeUser, ID: admin}}, 0},
		{"discussion copy of a post", ChannelMessage{SenderUserID: admin, From: channelPeer,
			Forward: &MessageForward{From: channelPeer, ChannelPost: 11}}, 0},
		{"anonymous admin", ChannelMessage{SenderUserID: admin, From: Peer{Type: PeerTypeChannel, ID: group}}, 0},
		{"sent as channel", ChannelMessage{SenderUserID: admin, From: Peer{Type: PeerTypeUser, ID: admin}, SendAs: &channelPeer}, 0},
		{"send as self", ChannelMessage{SenderUserID: member, From: Peer{Type: PeerTypeUser, ID: member},
			SendAs: &Peer{Type: PeerTypeUser, ID: member}}, member},
		{"no sender", ChannelMessage{From: Peer{Type: PeerTypeUser, ID: member}}, 0},
	}
	for _, tc := range cases {
		if got := tc.msg.ReplyMentionUserID(); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}
