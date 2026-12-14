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
// keeps the encoded email the viewer found the person by (an owner-local
// fact, contract v2); the returned users are projected for the viewer. An
// unknown or hidden email gives the same empty result.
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
		// The viewer found the person by this email: keep it as the
		// owner-local fact the viewer always sees (EMAIL_IDENTITY_CONTRACT
		// v2, "Who sees a peer's email" rule 1).
		input.Phone, _ = domain.EncodeEmailPhone(m.email)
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

// identityContactPhone decides contacts.contact_phone for contacts.addContact
// on email servers (EMAIL_IDENTITY_CONTRACT v2). The row may only hold the
// encoded email of the person themself, never a stand-in or someone else's
// address:
//   - the client sends the person's encoded email (it found them by email
//     via resolvePhone, or echoes user.phone from Edit Contact): kept;
//   - the client sends "" (add from a profile, or an edit by a client that
//     does not echo the phone): the email this owner already holds in the
//     existing row is kept, if any; a new row holds none;
//   - anything else (a stand-in, a phone, another address): treated as "".
//
// Deleting the contact drops the row, so a later add from a profile starts
// without the owner-local email (contract v2 rule 4).
func (s *Service) identityContactPhone(ctx context.Context, ownerID int64, target domain.User, phone string) (string, error) {
	if domain.CurrentIdentityMethod().Kind.UsesEmail() && phone != "" && target.SignupEmail != "" {
		if email, ok := decodeIdentityEmail(phone); ok && email == domain.NormalizeEmailForPhone(target.SignupEmail) {
			encoded, _ := domain.EncodeEmailPhone(email)
			return encoded, nil
		}
	}
	if s.contacts == nil || target.ID == 0 {
		return "", nil
	}
	existing, found, err := s.contacts.Get(ctx, ownerID, target.ID)
	if err != nil {
		return "", err
	}
	if found && domain.IsEmailSignupPhone(existing.Phone) {
		return existing.Phone, nil
	}
	return "", nil
}

// searchEmailMatch is the user a contacts.search query named by full email.
type searchEmailMatch struct {
	userID int64
	phone  string
}

// apply gives the matched user the encoded email the viewer typed, as
// contacts.resolvePhone does: the viewer proved they know it, so a client
// adding the person from the result keeps it as the owner-local email.
func (m searchEmailMatch) apply(res domain.UserSearchResult) domain.UserSearchResult {
	if m.userID == 0 || m.phone == "" {
		return res
	}
	for i := range res.MyResults {
		if res.MyResults[i].ID == m.userID {
			res.MyResults[i].Phone = m.phone
		}
	}
	for i := range res.Results {
		if res.Results[i].ID == m.userID {
			res.Results[i].Phone = m.phone
		}
	}
	return res
}

// searchByIdentityEmail adds the account a full-email contacts.search query
// names (EMAIL_IDENTITY_CONTRACT v2): an exact, case-insensitive
// users.signup_email match, gated like importContacts by AddedByPhone ("who
// can find me by my email"), or by the viewer's own contact row holding that
// email. There is never a partial or phone-prefix match.
func (s *Service) searchByIdentityEmail(ctx context.Context, userID int64, query string, res domain.UserSearchResult) (domain.UserSearchResult, searchEmailMatch, error) {
	email := domain.NormalizeEmailForPhone(query)
	if strings.Count(email, "@") != 1 || strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") || s.users == nil {
		return res, searchEmailMatch{}, nil
	}
	encoded, ok := domain.EncodeEmailPhone(email)
	if !ok {
		return res, searchEmailMatch{}, nil
	}
	target, found, err := s.users.ByEmail(ctx, email)
	if err != nil {
		return domain.UserSearchResult{}, searchEmailMatch{}, err
	}
	if !found || target.ID == 0 || target.ID == userID || target.Deleted || target.Bot {
		return res, searchEmailMatch{}, nil
	}
	if s.hideThirdPartyVerification && target.ID == domain.VerifierBotUserID {
		return res, searchEmailMatch{}, nil
	}
	var (
		contact      domain.Contact
		contactFound bool
	)
	if s.contacts != nil {
		contact, contactFound, err = s.contacts.Get(ctx, userID, target.ID)
		if err != nil {
			return domain.UserSearchResult{}, searchEmailMatch{}, err
		}
	}
	allowed := contactFound && strings.EqualFold(contact.Phone, encoded)
	if !allowed && s.privacy != nil {
		visibility, err := s.privacy.CanSeeBatch(ctx, []int64{target.ID}, userID, []domain.PrivacyKey{domain.PrivacyKeyAddedByPhone})
		if err != nil {
			return domain.UserSearchResult{}, searchEmailMatch{}, err
		}
		allowed = visibility[target.ID][domain.PrivacyKeyAddedByPhone]
	} else if !allowed {
		allowed = true
	}
	if !allowed {
		return res, searchEmailMatch{}, nil
	}
	match := searchEmailMatch{userID: target.ID, phone: encoded}
	for _, u := range res.MyResults {
		if u.ID == target.ID {
			return res, match, nil
		}
	}
	for _, u := range res.Results {
		if u.ID == target.ID {
			return res, match, nil
		}
	}
	if contactFound {
		target.Contact = true
		res.MyResults = append([]domain.User{target}, res.MyResults...)
	} else {
		res.Results = append([]domain.User{target}, res.Results...)
	}
	return res, match, nil
}
