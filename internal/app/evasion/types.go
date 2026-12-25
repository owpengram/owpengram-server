package evasion

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

// Login history events.
const (
	EventSignup   = "signup"
	EventLogin    = "login"
	EventIPChange = "ip_change"
	EventBackfill = "backfill"
)

// Link actions, weakest first.
const (
	ActionFlag     = "flag"
	ActionRestrict = "restrict"
	ActionFreeze   = "freeze"
)

// Link reviews.
const (
	ReviewNone      = ""
	ReviewConfirmed = "confirmed"
	ReviewDismissed = "dismissed"
)

// ActorAuto is the actor name of automatic actions in the audit log.
const ActorAuto = "ban-evasion"

var (
	ErrInvalidNetwork = errors.New("invalid network")
	ErrInvalidExpiry  = errors.New("ban expiry must be in the future")
	ErrInvalidReview  = errors.New("review must be confirmed or dismissed")
	ErrNotFound       = errors.New("not found")
)

// LoginRecord is one login history row.
type LoginRecord struct {
	ID            int64     `json:"id,string"`
	UserID        int64     `json:"user_id,string"`
	AuthKeyID     int64     `json:"-"`
	SessionHash   string    `json:"session"`
	IP            string    `json:"ip"`
	Subnet        string    `json:"subnet"`
	Event         string    `json:"event"`
	DeviceModel   string    `json:"device_model"`
	Platform      string    `json:"platform"`
	SystemVersion string    `json:"system_version"`
	AppVersion    string    `json:"app_version"`
	APIID         int       `json:"api_id"`
	Layer         int       `json:"layer"`
	LangCode      string    `json:"lang_code"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
	LastSeenAt    time.Time `json:"last_seen_at"`
}

// ClientMeta is the client description that comes with a login or with a new
// connection of an existing session.
type ClientMeta struct {
	DeviceModel   string
	Platform      string
	SystemVersion string
	AppVersion    string
	APIID         int
	Layer         int
	LangCode      string
}

// ProfileChange is one name/username/title change.
type ProfileChange struct {
	ID        int64     `json:"id,string"`
	PeerType  string    `json:"peer_type"`
	PeerID    int64     `json:"peer_id,string"`
	Field     string    `json:"field"`
	OldValue  string    `json:"old_value"`
	NewValue  string    `json:"new_value"`
	ChangedAt time.Time `json:"changed_at"`
}

// Link is a scored link between two accounts. For stored links UserID is the
// account that signed up or logged in and LinkedUserID the frozen account it
// matched.
type Link struct {
	UserID       int64      `json:"user_id,string"`
	LinkedUserID int64      `json:"linked_user_id,string"`
	Score        int        `json:"score"`
	Reasons      []Reason   `json:"reasons"`
	Action       string     `json:"action"`
	Review       string     `json:"review"`
	ReviewedBy   string     `json:"reviewed_by,omitempty"`
	ReviewedAt   *time.Time `json:"reviewed_at,omitempty"`
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`
}

// LinkFilter selects stored links for the admin queue.
type LinkFilter struct {
	// Status: "open" (not reviewed, default), "all", "confirmed", "dismissed".
	Status   string
	MinScore int
	Limit    int
}

