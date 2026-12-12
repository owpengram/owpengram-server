package premiumtext

import (
	"fmt"
	"strings"
)

// promoFeatures is every Premium feature id this server may list in the
// app config key premium_promo_order, in display order.
//
// Only ids the iOS client knows belong here: iOS discards the whole server
// list (and falls back to its built-in one, which shows everything) as soon
// as it meets one id it does not recognise. Desktop, Android and Web skip
// unknown ids, and Web shows nothing at all without the key. "gifts" is
// unknown to iOS and Desktop calls the disable-sharing feature
// "no_forwards" (the others "pm_noforwards"), so neither is listed.
var promoFeatures = []string{
	"stories",
	"more_upload",
	"double_limits",
	"last_seen",
	"voice_to_text",
	"faster_download",
	"translations",
	"ai_compose",
	"rich_formatting",
	"animated_emoji",
	"emoji_status",
	"effects",
	"saved_tags",
	"peer_colors",
	"wallpapers",
	"profile_badge",
	"message_privacy",
	"advanced_chat_management",
	"infinite_reactions",
	"animated_userpics",
	"business",
	"no_ads",
	"premium_stickers",
	"todo",
	"pm_noforwards",
	"folder_tags",
	"app_icons",
}

// DefaultPromoHide lists the features hidden from the Premium screen by
// default (TELESRV_PREMIUM_PROMO_HIDE):
//
//   - no_ads: this server shows no ads to anyone, so it is not a perk;
//   - premium_stickers: the full-screen premium sticker effects are missing;
//   - todo, pm_noforwards, folder_tags: not Premium perks on this server;
//   - app_icons: the clients ship no Premium-only app icons.
var DefaultPromoHide = []string{"no_ads", "premium_stickers", "todo", "pm_noforwards", "folder_tags", "app_icons"}

// PromoHideNone is the TELESRV_PREMIUM_PROMO_HIDE value that hides nothing.
const PromoHideNone = "none"

// KnownPromoFeature reports whether id may appear in premium_promo_order.
func KnownPromoFeature(id string) bool {
	for _, known := range promoFeatures {
		if known == id {
			return true
		}
	}
	return false
}

// ParsePromoHide validates a TELESRV_PREMIUM_PROMO_HIDE list. "none" alone
// hides nothing; any other entry must be a known feature id.
func ParsePromoHide(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if id == PromoHideNone {
			if len(values) != 1 {
				return nil, fmt.Errorf("%q must be the only entry", PromoHideNone)
			}
			return []string{}, nil
		}
		if !KnownPromoFeature(id) {
			return nil, fmt.Errorf("unknown Premium feature %q (known: %s)", id, strings.Join(promoFeatures, ", "))
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// PromoOrder returns the premium_promo_order list: every known feature in
// display order, minus hide.
func PromoOrder(hide []string) []string {
	hidden := make(map[string]struct{}, len(hide))
	for _, id := range hide {
		hidden[strings.ToLower(strings.TrimSpace(id))] = struct{}{}
	}
	out := make([]string, 0, len(promoFeatures))
	for _, id := range promoFeatures {
		if _, skip := hidden[id]; !skip {
			out = append(out, id)
		}
	}
	return out
}

// PromoSectionVisible reports whether a help.getPremiumPromo video section
// may be sent. Sections are named after feature ids; a hidden feature's
// video goes too. Sections this package does not know (sub-features such
// as "stories__stealth_mode") stay.
func PromoSectionVisible(section string, hide []string) bool {
	section = strings.ToLower(strings.TrimSpace(section))
	for _, id := range hide {
		if strings.ToLower(strings.TrimSpace(id)) == section {
			return false
		}
	}
	// Desktop's spelling of the disable-sharing feature follows pm_noforwards.
	if section == "no_forwards" {
		return PromoSectionVisible("pm_noforwards", hide)
	}
	return true
}
