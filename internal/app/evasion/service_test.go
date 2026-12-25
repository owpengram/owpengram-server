package evasion

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// fakeStore implements the parts of Store the engine's decisions use; the
// rest panics through the nil embedded interface.
type fakeStore struct {
	Store
	mu           sync.Mutex
	profiles     map[int64]*Profile
	candidates   []int64
	freezes      map[int64]ActiveFreeze
	links        map[[2]int64]Link
	restrictions map[int64]Restriction
	perIP        map[string]int
	signupsIP    int
	signupsNet   int
	contacts     map[[2]int64]bool
	bots         map[int64]bool
	nonContacts  int
	memberAdds   int
	bans         []IPBan
	recorded     []LoginRecord
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		profiles:     map[int64]*Profile{},
		freezes:      map[int64]ActiveFreeze{},
		links:        map[[2]int64]Link{},
		restrictions: map[int64]Restriction{},
		perIP:        map[string]int{},
		contacts:     map[[2]int64]bool{},
		bots:         map[int64]bool{},
	}
}

func (f *fakeStore) LoadProfiles(_ context.Context, ids []int64, _ time.Time) (map[int64]*Profile, error) {
	out := map[int64]*Profile{}
	for _, id := range ids {
		if p := f.profiles[id]; p != nil {
			out[id] = p
		}
	}
	return out, nil
}

func (f *fakeStore) AccountsPerIP(_ context.Context, ips []string, _ time.Time) (map[string]int, error) {
	out := map[string]int{}
	for _, ip := range ips {
		out[ip] = f.perIP[ip]
	}
	return out, nil
}

func (f *fakeStore) AccountsPerSubnet(context.Context, []string, time.Time) (map[string]int, error) {
	return map[string]int{}, nil
}

func (f *fakeStore) SignalCandidates(context.Context, *Profile, time.Time, bool, int) ([]int64, error) {
	return f.candidates, nil
}

func (f *fakeStore) NameCandidates(context.Context, []string, bool, int) ([]int64, error) {
	return nil, nil
}

func (f *fakeStore) ActiveFreezes(_ context.Context, ids []int64) (map[int64]ActiveFreeze, error) {
	out := map[int64]ActiveFreeze{}
	for _, id := range ids {
		if fr, ok := f.freezes[id]; ok {
			out[id] = fr
		}
	}
	return out, nil
}

func (f *fakeStore) UpsertLink(_ context.Context, l Link) (Link, error) {
	k := [2]int64{l.UserID, l.LinkedUserID}
	if old, ok := f.links[k]; ok {
		l.Action, l.Review, l.FirstSeenAt = old.Action, old.Review, old.FirstSeenAt
	}
	f.links[k] = l
	return l, nil
}

func (f *fakeStore) SetLinkAction(_ context.Context, u, linked int64, action string) error {
	k := [2]int64{u, linked}
	l := f.links[k]
	if actionRank(action) > actionRank(l.Action) {
		l.Action = action
	}
	f.links[k] = l
	return nil
}

func (f *fakeStore) Restrict(_ context.Context, r Restriction) (bool, error) {
	if _, ok := f.restrictions[r.UserID]; ok {
		return false, nil
	}
	f.restrictions[r.UserID] = r
	return true, nil
}

func (f *fakeStore) CountSignups(context.Context, string, string, time.Time) (int, int, error) {
	return f.signupsIP, f.signupsNet, nil
}

func (f *fakeStore) IsContactEitherWay(_ context.Context, a, b int64) (bool, error) {
	return f.contacts[[2]int64{a, b}] || f.contacts[[2]int64{b, a}], nil
}

func (f *fakeStore) IsBotOrSystem(_ context.Context, id int64) (bool, error) { return f.bots[id], nil }

func (f *fakeStore) NonContactInvitees(context.Context, int64, []int64) (int, error) {
	return f.nonContacts, nil
}