// Restriction is the "restricted" mode of an account.
type Restriction struct {
	UserID       int64      `json:"user_id,string"`
	LinkedUserID int64      `json:"linked_user_id,string"`
	Score        int        `json:"score"`
	Reason       string     `json:"reason"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	ClearedBy    string     `json:"cleared_by,omitempty"`
	ClearedAt    *time.Time `json:"cleared_at,omitempty"`
}

// Active reports whether the restriction is in force.
func (r Restriction) Active() bool { return r.UserID != 0 && r.ClearedAt == nil }

// IPBan is a manual IP or subnet ban.
type IPBan struct {
	ID        int64        `json:"id,string"`
	Network   netip.Prefix `json:"-"`
	Text      string       `json:"network"`
	Reason    string       `json:"reason"`
	Actor     string       `json:"actor"`
	CreatedAt time.Time    `json:"created_at"`
	ExpiresAt time.Time    `json:"expires_at"`
	LiftedBy  string       `json:"lifted_by,omitempty"`
	LiftedAt  *time.Time   `json:"lifted_at,omitempty"`
	Active    bool         `json:"active"`
}

// ActiveFreeze is the part of an account freeze the engine needs.
type ActiveFreeze struct {
	UserID    int64
	Until     time.Time
	AppealURL string
	Reason    string
}

// Store is the persistence the engine needs (internal/store/postgres.EvasionStore).
type Store interface {
	// Login history.
	RecordLogin(ctx context.Context, rec LoginRecord) error
	TouchLogin(ctx context.Context, authKeyID int64, ip, subnet string, meta ClientMeta) error
	LoginHistory(ctx context.Context, userID int64, limit int) ([]LoginRecord, error)
	CountSignups(ctx context.Context, ip, subnet string, since time.Time) (byIP, bySubnet int, err error)
	ProfileHistory(ctx context.Context, peerType string, peerID int64, limit int) ([]ProfileChange, error)
	PruneHistory(ctx context.Context, before time.Time, limit int) (int64, error)

	// Signals.
	LoadProfiles(ctx context.Context, userIDs []int64, since time.Time) (map[int64]*Profile, error)
	// SignalCandidates returns accounts that share a session key, IP, subnet
	// or device with p (seen since since). frozenOnly limits them to
	// accounts with an active freeze.
	SignalCandidates(ctx context.Context, p *Profile, since time.Time, frozenOnly bool, limit int) ([]int64, error)
	// NameCandidates returns accounts whose email or username stems contain
	// one of the given stems. frozenOnly as above.
	NameCandidates(ctx context.Context, stems []string, frozenOnly bool, limit int) ([]int64, error)
	// AccountsPerIP counts distinct accounts seen on each IP since since.
	AccountsPerIP(ctx context.Context, ips []string, since time.Time) (map[string]int, error)
	AccountsPerSubnet(ctx context.Context, subnets []string, since time.Time) (map[string]int, error)
	ActiveFreezes(ctx context.Context, userIDs []int64) (map[int64]ActiveFreeze, error)

	// Links.
	UpsertLink(ctx context.Context, l Link) (Link, error)
	SetLinkAction(ctx context.Context, userID, linkedUserID int64, action string) error
	ReviewLink(ctx context.Context, userID, linkedUserID int64, review, actor string) (bool, error)
	ListLinks(ctx context.Context, f LinkFilter) ([]Link, error)
	LinksOfUser(ctx context.Context, userID int64) ([]Link, error)

	// Restricted mode.
	Restrict(ctx context.Context, r Restriction) (bool, error)
	ClearRestriction(ctx context.Context, userID int64, actor string) (bool, error)
	Restriction(ctx context.Context, userID int64) (Restriction, bool, error)
	ActiveRestrictedUsers(ctx context.Context) ([]int64, error)
	ListRestrictions(ctx context.Context, activeOnly bool, limit int) ([]Restriction, error)

	// Contacts / bots for the restricted-mode gates.
	IsContactEitherWay(ctx context.Context, a, b int64) (bool, error)
	IsBotOrSystem(ctx context.Context, userID int64) (bool, error)
	NonContactInvitees(ctx context.Context, actor int64, invitees []int64) (int, error)

	// Force-add counting.
	CountMemberAdds(ctx context.Context, actor int64, since time.Time) (int, error)
	RecordMemberAdds(ctx context.Context, actor, channelID int64, added int) error
	PruneMemberAdds(ctx context.Context, before time.Time) (int64, error)

	// IP bans.
	AddIPBan(ctx context.Context, b IPBan) (IPBan, error)
	LiftIPBan(ctx context.Context, id int64, actor string) (bool, error)
	ListIPBans(ctx context.Context, includeInactive bool, limit int) ([]IPBan, error)

	// Freeze network helpers.
	OwnedChannels(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
	OwnedBots(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
}
