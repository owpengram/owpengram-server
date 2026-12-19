package botapi

import (
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: message_auto_delete_timer_changed.
func TestAPIMessageAutoDeleteTimerChanged(t *testing.T) {
	group := []domain.Channel{{ID: 77, Title: "G", Megagroup: true}}
	users := []domain.User{{ID: 5, FirstName: "Ann"}}
	channelMsg := domain.Message{ID: 10, Date: 100, Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77},
		From:          domain.Peer{Type: domain.PeerTypeUser, ID: 5},
		ChannelAction: &domain.ChannelMessageAction{Type: domain.ChannelActionSetMessagesTTL, TTLPeriod: 86400}}
	out := apiMessageJSON(t, channelMsg, nil, users, group)
	timer, ok := out["message_auto_delete_timer_changed"].(map[string]any)
	if !ok || timer["message_auto_delete_time"] != float64(86400) {
		t.Fatalf("channel timer = %v", out)
	}
	off := channelMsg
	off.ChannelAction = &domain.ChannelMessageAction{Type: domain.ChannelActionSetMessagesTTL}
	out = apiMessageJSON(t, off, nil, users, group)
	if timer := out["message_auto_delete_timer_changed"].(map[string]any); timer["message_auto_delete_time"] != float64(0) {
		t.Fatalf("timer off = %v", out)
	}

	private := domain.Message{ID: 11, Date: 100, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 5},
		From: domain.Peer{Type: domain.PeerTypeUser, ID: 5},
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindService,
			ServiceAction: &domain.MessageServiceAction{Kind: domain.MessageServiceActionSetMessagesTTL, TTLPeriod: 604800}}}
	out = apiMessageJSON(t, private, nil, users, nil)
	if timer := out["message_auto_delete_timer_changed"].(map[string]any); timer["message_auto_delete_time"] != float64(604800) {
		t.Fatalf("private timer = %v", out)
	}
}
