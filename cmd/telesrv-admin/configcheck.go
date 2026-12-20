package main

import (
	"net/http"
	"strings"

	"telesrv/internal/config"
)

// A broken .env value must never lock the operator out of the panel: the panel
// starts past any setting that is the server's (loadConfig, panelEssentialKey)
// and these two routes are how it then helps fix it.
//
//   - GET  /api/server/config-issues re-reads .env on every call (it may have
//     been fixed since this process started) and lists every invalid setting:
//     blocking ones stop owpengram-server, the rest it ignores in favour of the
//     default. The panel shows them as a banner and marks the fields.
//   - POST /api/server/env/validate runs the exact save-time check on values an
//     operator is editing, so the field says what is wrong before Save.

type configIssuesResponse struct {
	Issues []config.Issue `json:"issues"`
}

func (s *server) handleConfigIssuesAPI(w http.ResponseWriter, r *http.Request) {
	loaded, err := loadPanelConfig()
	issues := loaded.Issues
	if err != nil {
		// The panel's own settings are broken now (it started before they
		// were): report it like any other blocking setting.
		problem := strings.TrimPrefix(err.Error(), "load config: ")
		issues = append(issues, config.Issue{Key: config.IssueKey(problem), Problem: problem, Blocking: true})
	}
	if issues == nil {
		issues = []config.Issue{}
	}
	writeJSON(w, http.StatusOK, configIssuesResponse{Issues: issues})
}

type validateServerEnvRequest struct {
	Values map[string]string `json:"values"`
}

type validateServerEnvResponse struct {
	OK    bool   `json:"ok"`
	Key   string `json:"key,omitempty"`
	Error string `json:"error,omitempty"`
}

func (s *server) handleValidateServerEnvAPI(w http.ResponseWriter, r *http.Request) {
	var body validateServerEnvRequest
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.validateEnvValues(body.Values))
}

// validateEnvValues is the save-time check: the panel's own rules on upload
// limits first, then the server's config validation of the resulting .env.
func (s *server) validateEnvValues(values map[string]string) validateServerEnvResponse {
	if err := checkUploadLimitValues(values, s.serverCtl.EnvValue); err != nil {
		return validateServerEnvResponse{Key: config.IssueKey(err.Error()), Error: err.Error()}
	}
	if err := s.serverCtl.ValidateEnvValues(values); err != nil {
		return validateServerEnvResponse{Key: config.IssueKey(err.Error()), Error: err.Error()}
	}
	return validateServerEnvResponse{OK: true}
}