func (f *fakeStore) CountMemberAdds(context.Context, int64, time.Time) (int, error) {
	return f.memberAdds, nil
}

func (f *fakeStore) RecordMemberAdds(_ context.Context, _, _ int64, n int) error {
	f.mu.Lock()
	f.memberAdds += n
	f.mu.Unlock()
	return nil
}

func (f *fakeStore) ActiveRestrictedUsers(context.Context) ([]int64, error) {
	var out []int64
	for id, r := range f.restrictions {
		if r.ClearedAt == nil {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeStore) ListIPBans(context.Context, bool, int) ([]IPBan, error) { return f.bans, nil }

func (f *fakeStore) AddIPBan(_ context.Context, b IPBan) (IPBan, error) {
	b.ID = int64(len(f.bans) + 1)
	b.CreatedAt = time.Now()
	f.bans = append(f.bans, b)
	return b, nil
}

func (f *fakeStore) RecordLogin(_ context.Context, rec LoginRecord) error {
	f.mu.Lock()
	f.recorded = append(f.recorded, rec)
	f.mu.Unlock()
	return nil
}

type fakeFreezer struct {
	calls []string
	until []time.Time
}

func (f *fakeFreezer) FreezeForEvasion(_ context.Context, userID int64, until time.Time, appealURL, reason, commandID string) error {
	f.calls = append(f.calls, reason)
	f.until = append(f.until, until)
	if appealURL == "" || commandID == "" {
		return errors.New("missing appeal URL or command id")
	}
	return nil
}

// evasionFixture: user 100 is frozen until 2035; new account 200 shares its
// IP and device (score 80).
func evasionFixture(cfg Config) (*Service, *fakeStore, *fakeFreezer) {
	st := newFakeStore()
	sess := Session{IP: "203.0.113.5", Subnet: "203.0.113.0/24", DeviceModel: "SM-A515F", SystemVersion: "Android 13"}
	st.profiles[100] = &Profile{UserID: 100, Sessions: []Session{sess}}
	st.profiles[200] = &Profile{UserID: 200, Sessions: []Session{sess}}
	st.candidates = []int64{100}
	st.freezes[100] = ActiveFreeze{UserID: 100, Until: time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC), AppealURL: "https://example.org/appeal"}
	st.perIP["203.0.113.5"] = 2
	svc := New(st, cfg, nil)
	fz := &fakeFreezer{}
	svc.SetFreezer(fz)
	return svc, st, fz
}

func TestEvaluateRestrictsLinkedAccount(t *testing.T) {
	svc, st, fz := evasionFixture(Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 50})
	if err := svc.Evaluate(context.Background(), 200); err != nil {
		t.Fatal(err)
	}
	l, ok := st.links[[2]int64{200, 100}]
	if !ok || l.Score != 80 || l.Action != ActionRestrict {
		t.Fatalf("link = %+v %v", l, ok)
	}
	if _, ok := st.restrictions[200]; !ok || !svc.IsRestricted(200) {
		t.Fatal("account must be restricted")
	}
	if len(fz.calls) != 0 {
		t.Fatal("automatic freeze is off by default")
	}
	if err := svc.CheckCreate(context.Background(), 200); !errors.Is(err, domain.ErrAccountRestricted) {
		t.Fatalf("CheckCreate = %v", err)
	}
}

func TestEvaluateBelowThresholdOnlyFlags(t *testing.T) {
	svc, st, _ := evasionFixture(Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 90})
	if err := svc.Evaluate(context.Background(), 200); err != nil {
		t.Fatal(err)
	}
	if l := st.links[[2]int64{200, 100}]; l.Action != ActionFlag {
		t.Fatalf("link = %+v", l)
	}
	if svc.IsRestricted(200) {
		t.Fatal("a score below the restrict threshold only flags")
	}
}

