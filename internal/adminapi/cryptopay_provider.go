package adminapi

import (
	"net/http"

	"telesrv/internal/admin"
)

// Hosted payment provider (NOWPayments) endpoints. The API key and IPN
// secret arrive only in /provider/set and /provider/test request bodies and
// are never written back.

func (s *Server) handleCryptoPayProvider(w http.ResponseWriter, r *http.Request) {
	view, err := s.svc.CryptoPayProvider(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSetCryptoPayProvider(w http.ResponseWriter, r *http.Request) {
	var req admin.CryptoPayProviderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.SetCryptoPayProvider(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleTestCryptoPayProvider(w http.ResponseWriter, r *http.Request) {
	var req admin.CryptoPayProviderTestRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := s.svc.TestCryptoPayProvider(r.Context(), req)
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleReconcileCryptoPayProvider(w http.ResponseWriter, r *http.Request) {
	var req admin.CryptoPayProviderPaymentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.ReconcileCryptoPayProvider(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleSandboxPayCryptoPayProvider(w http.ResponseWriter, r *http.Request) {
	var req admin.CryptoPayProviderPaymentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.SandboxPayCryptoPayProvider(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleSettleCryptoPayProviderExtra(w http.ResponseWriter, r *http.Request) {
	var req admin.CryptoPayProviderExtraRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.SettleCryptoPayProviderExtra(r.Context(), req)
	writeCommandResult(w, result, err)
}

// Payments: the provider list (no credentials, not even masked ones) and
// the per-provider switch.

func (s *Server) handlePaymentsOverview(w http.ResponseWriter, r *http.Request) {
	view, err := s.svc.PaymentsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSetPaymentsProviderEnabled(w http.ResponseWriter, r *http.Request) {
	var req admin.PaymentsProviderEnabledRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.SetPaymentsProviderEnabled(r.Context(), req)
	writeCommandResult(w, result, err)
}
