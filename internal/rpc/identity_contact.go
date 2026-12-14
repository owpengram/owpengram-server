package rpc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Shared contacts and consent notices on servers whose identity hides phones
// (release/EMAIL_IDENTITY_CONTRACT.md §3–§5). On phone servers none of this
// runs: callers branch on domain.ServerHidesPhone() first.

// standInPhoneResolver is the optional users.Service capability that maps a
// stand-in phone the sender already holds (or an encoded email) to its
// account, under the same AddedByPhone privacy gate as contacts.resolvePhone.
type standInPhoneResolver interface {
	ResolveStandInPhone(ctx context.Context, currentUserID int64, phone string) (domain.User, bool, error)
}

// identityMessageContact rewrites a contact card being sent by senderID:
//   - the sender's own stand-in (share my contact, a bot's request_contact
//     button, a mini app's requestContact): phone_number "", user_id = sender,
//     and a vcard with the sender's email. The send itself is the consent;
//     clients confirm it before sending;
//   - any other stand-in: phone_number "", user_id resolved, no email;
//   - any other number (a phonebook entry): kept, user_id only through the
//     identity lookup (an encoded email), never by phone.
//
// Stand-in TEL lines are removed from every client-supplied vcard.
func (r *Router) identityMessageContact(ctx context.Context, senderID int64, contact domain.MessageContact) domain.MessageContact {
	identity := domain.CurrentIdentityMethod()
	phone := strings.TrimSpace(contact.PhoneNumber)
	var self domain.User
	if r.deps.Users != nil && senderID != 0 {
		if u, err := r.deps.Users.Self(ctx, senderID); err == nil {
			self = u
		}
	}
	if phone != "" && self.ID != 0 && isOwnIdentityPhone(phone, self) {
		first, last := contact.FirstName, contact.LastName
		if strings.TrimSpace(first) == "" && strings.TrimSpace(last) == "" {
			first, last = self.FirstName, self.LastName
		}
		vcard := identity.StripStandInVcardPhones(contact.Vcard)
		if identity.Kind.UsesEmail() && self.SignupEmail != "" {
			vcard = domain.OwnIdentityVcard(first, last, self.SignupEmail)
		}
		return domain.MessageContact{FirstName: first, LastName: last, Vcard: vcard, UserID: senderID}
	}
	contact.Vcard = identity.StripStandInVcardPhones(contact.Vcard)
	if phone == "" {
		return contact
	}
	if identity.IsStandInPhone(phone) {
		contact.PhoneNumber = ""
		contact.UserID = r.resolveStandInContactUserID(ctx, senderID, phone)
		return contact
	}
	contact.UserID = r.messageContactUserID(ctx, senderID, phone)
	return contact
}

func (r *Router) resolveStandInContactUserID(ctx context.Context, senderID int64, phone string) int64 {
	resolver, ok := r.deps.Users.(standInPhoneResolver)
	if !ok {
		return r.messageContactUserID(ctx, senderID, phone)
	}
	u, found, err := resolver.ResolveStandInPhone(ctx, senderID, phone)
	if err != nil || !found {
		return 0
	}
	return u.ID
}

// isOwnIdentityPhone reports whether phone is the account's own stand-in, or
// the encoded form of its own signup email.
func isOwnIdentityPhone(phone string, self domain.User) bool {
	if self.Phone != "" && domain.SamePhone(phone, self.Phone) {
		return true
	}
	if self.SignupEmail == "" || !domain.IsEmailSignupPhone(phone) {
		return false
	}
	email, ok := domain.DecodeEmailPhone(phone)
	return ok && strings.EqualFold(domain.NormalizeEmailForPhone(email), domain.NormalizeEmailForPhone(self.SignupEmail))
}

// ownEmailContactShare returns the email an own-contact card carries when
// senderID shares themselves on an email server, or "".
func ownEmailContactShare(media *domain.MessageMedia, senderID int64) string {
	if !domain.CurrentIdentityMethod().Kind.UsesEmail() || media == nil || media.Kind != domain.MessageMediaKindContact ||
		media.Contact == nil || senderID == 0 || media.Contact.UserID != senderID || media.Contact.PhoneNumber != "" {
		return ""
	}
	return domain.VcardEmail(media.Contact.Vcard)
}

// notifyEmailSharedWithBot sends the 777000 notice after an own-contact share
// (with the email) reached a bot.
func (r *Router) notifyEmailSharedWithBot(ctx context.Context, senderID int64, peer domain.Peer, media *domain.MessageMedia) {
	if peer.Type != domain.PeerTypeUser || peer.ID == 0 || peer.ID == senderID {
		return
	}
	email := ownEmailContactShare(media, senderID)
	if email == "" || !r.userIsBot(ctx, peer.ID) {
		return
	}
	target := "a bot"
	if r.deps.Users != nil {
		if bot, found, err := r.deps.Users.ByID(ctx, senderID, peer.ID); err == nil && found {
			switch {
			case bot.Username != "":
				target = "@" + bot.Username
			case strings.TrimSpace(bot.FirstName) != "":
				target = strings.TrimSpace(bot.FirstName)
			}
		}
	}
	r.sendEmailSharedNotice(ctx, senderID, target, email, emailSharedWithBot)
}

type emailShareKind int

const (
	emailSharedWithBot emailShareKind = iota
	emailSharedWithSite
)

// sendEmailSharedNotice informs the person, from 777000, that their email
// went to a bot or a site (EMAIL_IDENTITY_CONTRACT: "a confirmation before,
// and a service notice after"). Best effort: a failure never fails the RPC.
func (r *Router) sendEmailSharedNotice(ctx context.Context, userID int64, target, email string, kind emailShareKind) {
	if r.deps.SystemNotices == nil || userID == 0 || email == "" || target == "" {
		return
	}
	var text string
	switch kind {
	case emailSharedWithBot:
		text = fmt.Sprintf("You shared your email %s with %s.", email, target)
	case emailSharedWithSite:
		text = fmt.Sprintf("%s received your email %s.", target, email)
	default:
		return
	}
	noticeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := r.deps.SystemNotices.SendSystemNotice(noticeCtx, userID, text, randomNonZeroInt64()); err != nil && r.log != nil {
		r.log.Warn("email shared notice failed", zap.Int64("user_id", userID), zap.Error(err))
	}
}

// telegramLoginSiteName names the site (or verified app) of a login request
// in user-facing notices.
func telegramLoginSiteName(request domain.TelegramLoginRequest) string {
	if request.IsApp && strings.TrimSpace(request.VerifiedAppName) != "" {
		return strings.TrimSpace(request.VerifiedAppName)
	}
	return strings.TrimSpace(request.Domain)
}

// identityOutputContact blanks stand-in phones of stored contact cards on the
// way out (messages sent before the identity rules, or by bots). Phone
// servers get the card unchanged.
func identityOutputContact(contact domain.MessageContact) domain.MessageContact {
	identity := domain.CurrentIdentityMethod()
	if !identity.Kind.HidesPhone() {
		return contact
	}
	if identity.IsStandInPhone(contact.PhoneNumber) {
		contact.PhoneNumber = ""
	}
	contact.Vcard = identity.StripStandInVcardPhones(contact.Vcard)
	return contact
}