func TestEvaluateAutoFreezeOnceFollowingOriginalUntil(t *testing.T) {
	svc, st, fz := evasionFixture(Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 50, FreezeScore: 70})
	ctx := context.Background()
	if err := svc.Evaluate(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if len(fz.calls) != 1 || !fz.until[0].Equal(st.freezes[100].Until) {
		t.Fatalf("freeze calls = %v until = %v", fz.calls, fz.until)
	}
	if want := "ban evasion: linked to 100"; len(fz.calls[0]) < len(want) || fz.calls[0][:len(want)] != want {
		t.Fatalf("reason = %q", fz.calls[0])
	}
	// The admin lifts the freeze: the next login must not freeze again.
	if err := svc.Evaluate(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if len(fz.calls) != 1 {
		t.Fatalf("an account must be frozen automatically only once per link, got %d", len(fz.calls))
	}
}

func TestEvaluateSkipsDismissedLinksAndFrozenSubjects(t *testing.T) {
	svc, st, fz := evasionFixture(Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 50, FreezeScore: 70})
	st.links[[2]int64{200, 100}] = Link{UserID: 200, LinkedUserID: 100, Action: ActionFlag, Review: ReviewDismissed}
	if err := svc.Evaluate(context.Background(), 200); err != nil {
		t.Fatal(err)
	}
	if len(fz.calls) != 0 || svc.IsRestricted(200) {
		t.Fatal("a dismissed link must never trigger an action")
	}

	svc2, st2, fz2 := evasionFixture(Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 50, FreezeScore: 70})
	st2.freezes[200] = ActiveFreeze{UserID: 200, Until: time.Now().Add(time.Hour)}
	if err := svc2.Evaluate(context.Background(), 200); err != nil {
		t.Fatal(err)
	}
	if len(fz2.calls) != 0 || svc2.IsRestricted(200) {
		t.Fatal("an already frozen account gets no further action")
	}
}

func TestEvaluateIgnoresSharedIP(t *testing.T) {
	svc, st, _ := evasionFixture(Config{HistoryEnabled: true, LinkingEnabled: true, FlagScore: 30, RestrictScore: 50, SharedIPMaxAccounts: 20})
	// Strip the device so only the IP would link them.
	st.profiles[100].Sessions[0].DeviceModel = ""
	st.profiles[200].Sessions[0].DeviceModel = ""
	st.perIP["203.0.113.5"] = 500
	if err := svc.Evaluate(context.Background(), 200); err != nil {
		t.Fatal(err)
	}
	if len(st.links) != 0 {
		t.Fatalf("a shared IP must not link accounts: %+v", st.links)
	}
}

