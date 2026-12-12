// Package premiumtext keeps the user-visible Premium copy true on any
// self-hosted server: the per-tier limit numbers this server really enforces,
// the Premium feature list (premium_promo_order) it can really deliver, and
// helpers that format them.
//
// It depends only on domain, so the langpack service, the help service and
// the @PremiumBot mini app can all share one value.
package premiumtext

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"

	"telesrv/internal/domain"
)

// Limits are the per-tier limits shown to users: the enforced, configurable
// domain.PremiumLimits plus the fixed limits that live elsewhere in the
// server, and the client-side account count.
type Limits struct {
	domain.PremiumLimits

	// Reactions is the per-user reaction count on one message
	// (domain.MessageReactionsUserMax).
	Reactions domain.PremiumLimitPair
	// AITones is the number of saved AI compose tones
	// (domain.AIComposeToneSavedLimit*).
	AITones domain.PremiumLimitPair
	// Accounts is a client-side limit (one app, several logins); the server
	// never enforces it and the copy keeps the clients' own numbers.
	Accounts domain.PremiumLimitPair
}

const (
	mib = int64(1) << 20
	gib = int64(1) << 30
)

// FromPremiumLimits wraps the server's enforced limits with the fixed ones.
func FromPremiumLimits(p domain.PremiumLimits) Limits {
	return Limits{
		PremiumLimits: p,
		Reactions:     domain.PremiumLimitPair{Default: domain.MessageReactionsUserMax(false), Premium: domain.MessageReactionsUserMax(true)},
		AITones:       domain.PremiumLimitPair{Default: domain.AIComposeToneSavedLimitDefault, Premium: domain.AIComposeToneSavedLimitPremium},
		Accounts:      domain.PremiumLimitPair{Default: 3, Premium: 4},
	}
}

// DefaultLimits returns the code defaults (domain.DefaultPremiumLimits).
func DefaultLimits() Limits {
	return FromPremiumLimits(domain.DefaultPremiumLimits())
}

// Current returns the limits this server enforces right now
// (domain.CurrentPremiumLimits, installed from TELESRV_*_LIMIT_* at start).
func Current() Limits {
	return FromPremiumLimits(domain.CurrentPremiumLimits())
}

// Normalized replaces every non-positive value with its default, so a
// partially filled value is always complete.
func (l Limits) Normalized() Limits {
	d := DefaultLimits()
	fix64 := func(v *int64, def int64) {
		if *v <= 0 {
			*v = def
		}
	}
	fix := func(p *domain.PremiumLimitPair, def domain.PremiumLimitPair) {
		if p.Default <= 0 {
			p.Default = def.Default
		}
		if p.Premium <= 0 {
			p.Premium = def.Premium
		}
	}
	fix64(&l.UploadMaxFileBytes.Default, d.UploadMaxFileBytes.Default)
	fix64(&l.UploadMaxFileBytes.Premium, d.UploadMaxFileBytes.Premium)
	fix(&l.Channels, d.Channels)
	fix(&l.PublicChannels, d.PublicChannels)
	fix(&l.DialogFilters, d.DialogFilters)
	fix(&l.DialogFiltersChats, d.DialogFiltersChats)
	fix(&l.CaptionLength, d.CaptionLength)
	fix(&l.SavedGifs, d.SavedGifs)
	fix(&l.FavedStickers, d.FavedStickers)
	fix(&l.DialogsPinned, d.DialogsPinned)
	fix(&l.DialogsFolderPinned, d.DialogsFolderPinned)
	fix(&l.SavedDialogsPinned, d.SavedDialogsPinned)
	fix(&l.AboutLength, d.AboutLength)
	fix(&l.Reactions, d.Reactions)
	fix(&l.AITones, d.AITones)
	fix(&l.Accounts, d.Accounts)
	return l
}

// Fingerprint is a stable digest of every value; it changes whenever any
// number shown to users changes.
func (l Limits) Fingerprint() string {
	l = l.Normalized()
	sum := sha256.Sum256([]byte(fmt.Sprintf("%+v", l)))
	return hex.EncodeToString(sum[:12])
}

// FormatBytes renders a file-size limit the way the clients' copy does:
// whole gigabytes as "N GB", anything else in megabytes ("256 MB").
func FormatBytes(n int64) string {
	num, unit := SizeParts(n)
	return num + " " + unit
}

// SizeParts splits FormatBytes into the number and its unit ("GB" or "MB").
func SizeParts(n int64) (string, string) {
	if n >= gib && n%gib == 0 {
		return strconv.FormatInt(n/gib, 10), "GB"
	}
	mb := (n + mib/2) / mib
	if mb < 1 {
		mb = 1
	}
	return strconv.FormatInt(mb, 10), "MB"
}
