package domain

// PrivateChatWallpaperState is one side of a private chat's wallpaper
// (messages.setChatWallPaper on a user peer). Each participant owns their own
// row: userFull.wallpaper is the owner's Wallpaper and
// userFull.wallpaper_overridden is Overridden.
//
// Overridden means the other participant forced Wallpaper on this owner with
// for_both and the owner has not reverted or replaced it yet. Previous is the
// owner's own wallpaper from just before that first override (nil: none), the
// target of a later revert.
type PrivateChatWallpaperState struct {
	Wallpaper  *Wallpaper
	Overridden bool
	Previous   *Wallpaper
}

// IsZero reports whether the state carries nothing worth persisting.
func (s PrivateChatWallpaperState) IsZero() bool {
	return s.Wallpaper == nil && !s.Overridden && s.Previous == nil
}

// Clone returns a detached copy.
func (s PrivateChatWallpaperState) Clone() PrivateChatWallpaperState {
	return PrivateChatWallpaperState{
		Wallpaper:  CloneWallpaperPtr(s.Wallpaper),
		Overridden: s.Overridden,
		Previous:   CloneWallpaperPtr(s.Previous),
	}
}

// Equal compares two states by value.
func (s PrivateChatWallpaperState) Equal(other PrivateChatWallpaperState) bool {
	return s.Overridden == other.Overridden &&
		WallpaperEqual(s.Wallpaper, other.Wallpaper) &&
		WallpaperEqual(s.Previous, other.Previous)
}

// PrivateChatWallpaperMode is the kind of messages.setChatWallPaper call.
type PrivateChatWallpaperMode string

const (
	// PrivateChatWallpaperSet installs a wallpaper (an explicit inputWallPaper*
	// or the one carried by an earlier service message, see FromMessageID).
	PrivateChatWallpaperSet PrivateChatWallpaperMode = "set"
	// PrivateChatWallpaperRemove drops the caller's wallpaper (no wallpaper, no
	// id, no revert): the chat falls back to the global background.
	PrivateChatWallpaperRemove PrivateChatWallpaperMode = "remove"
	// PrivateChatWallpaperRevert undoes the other side's for_both override on
	// the caller's side only, restoring the caller's previous wallpaper.
	PrivateChatWallpaperRevert PrivateChatWallpaperMode = "revert"
)

// ApplyPrivateChatWallpaper is the pure state machine behind
// messages.setChatWallPaper. self belongs to the caller, peer to the other
// participant; peerWritable=false (self chat, or the peer blocked the caller)
// keeps the peer side untouched even for for_both.
func ApplyPrivateChatWallpaper(mode PrivateChatWallpaperMode, wallpaper *Wallpaper, forBoth, peerWritable bool, self, peer PrivateChatWallpaperState) (PrivateChatWallpaperState, PrivateChatWallpaperState) {
	switch mode {
	case PrivateChatWallpaperSet:
		// The caller's own choice always replaces an override that was forced
		// on them, so nothing remains to revert.
		self = PrivateChatWallpaperState{Wallpaper: CloneWallpaperPtr(wallpaper)}
		if forBoth && peerWritable {
			if !peer.Overridden {
				// Remember the peer's own wallpaper only on the first override:
				// a second for_both must not make the forced one "previous".
				peer.Previous = CloneWallpaperPtr(peer.Wallpaper)
			}
			peer.Wallpaper = CloneWallpaperPtr(wallpaper)
			peer.Overridden = true
		}
	case PrivateChatWallpaperRemove:
		self = PrivateChatWallpaperState{}
	case PrivateChatWallpaperRevert:
		if self.Overridden {
			self = PrivateChatWallpaperState{Wallpaper: CloneWallpaperPtr(self.Previous)}
		}
	}
	return self, peer
}

// MessageChatWallpaperAction is the payload of messageActionSetChatWallPaper
// in a private chat.
type MessageChatWallpaperAction struct {
	Wallpaper Wallpaper `json:"wallpaper"`
	// Same: the sender applied the wallpaper the other side offered in an
	// earlier messageActionSetChatWallPaper (messages.setChatWallPaper id=).
	Same bool `json:"same,omitempty"`
	// ForBoth: the sender (Premium) forced the wallpaper on both sides.
	ForBoth bool `json:"for_both,omitempty"`
}

// SetPrivateChatWallpaperRequest is one messages.setChatWallPaper call on a
// user peer, already authenticated, premium-checked and decoded by the RPC
// edge.
type SetPrivateChatWallpaperRequest struct {
	OwnerUserID int64
	PeerUserID  int64
	Mode        PrivateChatWallpaperMode
	// Wallpaper is the explicit wallpaper for Mode=set without FromMessageID.
	Wallpaper *Wallpaper
	// FromMessageID applies the wallpaper of a messageActionSetChatWallPaper
	// message in the owner's box of this chat (the "apply" button). Settings,
	// when set, replace that wallpaper's settings.
	FromMessageID int
	Settings      *WallpaperSettings
	ForBoth       bool
	Date          int

	OriginAuthKeyID  [8]byte
	OriginSessionID  int64
	RecipientBlocked bool
}

// SetPrivateChatWallpaperResult reports both sides after the call. Send is
// set (HasMessage) when a service message was appended to the chat.
type SetPrivateChatWallpaperResult struct {
	Self        PrivateChatWallpaperState
	Peer        PrivateChatWallpaperState
	SelfChanged bool
	PeerChanged bool
	HasMessage  bool
	Send        SendPrivateTextResult
}

// PrivateChatWallpaperUpdate is what a store reports after an atomic pair
// mutation.
type PrivateChatWallpaperUpdate struct {
	Self        PrivateChatWallpaperState
	Peer        PrivateChatWallpaperState
	SelfChanged bool
	PeerChanged bool
}
