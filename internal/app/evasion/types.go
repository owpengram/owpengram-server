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

var (
	ErrInvalidNetwork = errors.New("invalid network")
	ErrInvalidExpiry  = errors.New("ban expiry must be in the future")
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

// Link is a scored hint that two accounts may belong to one person. It is
// computed on demand for the admin panel and never stored or acted on.
type Link struct {
	UserID       int64    `json:"user_id,string"`
	LinkedUserID int64    `json:"linked_user_id,string"`
	Score        int      `json:"score"`
	Reasons      []Reason `json:"reasons"`
}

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

// Store is the persistence the service needs (internal/store/postgres.EvasionStore).
type Store interface {
	// Login history.
	RecordLogin(ctx context.Context, rec LoginRecord) error
	TouchLogin(ctx context.Context, authKeyID int64, ip, subnet string, meta ClientMeta) error
	LoginHistory(ctx context.Context, userID int64, limit int) ([]LoginRecord, error)
	ProfileHistory(ctx context.Context, peerType string, peerID int64, limit int) ([]ProfileChange, error)
	PruneHistory(ctx context.Context, before time.Time, limit int) (int64, error)

	// Signals for the on-demand linked-accounts scan.
	LoadProfiles(ctx context.Context, userIDs []int64, since time.Time) (map[int64]*Profile, error)
	// SignalCandidates returns accounts that share a session key, IP, subnet
	// or device with p (seen since since).
	SignalCandidates(ctx context.Context, p *Profile, since time.Time, limit int) ([]int64, error)
	// NameCandidates returns accounts whose email or username stems contain
	// one of the given stems.
	NameCandidates(ctx context.Context, stems []string, limit int) ([]int64, error)
	// AccountsPerIP counts distinct accounts seen on each IP since since.
	AccountsPerIP(ctx context.Context, ips []string, since time.Time) (map[string]int, error)
	AccountsPerSubnet(ctx context.Context, subnets []string, since time.Time) (map[string]int, error)

	// IP bans.
	AddIPBan(ctx context.Context, b IPBan) (IPBan, error)
	LiftIPBan(ctx context.Context, id int64, actor string) (bool, error)
	ListIPBans(ctx context.Context, includeInactive bool, limit int) ([]IPBan, error)

	// Freeze network helpers.
	OwnedChannels(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
	OwnedBots(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
}
