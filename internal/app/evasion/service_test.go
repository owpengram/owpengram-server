package evasion

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// fakeStore implements the parts of Store the service uses; the rest panics
// through the nil embedded interface.
type fakeStore struct {
	Store
	profiles   map[int64]*Profile
	candidates []int64
	perIP      map[string]int
	bans       []IPBan
	recorded   []LoginRecord
}

func newFakeStore() *fakeStore {
	return &fakeStore{profiles: map[int64]*Profile{}, perIP: map[string]int{}}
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

func (f *fakeStore) SignalCandidates(context.Context, *Profile, time.Time, int) ([]int64, error) {
	return f.candidates, nil
}

func (f *fakeStore) NameCandidates(context.Context, []string, int) ([]int64, error) {
	return nil, nil
}

func (f *fakeStore) ListIPBans(context.Context, bool, int) ([]IPBan, error) { return f.bans, nil }

func (f *fakeStore) AddIPBan(_ context.Context, b IPBan) (IPBan, error) {
	b.ID = int64(len(f.bans) + 1)
	b.Active = true
	f.bans = append(f.bans, b)
	return b, nil
}

func (f *fakeStore) RecordLogin(_ context.Context, rec LoginRecord) error {
	f.recorded = append(f.recorded, rec)
	return nil
}

func linkFixture() (*Service, *fakeStore) {
	st := newFakeStore()
	sess := Session{IP: "203.0.113.5", Subnet: "203.0.113.0/24", DeviceModel: "SM-A515F", SystemVersion: "Android 13"}
	st.profiles[100] = &Profile{UserID: 100, Sessions: []Session{sess}}
	st.profiles[200] = &Profile{UserID: 200, Sessions: []Session{sess}}
	st.candidates = []int64{100}
	return New(st, Config{HistoryEnabled: true, SharedIPMaxAccounts: 20}, nil), st
}

func TestLiveLinksScoresOnDemand(t *testing.T) {
	svc, _ := linkFixture()
	links, err := svc.LiveLinks(context.Background(), 200, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].LinkedUserID != 100 || links[0].Score <= 0 {
		t.Fatalf("live links = %+v", links)
	}
	codes := map[string]bool{}
	for _, r := range links[0].Reasons {
		codes[r.Code] = true
	}
	if !codes[ReasonSameIP] || !codes[ReasonSameDeviceSameIP] {
		t.Fatalf("reasons = %+v", links[0].Reasons)
	}
}

func TestLiveLinksIgnoresSharedIP(t *testing.T) {
	svc, st := linkFixture()
	// Strip the device so only the IP would link them.
	st.profiles[100].Sessions[0].DeviceModel = ""
	st.profiles[200].Sessions[0].DeviceModel = ""
	st.perIP["203.0.113.5"] = 500
	links, err := svc.LiveLinks(context.Background(), 200, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range links {
		for _, r := range l.Reasons {
			if r.Code == ReasonSameIP || r.Code == ReasonSameDeviceSameIP {
				t.Fatalf("a shared IP must not count: %+v", links)
			}
		}
	}
}

func TestCheckLoginIPBans(t *testing.T) {
	st := newFakeStore()
	svc := New(st, Config{HistoryEnabled: true}, nil)
	ctx := context.Background()
	if _, err := svc.AddIPBan(ctx, "198.51.100.0/24", "spam wave", "admin", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.CheckLogin(ctx, "198.51.100.20"); !errors.Is(err, domain.ErrLoginAddressBanned) {
		t.Fatalf("banned login = %v", err)
	}
	if err := svc.CheckLogin(ctx, "198.51.101.20"); err != nil {
		t.Fatalf("outside the ban = %v", err)
	}
	if err := svc.CheckLogin(ctx, ""); err != nil {
		t.Fatalf("unknown address = %v", err)
	}
	if _, err := svc.AddIPBan(ctx, "10.0.0.0/8", "too wide", "admin", time.Now().Add(time.Hour)); !errors.Is(err, ErrInvalidNetwork) {
		t.Fatalf("a /8 ban must be refused, got %v", err)
	}
	if _, err := svc.AddIPBan(ctx, "203.0.113.1", "expired", "admin", time.Now().Add(-time.Hour)); !errors.Is(err, ErrInvalidExpiry) {
		t.Fatalf("a ban must expire in the future, got %v", err)
	}
	// An expired ban no longer applies.
	st.bans[0].ExpiresAt = time.Now().Add(-time.Minute)
	svc.refreshBans(ctx)
	if err := svc.CheckLogin(ctx, "198.51.100.20"); err != nil {
		t.Fatalf("expired ban = %v", err)
	}
}

func TestObserveBindRecordsHistoryOnly(t *testing.T) {
	st := newFakeStore()
	svc := New(st, Config{HistoryEnabled: true}, nil)
	a := domain.Authorization{AuthKeyID: [8]byte{1}, IP: "203.0.113.7", DeviceModel: "Pixel"}
	svc.ObserveBind(context.Background(), a, 42, true)
	if len(st.recorded) != 1 || st.recorded[0].Event != EventSignup || st.recorded[0].Subnet != "203.0.113.0/24" {
		t.Fatalf("recorded = %+v", st.recorded)
	}
	off := New(st, Config{HistoryEnabled: false}, nil)
	off.ObserveBind(context.Background(), a, 43, false)
	if len(st.recorded) != 1 {
		t.Fatalf("history disabled must not record: %+v", st.recorded)
	}
}