func TestCheckLoginBansAndSignupLimits(t *testing.T) {
	st := newFakeStore()
	svc := New(st, Config{HistoryEnabled: true, SignupLimitPerIP: 3, SignupLimitPerSubnet: 10, SharedIPMaxAccounts: 20}, nil)
	ctx := context.Background()
	if _, err := svc.AddIPBan(ctx, "198.51.100.0/24", "spam wave", "admin", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.CheckLogin(ctx, "198.51.100.20", false); !errors.Is(err, domain.ErrLoginAddressBanned) {
		t.Fatalf("banned login = %v", err)
	}
	if err := svc.CheckLogin(ctx, "198.51.101.20", false); err != nil {
		t.Fatalf("outside the ban = %v", err)
	}
	if _, err := svc.AddIPBan(ctx, "10.0.0.0/8", "too wide", "admin", time.Now().Add(time.Hour)); !errors.Is(err, ErrInvalidNetwork) {
		t.Fatalf("a /8 ban must be refused, got %v", err)
	}
	if _, err := svc.AddIPBan(ctx, "203.0.113.1", "expired", "admin", time.Now().Add(-time.Hour)); !errors.Is(err, ErrInvalidExpiry) {
		t.Fatalf("a ban must expire in the future, got %v", err)
	}

	st.signupsIP = 3
	if err := svc.CheckLogin(ctx, "203.0.113.9", true); !errors.Is(err, domain.ErrSignupRateLimited) {
		t.Fatalf("signup over the per-IP limit = %v", err)
	}
	if err := svc.CheckLogin(ctx, "203.0.113.9", false); err != nil {
		t.Fatalf("log-in is never rate limited: %v", err)
	}
	// Private and shared addresses are not limited (CGNAT, proxies).
	if err := svc.CheckLogin(ctx, "10.1.1.1", true); err != nil {
		t.Fatalf("private address = %v", err)
	}
	st.perIP["203.0.113.9"] = 100
	if err := svc.CheckLogin(ctx, "203.0.113.9", true); err != nil {
		t.Fatalf("shared address = %v", err)
	}
}

func TestRestrictedPrivateMessagesAndMemberAdds(t *testing.T) {
	st := newFakeStore()
	st.restrictions[200] = Restriction{UserID: 200}
	st.contacts[[2]int64{300, 200}] = true
	st.bots[400] = true
	svc := New(st, Config{MemberAddLimitPerDay: 5}, nil)
	svc.refreshCaches(context.Background())
	ctx := context.Background()

	if err := svc.CheckPrivateMessage(ctx, 200, 500); !errors.Is(err, domain.ErrPeerFlood) {
		t.Fatalf("restricted -> stranger = %v", err)
	}
	for _, to := range []int64{300, 400, domain.OfficialSystemUserID} {
		if err := svc.CheckPrivateMessage(ctx, 200, to); err != nil {
			t.Fatalf("restricted -> %d = %v", to, err)
		}
	}
	if err := svc.CheckPrivateMessage(ctx, 201, 500); err != nil {
		t.Fatalf("not restricted = %v", err)
	}
	if _, err := svc.CheckMemberAdd(ctx, 200, []int64{300}); !errors.Is(err, domain.ErrPeerFlood) {
		t.Fatalf("restricted add = %v", err)
	}

	st.nonContacts = 3
	n, err := svc.CheckMemberAdd(ctx, 201, []int64{1, 2, 3})
	if err != nil || n != 3 {
		t.Fatalf("first add = %d %v", n, err)
	}
	svc.RecordMemberAdd(ctx, 201, 9, n)
	if _, err := svc.CheckMemberAdd(ctx, 201, []int64{4, 5, 6}); !errors.Is(err, domain.ErrPeerFlood) {
		t.Fatalf("over the daily limit = %v", err)
	}
	st.nonContacts = 0
	if _, err := svc.CheckMemberAdd(ctx, 201, []int64{7}); err != nil {
		t.Fatalf("adding contacts is never limited: %v", err)
	}
}

func TestGroupLinkedUnion(t *testing.T) {
	st := newFakeStore()
	a := Session{IP: "203.0.113.5", Subnet: "203.0.113.0/24", DeviceModel: "X", SystemVersion: "1"}
	b := Session{IP: "198.51.100.5", Subnet: "198.51.100.0/24", DeviceModel: "Y", SystemVersion: "2"}
	st.profiles[1] = &Profile{UserID: 1, Sessions: []Session{a}}
	st.profiles[2] = &Profile{UserID: 2, Sessions: []Session{a, b}}
	st.profiles[3] = &Profile{UserID: 3, Sessions: []Session{b}}
	st.profiles[4] = &Profile{UserID: 4, Usernames: []string{"unrelated"}}
	svc := New(st, Config{FlagScore: 30}, nil)
	groups, err := svc.GroupLinked(context.Background(), []int64{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0]) != 3 {
		t.Fatalf("groups = %v", groups)
	}
}

func (f *fakeStore) LinksOfUser(_ context.Context, id int64) ([]Link, error) {
	var out []Link
	for k, l := range f.links {
		if k[0] == id || k[1] == id {
			out = append(out, l)
		}
	}
	return out, nil
}
