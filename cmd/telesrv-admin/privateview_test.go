package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"telesrv/internal/procctl"
)

// envCtl returns a procctl.Manager whose .env holds the given keys, so
// privateViewSilent reads a known value the way it does in production.
func envCtl(t *testing.T, kv map[string]string) *procctl.Manager {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	for k, v := range kv {
		b.WriteString(k + "=" + v + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return &procctl.Manager{Root: dir}
}

// callUnlock runs handleViewUnlockAPI with claims in the context, like the
// scopedRoute gate does in production, and returns the recorder.
func callUnlock(srv *server, claims sessionClaims, body viewUnlockRequest) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/private/unlock", bytes.NewReader(raw))
	req = req.WithContext(context.WithValue(req.Context(), claimsKey{}, claims))
	rec := httptest.NewRecorder()
	srv.handleViewUnlockAPI(rec, req)
	return rec
}

// testSessionKey is defined in verification_test.go (same package).

func TestPrivateViewSilentReadsEnvLive(t *testing.T) {
	srv, err := newServer(uiConfig{SessionKey: []byte(testSessionKey)}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.serverCtl = envCtl(t, nil)
	if srv.privateViewSilent() {
		t.Fatal("default must be off")
	}
	srv.serverCtl = envCtl(t, map[string]string{"TELESRV_ADMIN_PRIVATE_VIEW_SILENT": "true"})
	if !srv.privateViewSilent() {
		t.Fatal("TELESRV_ADMIN_PRIVATE_VIEW_SILENT=true must be on")
	}
	srv.serverCtl = envCtl(t, map[string]string{"TELESRV_ADMIN_PRIVATE_VIEW_SILENT": "false"})
	if srv.privateViewSilent() {
		t.Fatal("=false must be off")
	}
}

// With the flag off the unlock is exactly as it was: the password is required,
// the owner is notified, and the audit row is written.
func TestHandleViewUnlockOffRequiresPasswordAndNotifies(t *testing.T) {
	srv, err := newServer(uiConfig{SessionKey: []byte(testSessionKey), Token: "right-secret"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.serverCtl = envCtl(t, nil) // flag absent -> off
	var auditedDetails map[string]any
	var auditFailure string
	auditCount := 0
	srv.recordViewAuditFn = func(_ context.Context, _, _, _ string, _ int64, _ string, details map[string]any, failure string) (string, error) {
		auditCount++
		auditedDetails = cloneDetails(details)
		auditFailure = failure
		return "unlock-cmd", nil
	}
	notifyCount := 0
	srv.notifyPrivateViewFn = func(_ context.Context, _ string, id int64, _ string) (int64, error) {
		notifyCount++
		return id, nil
	}
	// break-glass claims so checkOperatorPassword runs without a database.
	claims := sessionClaims{Actor: breakGlassUsername, Nonce: "n", UserID: 0}
	base := viewUnlockRequest{Kind: "user", ID: 42, Purpose: "report", Reason: "case #7 checking the reported messages", Acknowledge: true, AckConsequences: true, AckNotified: true}

	// Wrong password: refused, nothing opened, notice not sent, failure audited.
	wrong := base
	wrong.Password = "nope"
	if rec := callUnlock(srv, claims, wrong); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong password = %d, want 403", rec.Code)
	}
	if notifyCount != 0 {
		t.Fatal("a wrong password must not notify the owner")
	}
	if auditFailure != "wrong password" {
		t.Fatalf("wrong-password audit failure = %q", auditFailure)
	}

	// Right password: opened, owner notified, success audited with the owner id
	// and no silent marker.
	auditFailure = "sentinel"
	ok := base
	ok.Password = "right-secret"
	rec := callUnlock(srv, claims, ok)
	if rec.Code != http.StatusOK {
		t.Fatalf("right password = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if notifyCount != 1 {
		t.Fatalf("owner notified %d times, want 1", notifyCount)
	}
	if auditFailure != "" {
		t.Fatalf("success audit failure = %q, want empty", auditFailure)
	}
	if _, ok := auditedDetails["silent"]; ok {
		t.Fatal("off mode must not mark the audit row silent")
	}
	if auditedDetails["notified_user_id"] == nil {
		t.Fatal("off mode must record who was notified")
	}
	var out struct {
		Grant string `json:"grant"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Grant == "" {
		t.Fatal("no view grant issued")
	}
}

// With the flag on the unlock skips the password re-entry and the notice, but
// the audit row is STILL written -- marked silent -- and the reason is still
// required.
func TestHandleViewUnlockSilentSkipsPasswordAndNotice(t *testing.T) {
	srv, err := newServer(uiConfig{SessionKey: []byte(testSessionKey)}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.serverCtl = envCtl(t, map[string]string{"TELESRV_ADMIN_PRIVATE_VIEW_SILENT": "true"})
	var auditedDetails map[string]any
	var auditFailure string
	auditCount := 0
	srv.recordViewAuditFn = func(_ context.Context, actor, _, _ string, _ int64, reason string, details map[string]any, failure string) (string, error) {
		auditCount++
		auditedDetails = cloneDetails(details)
		auditFailure = failure
		if actor == "" || reason == "" {
			t.Errorf("silent audit lost actor/reason: actor=%q reason=%q", actor, reason)
		}
		return "unlock-cmd", nil
	}
	notifyCount := 0
	srv.notifyPrivateViewFn = func(_ context.Context, _ string, id int64, _ string) (int64, error) {
		notifyCount++
		return id, nil
	}
	claims := sessionClaims{Actor: "alice", Nonce: "n", UserID: 7}

	// No password, the covert acknowledgement instead of the notice one.
	body := viewUnlockRequest{Kind: "user", ID: 42, Purpose: "legal", Reason: "lawful intercept order 12345", Acknowledge: true, AckConsequences: true, AckCovert: true}
	rec := callUnlock(srv, claims, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("silent unlock = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if notifyCount != 0 {
		t.Fatal("silent mode must not notify the person")
	}
	if auditCount != 1 {
		t.Fatalf("audit written %d times, want exactly 1", auditCount)
	}
	if auditFailure != "" {
		t.Fatalf("silent audit failure = %q, want empty", auditFailure)
	}
	if auditedDetails["silent"] != true {
		t.Fatalf("silent audit missing silent=true: %#v", auditedDetails)
	}
	if _, ok := auditedDetails["notified_user_id"]; ok {
		t.Fatal("silent mode must not record a notified_user_id")
	}
	var out struct {
		Grant string `json:"grant"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Grant == "" {
		t.Fatal("no view grant issued in silent mode")
	}

	// The written reason is still required, even in silent mode: a short reason
	// is refused before anything is audited.
	auditCount = 0
	short := body
	short.Reason = "too short"
	if rec := callUnlock(srv, claims, short); rec.Code != http.StatusBadRequest {
		t.Fatalf("silent short reason = %d, want 400", rec.Code)
	}
	if auditCount != 0 {
		t.Fatal("a refused request must not be audited as an opening")
	}
}

// Turning silent mode on or off in the settings is itself audited, before the
// change is saved; without the audit row nothing is saved. Other settings and
// a save that leaves the flag as it is write no such row.
func TestSilentModeSwitchIsAudited(t *testing.T) {
	srv, err := newServer(uiConfig{SessionKey: []byte(testSessionKey)}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.serverCtl = envCtl(t, nil)
	example, err := os.ReadFile(filepath.Join("..", "..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.serverCtl.Root, ".env.example"), example, 0o644); err != nil {
		t.Fatal(err)
	}
	var actions []string
	var auditErr error
	srv.recordViewAuditFn = func(_ context.Context, _, action, _ string, _ int64, _ string, _ map[string]any, failure string) (string, error) {
		if auditErr != nil {
			return "", auditErr
		}
		actions = append(actions, action+failure)
		return "cmd", nil
	}
	save := func(key, value string) int {
		raw, _ := json.Marshal(map[string]any{"confirm": true, "reason": "test", "values": map[string]string{key: value}})
		rec := httptest.NewRecorder()
		srv.handleUpdateServerEnvAPI(rec, httptest.NewRequest(http.MethodPost, "/api/actions/update-server-env", bytes.NewReader(raw)))
		return rec.Code
	}

	auditErr = errors.New("database is down")
	if code := save(silentPrivateViewKey, "true"); code != http.StatusInternalServerError {
		t.Fatalf("unaudited switch = %d, want 500", code)
	}
	if srv.privateViewSilent() {
		t.Fatal("silent mode was turned on without an audit row")
	}
	auditErr = nil

	save(silentPrivateViewKey, "true")
	if !srv.privateViewSilent() {
		t.Fatal("silent mode was not saved")
	}
	save(silentPrivateViewKey, "true")
	save("TELESRV_PUBLIC_APP_NAME", "Test")
	save(silentPrivateViewKey, "false")
	if srv.privateViewSilent() {
		t.Fatal("silent mode is still on")
	}
	if got := strings.Join(actions, ","); got != "private.silent_mode_on,private.silent_mode_off" {
		t.Fatalf("audited %q", got)
	}
}

// cloneDetails copies the details map the handler hands the audit writer, so a
// later mutation in the handler cannot change what a test captured.
func cloneDetails(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func TestViewGrantIsBoundToSessionAndTarget(t *testing.T) {
	srv, err := newServer(uiConfig{SessionKey: []byte("01234567890123456789012345678901")}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	claims := sessionClaims{Actor: "alice", Nonce: "nonce-1", UserID: 7}
	grant, err := srv.signViewGrant(viewGrant{Actor: "alice", Nonce: "nonce-1", Kind: "user", ID: 42, Exp: time.Now().Add(time.Minute).Unix(), Unlock: "view-1"})
	if err != nil {
		t.Fatal(err)
	}

	call := func(c sessionClaims, path, grant string) int {
		mux := http.NewServeMux()
		mux.Handle("GET /x/{id}", srv.requireViewGrant("user", func(w http.ResponseWriter, _ *http.Request, _ viewGrant) {
			w.WriteHeader(http.StatusOK)
		}))
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(viewGrantHeader, grant)
		req = req.WithContext(context.WithValue(req.Context(), claimsKey{}, c))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := call(claims, "/x/42", grant); got != http.StatusOK {
		t.Fatalf("own grant on its target = %d, want 200", got)
	}
	if got := call(claims, "/x/43", grant); got != http.StatusForbidden {
		t.Fatalf("grant on another account = %d, want 403", got)
	}
	other := claims
	other.Nonce = "nonce-2"
	if got := call(other, "/x/42", grant); got != http.StatusForbidden {
		t.Fatalf("grant replayed from another session = %d, want 403", got)
	}
	if got := call(claims, "/x/42", grant+"x"); got != http.StatusForbidden {
		t.Fatalf("tampered grant = %d, want 403", got)
	}
	expired, _ := srv.signViewGrant(viewGrant{Actor: "alice", Nonce: "nonce-1", Kind: "user", ID: 42, Exp: time.Now().Add(-time.Second).Unix(), Unlock: "view-1"})
	if got := call(claims, "/x/42", expired); got != http.StatusForbidden {
		t.Fatalf("expired grant = %d, want 403", got)
	}
}

func TestUnlockLimiterLocksAfterRepeatedMisses(t *testing.T) {
	l := &unlockLimiter{fails: map[string]int{}, until: map[string]time.Time{}}
	for i := 0; i < viewUnlockMaxFails; i++ {
		if l.locked("bob") {
			t.Fatalf("locked after %d misses", i)
		}
		l.record("bob", false)
	}
	if !l.locked("bob") {
		t.Fatal("not locked after the miss limit")
	}
	if l.locked("carol") {
		t.Fatal("one operator's misses locked another")
	}
}

func TestChatMediaFromJSON(t *testing.T) {
	photo := []byte(`{"kind":"photo","photo":{"id":9,"access_hash":1,"sizes":[
		{"kind":"stripped","type":"i","bytes":"AQI="},
		{"kind":"size","type":"s","w":90,"h":60},
		{"kind":"size","type":"m","w":320,"h":213},
		{"kind":"progressive","type":"y","w":1280,"h":853}]}}`)
	m, svc := chatMediaFromJSON(photo)
	if svc != "" || m == nil || m.Kind != "photo" || m.Thumb != "photo:9:m" || m.Full != "photo:9:y" || m.W != 1280 {
		t.Fatalf("photo = %+v %q", m, svc)
	}

	voice := []byte(`{"kind":"document","voice":true,"document":{"id":5,"access_hash":1,"mime_type":"audio/ogg","size":1000,
		"attributes":[{"kind":"audio","voice":true,"audio_duration":7}]}}`)
	m, _ = chatMediaFromJSON(voice)
	if m == nil || m.Kind != "voice" || m.Full != "doc:5" || m.Duration != 7 {
		t.Fatalf("voice = %+v", m)
	}

	sticker := []byte(`{"kind":"document","document":{"id":6,"access_hash":1,"mime_type":"application/x-tgsticker",
		"attributes":[{"kind":"sticker","alt":"😀"}],"thumbs":[{"kind":"size","type":"m","w":128,"h":128}]}}`)
	m, _ = chatMediaFromJSON(sticker)
	if m == nil || m.Kind != "sticker" || !m.Animated || m.Thumb != "doc:6:m" {
		t.Fatalf("sticker = %+v", m)
	}

	m, svc = chatMediaFromJSON([]byte(`{"kind":"service","service_action":{"kind":"pin_message"}}`))
	if m != nil || svc != "pin_message" {
		t.Fatalf("service = %+v %q", m, svc)
	}
	if m, svc = chatMediaFromJSON([]byte(`{}`)); m != nil || svc != "" {
		t.Fatalf("empty = %+v %q", m, svc)
	}
}

func TestPrivateMediaKeyPattern(t *testing.T) {
	for _, ok := range []string{"photo:1:y", "doc:12", "doc:12:m"} {
		if !privateMediaKeyPattern.MatchString(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "doc:", "photo:1", "upload:1:2", "doc:1:../x", "enc:5", "doc:1:m:extra"} {
		if privateMediaKeyPattern.MatchString(bad) {
			t.Errorf("%q allowed", bad)
		}
	}
}

func TestViewGrantWithoutUnlockIsRefused(t *testing.T) {
	srv, err := newServer(uiConfig{SessionKey: []byte("01234567890123456789012345678901")}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	grant, _ := srv.signViewGrant(viewGrant{Actor: "alice", Nonce: "n", Kind: "user", ID: 1, Exp: time.Now().Add(time.Minute).Unix()})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(viewGrantHeader, grant)
	req = req.WithContext(context.WithValue(req.Context(), claimsKey{}, sessionClaims{Actor: "alice", Nonce: "n"}))
	if _, ok := srv.viewGrantFromRequest(req); ok {
		t.Fatal("a grant that does not trace back to an audited unlock was accepted")
	}
}

func TestValidateViewReason(t *testing.T) {
	// notified=true, covert=false, silent=false: the normal mode.
	if _, err := validateViewReason("", "a long enough explanation here", true, true, true, false, false); err == nil {
		t.Error("missing purpose accepted")
	}
	if _, err := validateViewReason("nonsense", "a long enough explanation here", true, true, true, false, false); err == nil {
		t.Error("unknown purpose accepted")
	}
	if _, err := validateViewReason("report", "   too   short  ", true, true, true, false, false); err == nil {
		t.Error("short reason accepted")
	}
	if _, err := validateViewReason("report", "a long enough explanation here", false, true, true, false, false); err == nil {
		t.Error("missing acknowledgement accepted")
	}
	got, err := validateViewReason("report", "  case #7:\n  checking   the reported photo  ", true, true, true, false, false)
	if err != nil || got != "Investigating a report: case #7: checking the reported photo" {
		t.Errorf("valid reason = %q, %v", got, err)
	}
}

func TestValidateViewReasonNeedsEveryConfirmation(t *testing.T) {
	// Normal mode (silent=false): the last confirmation is "notified".
	for _, c := range [][3]bool{{true, false, true}, {true, true, false}, {false, true, true}} {
		if _, err := validateViewReason("report", "a long enough explanation here", c[0], c[1], c[2], false, false); err == nil {
			t.Errorf("confirmations %v accepted", c)
		}
	}
}

// In silent mode the purpose and the reason stay required, but the final
// confirmation is the covert acknowledgement, not the notice one.
func TestValidateViewReasonSilentUsesCovertAck(t *testing.T) {
	const reason = "lawful intercept order 12345"
	// Covert ticked, notice not: accepted in silent mode.
	if _, err := validateViewReason("legal", reason, true, true, false, true, true); err != nil {
		t.Errorf("silent + covert ack rejected: %v", err)
	}
	// Covert not ticked: refused even though the notice box is ticked.
	if _, err := validateViewReason("legal", reason, true, true, true, false, true); err == nil {
		t.Error("silent mode accepted without the covert acknowledgement")
	}
	// The written reason is still required in silent mode.
	if _, err := validateViewReason("legal", "too short", true, true, false, true, true); err == nil {
		t.Error("silent mode accepted a too-short reason")
	}
	// A purpose is still required in silent mode.
	if _, err := validateViewReason("", reason, true, true, false, true, true); err == nil {
		t.Error("silent mode accepted without a purpose")
	}
}

func TestNotifyPrivateViewMessagesTheAccount(t *testing.T) {
	var got map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/system-notice" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"sent":true}`))
	}))
	defer api.Close()
	srv, _ := newServer(uiConfig{SessionKey: []byte("01234567890123456789012345678901"), AdminAPIURL: api.URL}, nil, nil)
	who, err := srv.notifyPrivateView(context.Background(), "user", 42, "Investigating a report: case #7")
	if err != nil || who != 42 {
		t.Fatalf("notify = %d, %v", who, err)
	}
	msg, _ := got["message"].(string)
	if got["user_id"] != float64(42) || !strings.Contains(msg, "Reason: Investigating a report: case #7") || !strings.Contains(msg, "\n") {
		t.Fatalf("notice = %v", got)
	}
}
