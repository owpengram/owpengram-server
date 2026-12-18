package botapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

type fakeRequestStatsStore struct {
	mu    sync.Mutex
	added []domain.BotAPIRequestStat
	fail  bool
}

func (s *fakeRequestStatsStore) AddBotAPIRequestStats(_ context.Context, stats []domain.BotAPIRequestStat) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("db down")
	}
	s.added = append(s.added, stats...)
	return nil
}

func (s *fakeRequestStatsStore) PruneBotAPIRequestStats(context.Context, time.Time) error { return nil }

func statLines(stats []domain.BotAPIRequestStat) []string {
	out := make([]string, 0, len(stats))
	for _, st := range stats {
		out = append(out, fmt.Sprintf("%d %s %d %s x%d", st.BotUserID, st.Method, st.Status, st.Error, st.Count))
	}
	sort.Strings(out)
	return out
}

func TestRequestStatsCountsMethodsStatusesAndMarkers(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeBotAPIGateway{}
	store := &fakeRequestStatsStore{}
	hs := &handler{bots: bots, gateway: gateway}
	WithRequestStats(store)(hs)
	hs.stats.now = func() time.Time { return time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC) }
	h := hs.routes()

	for i := 0; i < 2; i++ {
		if rec := performBotAPIRequest(t, h, bots.profile, "getMe", `{}`); rec.Code != http.StatusOK {
			t.Fatalf("getMe status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
	if rec := performBotAPIRequest(t, h, bots.profile, "noSuchMethod", `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown method status=%d", rec.Code)
	}
	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, httptest.NewRequest(http.MethodPost, "/bot1001:wrong/getMe", nil))
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status=%d", bad.Code)
	}

	if err := hs.stats.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := statLines(store.added)
	want := []string{
		"0 getme 401 ACCESS_TOKEN_INVALID x1",
		"1001 getme 200  x2",
		"1001 nosuchmethod 404 METHOD_NOT_FOUND x1",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("stats:\n got %q\nwant %q", got, want)
	}
	for _, st := range store.added {
		if st.Day.Format("2006-01-02") != "2026-12-19" {
			t.Fatalf("day=%v", st.Day)
		}
	}
}

func TestRequestStatsKeepsCountsWhenFlushFails(t *testing.T) {
	store := &fakeRequestStatsStore{fail: true}
	s := newRequestStats(store)
	s.record(7, "sendMessage", 429, "RETRY_AFTER_12")
	s.record(7, "sendMessage", 429, "RETRY_AFTER_3")
	if err := s.flush(context.Background()); err == nil {
		t.Fatal("flush did not fail")
	}
	store.fail = false
	if err := s.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := statLines(store.added)
	if want := []string{"7 sendmessage 429 RETRY_AFTER_N x2"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRequestStatsCapsDistinctKeys(t *testing.T) {
	s := newRequestStats(&fakeRequestStatsStore{})
	for i := 0; i < requestStatsMaxKeys+50; i++ {
		s.record(1, fmt.Sprintf("m%d", i), 404, "METHOD_NOT_FOUND")
	}
	s.mu.Lock()
	n := len(s.counts)
	overflow := s.counts[requestStatKey{day: s.now().UTC().Format("2006-01-02"), botID: 1, method: requestStatsOverflow, status: 404}]
	s.mu.Unlock()
	if n > requestStatsMaxKeys+1 || overflow == nil || overflow.count != 50 {
		t.Fatalf("keys=%d overflow=%v", n, overflow)
	}
}
