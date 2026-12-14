package contacts

import (
	"context"
	"strings"

	"telesrv/internal/domain"
)

// maxIdentityImportLookups bounds the per-call email lookups of
// importContactsByIdentity. Clients send one address when adding a contact by
// email; phonebook upload is off on email servers, so a large batch is not a
// legitimate use and must not turn into an enumeration oracle.
const maxIdentityImportLookups = 50

// importContactsByIdentity is contacts.importContacts on servers whose
// identity hides phones (EMAIL_IDENTITY_CONTRACT §2). A "phone" is accepted
// only as an encoded email (domain.EncodeEmailPhone); it is decoded and
// matched against users.signup_email case-insensitively. Plain phone numbers
// never match: every account's phone is a stand-in and must not be
// discoverable. The lookup honours the AddedByPhone privacy key, which on
// email servers means "who can find me by my email". The stored contact row
// carries no phone, and the returned users are projected (no phone either).
// An unknown or hidden email gives the same empty result.
func (s *Service) importContactsByIdentity(ctx context.Context, userID int64, inputs []domain.ContactInput) (domain.ImportContactsResult, error) {
	out := domain.ImportContactsResult{
		Imported: make([]domain.ImportedContact, 0, len(inputs)),
		Contacts: make([]domain.Contact, 0, len(inputs)),
	}
	if !domain.CurrentIdentityMethod().Kind.UsesEmail() {
		return out, nil
	}
	type emailInput struct {
		email string
		input domain.ContactInput
	}
	matched := make([]emailInput, 0, len(inputs))
	targetsByEmail := make(map[string]domain.User)
	lookups := 0
	for _, input := range inputs {
		email, ok := decodeIdentityEmail(input.Phone)
		if !ok {
			continue
		}
		matched = append(matched, emailInput{email: email, input: input})
		if _, seen := targetsByEmail[email]; seen {
			continue
		}
		if lookups >= maxIdentityImportLookups {
			continue
		}
		lookups++
		target, found, err := s.users.ByEmail(ctx, email)
		if err != nil {
			return domain.ImportContactsResult{}, err
		}
		if !found || target.ID == 0 || target.ID == userID || target.Deleted || target.Bot {
			targetsByEmail[email] = domain.User{}
			continue
		}
		targetsByEmail[email] = target
	}
	targetIDs := make([]int64, 0, len(targetsByEmail))
	for _, target := range targetsByEmail {
		if target.ID != 0 {
			targetIDs = append(targetIDs, target.ID)
		}
	}
	if len(targetIDs) == 0 {
		return out, nil
	}
	if s.privacy != nil {
		visibility, err := s.privacy.CanSeeBatch(ctx, targetIDs, userID, []domain.PrivacyKey{domain.PrivacyKeyAddedByPhone})
		if err != nil {
			return domain.ImportContactsResult{}, err
		}
		for email, target := range targetsByEmail {
			if target.ID != 0 && !visibility[target.ID][domain.PrivacyKeyAddedByPhone] {
				targetsByEmail[email] = domain.User{}
			}
		}
	}
	upsertsByTarget := make(map[int64]domain.ContactInput, len(targetIDs))
	order := make([]int64, 0, len(targetIDs))
	for _, m := range matched {
		target := targetsByEmail[m.email]
		if target.ID == 0 {
			continue
		}
		input := m.input
		input.ContactUserID = target.ID
		input.Phone = ""
		input.AddPhonePrivacyException = false
		if input.FirstName == "" && input.LastName == "" {
			input.FirstName = target.FirstName
			input.LastName = target.LastName
		}
		if _, ok := upsertsByTarget[target.ID]; !ok {
			order = append(order, target.ID)
		}
		out.Imported = append(out.Imported, domain.ImportedContact{UserID: target.ID, ClientID: input.ClientID})
		upsertsByTarget[target.ID] = input
	}
	if len(order) == 0 {
		return out, nil
	}
	upserts := make([]domain.ContactInput, 0, len(order))
	for _, targetID := range order {
		upserts = append(upserts, upsertsByTarget[targetID])
	}
	contacts, err := s.contacts.UpsertMany(ctx, userID, upserts)
	if err != nil {
		return domain.ImportContactsResult{}, err
	}
	changedIDs := make([]int64, 0, len(upserts)+1)
	changedIDs = append(changedIDs, userID)
	for _, input := range upserts {
		changedIDs = append(changedIDs, input.ContactUserID)
	}
	s.InvalidateViewers(changedIDs...)
	out.Contacts = append(out.Contacts, contacts...)
	projected := domain.ContactList{Contacts: out.Contacts}
	if err := s.projectContactUsers(ctx, userID, &projected); err != nil {
		return domain.ImportContactsResult{}, err
	}
	out.Contacts = projected.Contacts
	return out, nil
}

// decodeIdentityEmail returns the normalized email an encoded-email "phone"
// carries (domain.EncodeEmailPhone), or false for anything else.
func decodeIdentityEmail(phone string) (string, bool) {
	if !domain.IsEmailSignupPhone(phone) {
		return "", false
	}
	email, ok := domain.DecodeEmailPhone(phone)
	if !ok {
		return "", false
	}
	email = domain.NormalizeEmailForPhone(email)
	if email == "" || strings.Count(email, "@") != 1 {
		return "", false
	}
	return email, true
}
