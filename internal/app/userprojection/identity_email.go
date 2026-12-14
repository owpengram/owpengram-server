package userprojection

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"telesrv/internal/domain"
)

// Email servers (domain.IdentityKindEmail, EMAIL_IDENTITY_CONTRACT v2): a
// peer's email travels to clients the way Telegram sends a phone number, as
// user.phone = domain.EncodeEmailPhone(email). The projector decides it per
// viewer:
//
//  1. the viewer's own contact row holds an encoded email (the viewer added
//     the person by email): that owner-local value, always;
//  2. otherwise the target's PhoneNumber privacy ("who can see my email")
//     allows the viewer: the encoded current users.signup_email;
//  3. otherwise "".
//
// users.phone itself (the digits-only stand-in) never reaches anyone but its
// owner. Phone servers keep the stock rules untouched.

// SignupEmailSource loads full user rows (with SignupEmail). store.UserStore
// satisfies it. Many projection inputs are partial rows (dialogs, message
// history, update events, search, contact lists) that do not carry
// signup_email, so the projector fills it from here before deciding rule 2.
type SignupEmailSource interface {
	ByIDs(ctx context.Context, ids []int64) ([]domain.User, error)
}

const signupEmailCacheTTL = time.Minute

type signupEmailEntry struct {
	email    string
	expireAt time.Time
}

type signupEmailLookup struct {
	source SignupEmailSource
	mu     sync.Mutex
	cache  map[int64]signupEmailEntry
}

var currentSignupEmailLookup atomic.Pointer[signupEmailLookup]

// ConfigureSignupEmailSource sets the process-wide source of users'
// signup emails (like domain.ConfigureIdentityMethod, configured once at
// startup). Results, including "no email", are cached for a minute; an email
// change calls InvalidateSignupEmails. A nil source disables the lookup: then
// only users that already carry SignupEmail can show their email (rule 2).
func ConfigureSignupEmailSource(source SignupEmailSource) {
	if source == nil {
		currentSignupEmailLookup.Store(nil)
		return
	}
	currentSignupEmailLookup.Store(&signupEmailLookup{source: source, cache: map[int64]signupEmailEntry{}})
}

// SetSignupEmailSourceForTest sets the source and returns a restore func.
func SetSignupEmailSourceForTest(source SignupEmailSource) (restore func()) {
	prev := currentSignupEmailLookup.Load()
	ConfigureSignupEmailSource(source)
	return func() { currentSignupEmailLookup.Store(prev) }
}

// InvalidateSignupEmails drops cached signup emails of the given users (their
// login email changed).
func InvalidateSignupEmails(userIDs ...int64) {
	l := currentSignupEmailLookup.Load()
	if l == nil {
		return
	}
	l.mu.Lock()
	for _, id := range userIDs {
		delete(l.cache, id)
	}
	l.mu.Unlock()
}

func (l *signupEmailLookup) emails(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	now := time.Now()
	missing := make([]int64, 0, len(ids))
	l.mu.Lock()
	for _, id := range ids {
		if entry, ok := l.cache[id]; ok && now.Before(entry.expireAt) {
			out[id] = entry.email
			continue
		}
		missing = append(missing, id)
	}
	l.mu.Unlock()
	if len(missing) == 0 {
		return out, nil
	}
	users, err := l.source.ByIDs(ctx, missing)
	if err != nil {
		return nil, err
	}
	loaded := make(map[int64]string, len(users))
	for _, u := range users {
		if u.ID != 0 {
			loaded[u.ID] = u.SignupEmail
		}
	}
	expireAt := now.Add(signupEmailCacheTTL)
	l.mu.Lock()
	if len(l.cache) > 200000 {
		l.cache = map[int64]signupEmailEntry{}
	}
	for _, id := range missing {
		email := loaded[id]
		l.cache[id] = signupEmailEntry{email: email, expireAt: expireAt}
		out[id] = email
	}
	l.mu.Unlock()
	return out, nil
}

// fillSignupEmails sets SignupEmail on peer users that lack it, on email
// servers only. users is modified in place (callers pass slices they own).
// Self, bots, the system user and deleted users are skipped: their email is
// never projected to a peer.
func fillSignupEmails(ctx context.Context, users []domain.User, viewerUserIDs ...int64) error {
	if !domain.CurrentIdentityMethod().Kind.UsesEmail() || len(users) == 0 {
		return nil
	}
	l := currentSignupEmailLookup.Load()
	if l == nil {
		return nil
	}
	onlyViewer := int64(0)
	if len(viewerUserIDs) == 1 {
		onlyViewer = viewerUserIDs[0]
	}
	ids := make([]int64, 0, len(users))
	seen := make(map[int64]struct{}, len(users))
	for _, u := range users {
		if u.ID == 0 || u.SignupEmail != "" || u.Deleted || u.Bot || u.ID == domain.OfficialSystemUserID || u.ID == onlyViewer {
			continue
		}
		if _, ok := seen[u.ID]; ok {
			continue
		}
		seen[u.ID] = struct{}{}
		ids = append(ids, u.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	emails, err := l.emails(ctx, ids)
	if err != nil {
		return err
	}
	for i := range users {
		if users[i].SignupEmail == "" {
			if email := emails[users[i].ID]; email != "" {
				users[i].SignupEmail = email
			}
		}
	}
	return nil
}

// knownContactPhone reports whether the viewer's contact row holds a phone
// the viewer may always see (an owner-local fact). On email servers only an
// encoded email counts: a digits-only value there is somebody's stand-in
// (rows written before v2) and must never be shown.
func knownContactPhone(contact domain.Contact, found bool) bool {
	if !found || contact.Phone == "" {
		return false
	}
	if domain.ServerHidesPhone() {
		return domain.IsEmailSignupPhone(contact.Phone)
	}
	return true
}

// identityPeerPhone is the phone an email server sends to a viewer other
// than the user (rules 1-3 above). contactPhone is the viewer's owner-local
// value (already checked with knownContactPhone), phoneAllowed the target's
// PhoneNumber privacy for this viewer.
func identityPeerPhone(user domain.User, contactPhone string, hasContactPhone, phoneAllowed bool) string {
	if hasContactPhone {
		return contactPhone
	}
	if phoneAllowed && domain.CurrentIdentityMethod().Kind.UsesEmail() && user.SignupEmail != "" {
		if encoded, ok := domain.EncodeEmailPhone(user.SignupEmail); ok {
			return encoded
		}
	}
	return ""
}
