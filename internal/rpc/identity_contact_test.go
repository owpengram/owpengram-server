package rpc

import (
	"context"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

type standInUsersService struct {
	mapUsersService
}

func (s standInUsersService) ResolveStandInPhone(_ context.Context, _ int64, phone string) (domain.User, bool, error) {
	for _, u := range s.users {
		if domain.SamePhone(u.Phone, phone) {
			u.Phone = ""
			return u, true, nil
		}
	}
	return domain.User{}, false, nil
}

type recordedNotice struct {
	userID int64
	text   string
}

type fakeSystemNotices struct {
	sent []recordedNotice
}

func (f *fakeSystemNotices) SendSystemNotice(_ context.Context, userID int64, text string, _ int64) error {
	f.sent = append(f.sent, recordedNotice{userID: userID, text: text})
	return nil
}

func emailIdentityForRPCTest(t *testing.T) {
	t.Helper()
	t.Cleanup(domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindEmail, StandInPrefixes: []string{"888"}}))
}

func identityTestRouter(notices *fakeSystemNotices) *Router {
	users := standInUsersService{mapUsersService{users: map[int64]domain.User{
		101: {ID: 101, Phone: "88800000101", FirstName: "Ann", LastName: "Lee", SignupEmail: "ann@example.com"},
		102: {ID: 102, Phone: "88800000102", FirstName: "Bob"},
		900: {ID: 900, Bot: true, Username: "shopbot", FirstName: "Shop"},
	}}}
	deps := Deps{Users: users}
	if notices != nil {
		deps.SystemNotices = notices
	}
	return &Router{deps: deps}
}

func TestIdentityMessageContactOwnShareCarriesEmailNotPhone(t *testing.T) {
	emailIdentityForRPCTest(t)
	r := identityTestRouter(nil)
	got := r.identityMessageContact(context.Background(), 101, domain.MessageContact{
		PhoneNumber: "+888 0000 0101",
		FirstName:   "Ann",
		Vcard:       "BEGIN:VCARD\nVERSION:3.0\nTEL;TYPE=CELL:+88800000101\nEND:VCARD",
	})
	if got.PhoneNumber != "" || got.UserID != 101 {
		t.Fatalf("own share = %+v, want phone \"\" and user_id 101", got)
	}
	if email := domain.VcardEmail(got.Vcard); email != "ann@example.com" {
		t.Fatalf("own share vcard email = %q (vcard %q)", email, got.Vcard)
	}
	if strings.Contains(got.Vcard, "TEL") || strings.Contains(got.Vcard, "88800000101") {
		t.Fatalf("own share vcard keeps the stand-in: %q", got.Vcard)
	}
}

func TestIdentityMessageContactOtherStandInResolvesWithoutEmail(t *testing.T) {
	emailIdentityForRPCTest(t)
	r := identityTestRouter(nil)
	got := r.identityMessageContact(context.Background(), 101, domain.MessageContact{
		PhoneNumber: "88800000102",
		FirstName:   "Bob",
		Vcard:       "BEGIN:VCARD\r\nVERSION:3.0\r\nitem1.TEL:+888 0000 0102\r\nEND:VCARD",
	})
	if got.PhoneNumber != "" || got.UserID != 102 {
		t.Fatalf("other stand-in = %+v, want phone \"\" and user_id 102", got)
	}
	if domain.VcardEmail(got.Vcard) != "" || strings.Contains(got.Vcard, "TEL") {
		t.Fatalf("other stand-in vcard = %q, want no email and no stand-in TEL", got.Vcard)
	}
	// A real phonebook number stays as the sender typed it.
	phonebook := r.identityMessageContact(context.Background(), 101, domain.MessageContact{PhoneNumber: "+15551234567", FirstName: "Mom"})
	if phonebook.PhoneNumber != "+15551234567" || phonebook.UserID != 0 {
		t.Fatalf("phonebook contact = %+v, want unchanged number and no account match", phonebook)
	}
}

func TestStoredContactMediaBlanksStandInsOnlyOnEmailServers(t *testing.T) {
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindContact, Contact: &domain.MessageContact{
		PhoneNumber: "88800000102", FirstName: "Bob", UserID: 102,
		Vcard: "BEGIN:VCARD\nTEL:88800000102\nEND:VCARD",
	}}
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	phoneOut, ok := tgMessageMedia(media).(*tg.MessageMediaContact)
	restore()
	if !ok || phoneOut.PhoneNumber != "88800000102" || !strings.Contains(phoneOut.Vcard, "TEL") {
		t.Fatalf("phone server output = %+v, want unchanged", phoneOut)
	}
	emailIdentityForRPCTest(t)
	emailOut, ok := tgMessageMedia(media).(*tg.MessageMediaContact)
	if !ok || emailOut.PhoneNumber != "" || emailOut.UserID != 102 || strings.Contains(emailOut.Vcard, "TEL") {
		t.Fatalf("email server output = %+v, want stand-in blanked", emailOut)
	}
	if media.Contact.PhoneNumber != "88800000102" {
		t.Fatal("output conversion modified the stored media")
	}
}

func TestTgUserHidesPeerPhoneOnEmailServer(t *testing.T) {
	u := domain.User{ID: 5, AccessHash: 9, FirstName: "Peer", Phone: "88800000005"}
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	if tgUser(u).Phone != "88800000005" {
		restore()
		t.Fatal("phone server tgUser lost the (privacy-projected) phone")
	}
	restore()
	emailIdentityForRPCTest(t)
	if got := tgUser(u).Phone; got != "" {
		t.Fatalf("email server tgUser phone = %q, want hidden", got)
	}
	if got := tgSelfUser(u).Phone; got != "88800000005" {
		t.Fatalf("email server tgSelfUser phone = %q, want own stand-in kept", got)
	}
}

func TestEmailSharedWithBotSendsServiceNotice(t *testing.T) {
	emailIdentityForRPCTest(t)
	notices := &fakeSystemNotices{}
	r := identityTestRouter(notices)
	ctx := context.Background()
	contact := r.identityMessageContact(ctx, 101, domain.MessageContact{PhoneNumber: "88800000101", FirstName: "Ann"})
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindContact, Contact: &contact}

	r.notifyEmailSharedWithBot(ctx, 101, domain.Peer{Type: domain.PeerTypeUser, ID: 102}, media)
	if len(notices.sent) != 0 {
		t.Fatalf("notice sent for a chat with a person: %+v", notices.sent)
	}
	r.notifyEmailSharedWithBot(ctx, 101, domain.Peer{Type: domain.PeerTypeUser, ID: 900}, media)
	if len(notices.sent) != 1 || notices.sent[0].userID != 101 || notices.sent[0].text != "You shared your email ann@example.com with @shopbot." {
		t.Fatalf("notices = %+v", notices.sent)
	}
}

func TestTelegramLoginIdentityUsesEmailOnEmailServers(t *testing.T) {
	self := domain.User{ID: 101, FirstName: "Ann", Phone: "88800000101", SignupEmail: "ann@example.com"}
	r := &Router{}
	restore := domain.SetIdentityMethodForTest(domain.IdentityMethod{Kind: domain.IdentityKindPhone})
	phone := r.telegramLoginIdentity(self)
	restore()
	if phone.PhoneNumber != "88800000101" || phone.Email != "" {
		t.Fatalf("phone server identity = %+v", phone)
	}
	emailIdentityForRPCTest(t)
	email := r.telegramLoginIdentity(self)
	if email.PhoneNumber != "" || email.Email != "ann@example.com" {
		t.Fatalf("email server identity = %+v, want email and no phone", email)
	}
}
