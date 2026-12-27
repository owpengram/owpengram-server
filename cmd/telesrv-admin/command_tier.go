package main

import "strings"

// Two tiers of operator commands (owner decision 2026-12-27).
//
// A routine command is a reversible edit: a name, a flag switched off, a
// catalog entry, a setting. The console saves it straight away without asking
// for a reason, so the panel fills the reason in itself; the command row and
// the audit log still record who ran it, against what, and the full request.
//
// Everything else -- deleting, freezing, marking scam, revoking, money moves,
// broadcasts, anything that reaches many accounts, restarts -- keeps requiring
// an operator-written reason. The domain service enforces that, so a command
// that is not listed here cannot be run without one.
//
// The list is by the command prefix handlers pass to commandMetaFromAPI.
// Commands whose tier depends on the request (freeze vs unfreeze, marking vs
// clearing scam) are decided in their handler via commandMetaFromAPITier.
var routineCommands = map[string]bool{
	// Profile and appearance of accounts, bots and chats.
	"set-profile":               true,
	"set-username":              true,
	"set-avatar":                true,
	"set-avatar-video":          true,
	"set-account-color":         true,
	"set-account-emoji-status":  true,
	"set-bot-info":              true,
	"set-channel-avatar":        true,
	"set-channel-settings":      true,
	"set-channel-username":      true,
	"set-channel-color":         true,
	"set-channel-emoji-status":  true,
	"set-channel-feed-excluded": true,
	"create-bot":                true,
	// Marks that are switched on and off.
	"set-verified":         true,
	"set-channel-verified": true,
	"set-support":          true,
	"grant-premium":        true,
	// Catalogs: stickers, emoji, GIFs, gifts, wallpapers, verification icons.
	"create-sticker-set":               true,
	"rename-sticker-set":               true,
	"add-sticker-to-set":               true,
	"set-sticker-set-archived":         true,
	"set-sticker-set-sort-order":       true,
	"import-sticker-packs":             true,
	"upload-sticker-pack":              true,
	"install-sticker-pack":             true,
	"create-gif-catalog-entry":         true,
	"set-gif-catalog-enabled":          true,
	"set-gif-catalog-sort-order":       true,
	"set-gif-catalog-category":         true,
	"import-gif-packs":                 true,
	"upload-gif-pack":                  true,
	"install-gif-pack":                 true,
	"create-star-gift-catalog-entry":   true,
	"set-star-gift-catalog-enabled":    true,
	"set-star-gift-catalog-sort-order": true,
	"upload-gift-pack":                 true,
	"import-gift-pack":                 true,
	"create-gallery-wallpaper":         true,
	"edit-gallery-wallpaper":           true,
	"set-gallery-wallpaper-hidden":     true,
	"reorder-gallery-wallpapers":       true,
	"upsert-verification-icon":         true,
	"set-verification-icon-active":     true,
	"set-attach-menu-bot-review":       true,
	"premium-plan":                     true,
	"mint-collectible-username":        true,
	// Ratings.
	"recompute-account-rating": true,
	"adjust-account-rating":    true,
	// Third-party verifiers: granting and pausing; revoking is not routine.
	"grant-bot-verifier":       true,
	"set-bot-verifier-enabled": true,
	// Server settings.
	"set-server-identity":             true,
	"set-welcome-message-templates":   true,
	"set-login-code-message-template": true,
	"upload-server-icon":              true,
	"remove-server-icon":              true,
	"update-server-env":               true,
	"configure-storage":               true,
	"complete-setup":                  true,
	"cryptopay-settings":              true,
	"cryptopay-provider":              true,
	"cryptopay-provider-extra":        true,
	"payments-provider-enabled":       true,
	"stats-note-add":                  true,
	"stats-note-delete":               true,
	// Operators: creating one and editing access/password. Deleting is not routine.
	"admin-operator-create":   true,
	"admin-operator-access":   true,
	"admin-operator-password": true,
	// Taking an application into review only assigns it to the operator.
	"claim-verification": true,
	// Undoing a restriction.
	"evasion-ip-ban-lift": true,
}

// routineReasonPlaceholder is the reason stored for a routine command saved
// without one. The audit log shows it as "Routine edit".
const routineReasonPlaceholder = "Routine edit (no reason given)"

// isRoutineCommand reports whether prefix may run without an operator reason.
func isRoutineCommand(prefix string) bool {
	return routineCommands[strings.TrimSpace(prefix)]
}

// routineReason returns the reason to store: the operator's own when they gave
// one, else the placeholder for a routine command, else "" (which the domain
// service rejects, as it should for a destructive or mass command).
func routineReason(reason string, routine bool) string {
	reason = strings.TrimSpace(reason)
	if reason == "" && routine {
		return routineReasonPlaceholder
	}
	return reason
}
