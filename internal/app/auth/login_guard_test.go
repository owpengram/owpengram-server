package auth

import (
	"context"
	"errors"
	"sync"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type fakeLoginGuard struct {
	mu        sync.Mutex
	banned    map[string]bool
	limited   bool
	checks    []bool
	binds     []bool
	bindUsers []int64
	infos     int
}

func (g *fakeLoginGuard) CheckLogin(_ context.Context, ip string, signup bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checks = append(g.checks, signup)
	if g.banned[ip] {
		return domain.ErrLoginAddressBanned
	}
	if signup && g.limited {
		return domain.ErrSignupRateLimited
	}
	return nil
}

func (g *fakeLoginGuard) ObserveBind(_ context.Context, _ domain.Authorization, userID int64, signup bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.binds = append(g.binds, signup)
	g.bindUsers = append(g.bindUsers, userID)
}

func (g *fakeLoginGuard) ObserveClientInfo(context.Context, [8]byte, domain.AuthKeyClientInfo) {
	g.mu.Lock()
	g.infos++
	g.mu.Unlock()
}

func TestLoginGuardRecordsSignupAndLogin(t *testing.T) {
	ctx := context.Background()
	guard := &fakeLoginGuard{banned: map[string]bool{}}
	dialogs := memory.NewDialogStore()
	messages := memory.NewMessageStore(dialogs)
	delivery := memory.NewLoginCodeDeliveryStore(messages, memory.NewUpdateEventStore())
	svc := NewService(memory.NewUserStore(), memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(delivery), WithLoginGuard(guard))
	const phone = "+15550009101"

	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	verifyCodeForSignUp(t, svc, phone, hash, "12345")
	u, _, err := svc.SignUp(ctx, domain.Authorization{AuthKeyID: [8]byte{1}, IP: "203.0.113.5"}, phone, hash, "New", "")
	if err != nil {
		t.Fatalf("SignUp: %v", err)
	}
	hash2, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if _, _, _, err := svc.SignIn(ctx, domain.Authorization{AuthKeyID: [8]byte{2}, IP: "203.0.113.6"}, phone, hash2, "12345"); err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if len(guard.binds) != 2 || !guard.binds[0] || guard.binds[1] || guard.bindUsers[0] != u.ID {
		t.Fatalf("binds = %v users = %v", guard.binds, guard.bindUsers)
	}
	// sendCode for a new number counts as a sign-up, for a known one as a log-in.
	if len(guard.checks) < 3 || !guard.checks[0] {
		t.Fatalf("checks = %v", guard.checks)
	}
}

func TestLoginGuardRefusesBannedAddressAndSignupFlood(t *testing.T) {
	ctx := context.Background()
	guard := &fakeLoginGuard{banned: map[string]bool{"198.51.100.9": true}}
	dialogs := memory.NewDialogStore()
	messages := memory.NewMessageStore(dialogs)
	delivery := memory.NewLoginCodeDeliveryStore(messages, memory.NewUpdateEventStore())
	svc := NewService(memory.NewUserStore(), memory.NewAuthorizationStore(), memory.NewCodeStore(), nil, nil, "12345",
		WithLoginCodeDelivery(delivery), WithLoginGuard(guard))
	const phone = "+15550009102"

	hash, err := svc.SendCode(ctx, phone)
	if err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	verifyCodeForSignUp(t, svc, phone, hash, "12345")
	if _, _, err := svc.SignUp(ctx, domain.Authorization{AuthKeyID: [8]byte{1}, IP: "198.51.100.9"}, phone, hash, "Banned", ""); !errors.Is(err, ErrAccountBanned) {
		t.Fatalf("SignUp from a banned address err = %v, want ErrAccountBanned", err)
	}
	if _, found, _ := svc.UserID(ctx, [8]byte{1}); found {
		t.Fatal("a banned address got an authorization")
	}

	guard.limited = true
	if _, err := svc.SendCode(ctx, "+15550009103"); !errors.Is(err, ErrSignupRateLimited) {
		t.Fatalf("SendCode over the sign-up limit err = %v", err)
	}
}
