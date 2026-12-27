package main

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseModerationIDs(t *testing.T) {
	got, err := parseModerationIDs(" 3, 1,3 ,,2")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if want := []int64{3, 1, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v (duplicates dropped, order kept)", got, want)
	}
	if ids, err := parseModerationIDs(""); err != nil || ids != nil {
		t.Fatalf("empty list: %v %v", ids, err)
	}
	for _, bad := range []string{"1,x", "0", "-4", "1.5"} {
		if _, err := parseModerationIDs(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	long := make([]string, maxModerationPeopleIDs+1)
	for i := range long {
		long[i] = strconv.Itoa(i + 1)
	}
	if _, err := parseModerationIDs(strings.Join(long, ",")); err == nil {
		t.Fatal("a list over the cap must be refused, not truncated")
	}
}

func TestMergeIDs(t *testing.T) {
	if got, want := mergeIDs([]int64{5, 2}, []int64{2, 0, 9}), []int64{2, 5, 9}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// The queries run against the real schema only here (they are hand-written
// SQL), gated on TELESRV_TEST_POSTGRES_DSN like every integration test.
func TestModerationPeopleIntegration(t *testing.T) {
	store, pool := verificationReadStore(t)
	fx := seedVerificationFixture(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	insertReport := func(reason string, at time.Time, salt byte) int64 {
		var id int64
		hash := make([]byte, 32)
		hash[0] = salt
		hash[1] = byte(at.UnixNano())
		hash[2] = byte(at.UnixNano() >> 8)
		hash[3] = byte(at.UnixNano() >> 16)
		if err := pool.QueryRow(ctx, `
INSERT INTO moderation_reports (
	reporter_user_id, source, target_peer_type, target_peer_id, reason, report_option,
	comment_hash, fingerprint, taxonomy_version, created_at
) VALUES ($1, 'account_peer', 'channel', $2, $3, 'opt', $4, $4, 1, $5)
RETURNING id`, fx.applicant, fx.channel, reason, hash, at).Scan(&id); err != nil {
			t.Fatalf("insert report: %v", err)
		}
		return id
	}
	r1 := insertReport("spam", now.Add(-3*time.Minute), 1)
	r2 := insertReport("violence", now.Add(-2*time.Minute), 2)
	r3 := insertReport("violence", now.Add(-time.Minute), 3)
	var caseID int64
	if err := pool.QueryRow(ctx, `
INSERT INTO moderation_cases (
	target_peer_type, target_peer_id, status, severity, report_count, distinct_reporter_count,
	first_report_at, last_report_at, created_at, updated_at
) VALUES ('channel', $1, 'open', 2, 3, 1, $2, $3, $2, $3)
RETURNING id`, fx.channel, now.Add(-3*time.Minute), now.Add(-time.Minute)).Scan(&caseID); err != nil {
		t.Skipf("insert moderation case (schema differs?): %v", err)
	}
	for _, rid := range []int64{r1, r2, r3} {
		if _, err := pool.Exec(ctx, `INSERT INTO moderation_case_reports (case_id, report_id, attached_at) VALUES ($1, $2, $3)`, caseID, rid, now); err != nil {
			t.Fatalf("attach report: %v", err)
		}
	}

	got, err := store.ModerationPeople(ctx, nil, []int64{fx.channel}, []int64{caseID}, []int64{r1})
	if err != nil {
		t.Fatalf("ModerationPeople: %v", err)
	}
	if cat := got.Categories[strconv.FormatInt(caseID, 10)]; cat != "violence" {
		t.Errorf("category = %q, want the most frequent reason \"violence\"", cat)
	}
	if ch := got.Channels[strconv.FormatInt(fx.channel, 10)]; ch.Title != "Fixture News" || !ch.Broadcast {
		t.Errorf("channel = %+v", ch)
	}
	if info := got.Reports[strconv.FormatInt(r1, 10)]; info.ReporterUserID != fx.applicant || info.Reason != "spam" {
		t.Errorf("report = %+v", info)
	}
	if u := got.Users[strconv.FormatInt(fx.applicant, 10)]; u.FirstName != "Applicant" || u.Frozen {
		t.Errorf("reporter resolved from the report = %+v", u)
	}
}
