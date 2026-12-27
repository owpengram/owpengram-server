package main

import (
	"net/http/httptest"
	"testing"
)

func TestRoutineCommandsMayOmitTheReason(t *testing.T) {
	s := &server{}
	r := httptest.NewRequest("POST", "/api/actions/set-profile", nil)

	meta := s.commandMetaFromAPI(r, "", "  ", true, "set-profile")
	if meta.Reason != routineReasonPlaceholder {
		t.Fatalf("routine command without a reason: got %q, want the placeholder", meta.Reason)
	}
	meta = s.commandMetaFromAPI(r, "", "typo in the name", true, "set-profile")
	if meta.Reason != "typo in the name" {
		t.Fatalf("an operator's own reason must be kept, got %q", meta.Reason)
	}
}

func TestDestructiveCommandsKeepRequiringAReason(t *testing.T) {
	s := &server{}
	r := httptest.NewRequest("POST", "/api/actions/delete-account", nil)
	for _, prefix := range []string{
		"delete-account", "grant-stars-all", "auto-subscribe-backfill", "create-broadcast",
		"restart-server", "delete-messages", "revoke-sessions", "set-phone", "set-login-email",
		"admin-operator-delete", "grant-stars", "debit-stars", "evasion-ip-ban",
	} {
		if isRoutineCommand(prefix) {
			t.Errorf("%s must not be routine", prefix)
		}
		if meta := s.commandMetaFromAPI(r, "", "", true, prefix); meta.Reason != "" {
			t.Errorf("%s: an empty reason must stay empty for the domain service to reject, got %q", prefix, meta.Reason)
		}
	}
}

func TestRequestDependentTiers(t *testing.T) {
	s := &server{}
	r := httptest.NewRequest("POST", "/api/actions/set-frozen", nil)
	// Unfreezing is routine, freezing is not.
	if got := s.commandMetaFromAPITier(r, "", "", true, "set-frozen", true).Reason; got != routineReasonPlaceholder {
		t.Fatalf("unfreeze without a reason: got %q", got)
	}
	if got := s.commandMetaFromAPITier(r, "", "", true, "set-frozen", false).Reason; got != "" {
		t.Fatalf("freeze without a reason must stay empty, got %q", got)
	}
}
