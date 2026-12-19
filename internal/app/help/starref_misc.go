package help

import (
	"bytes"
	"encoding/json"

	"telesrv/internal/domain"
)

// wave4-misc: TELESRV_STARREF_ENABLED=false turns bot affiliate programs off.
// The clients read starref_program_allowed (a bot owner may set up a program)
// and starref_connect_allowed (users may join programs) from the app config
// and hide their screens when either is false.

// WithStarRefEnabled sets whether affiliate programs are offered (default
// true).
func WithStarRefEnabled(enabled bool) Option {
	return func(s *Service) {
		s.starRefDisabled = !enabled
	}
}

// withStarRefDisabled overwrites both keys with false on top of the code
// default or an operator's DB row and moves the hash, so cached clients
// refetch and hide the screens.
func withStarRefDisabled(cfg domain.AppConfig, disabled bool) domain.AppConfig {
	if !disabled {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	values["starref_program_allowed"] = json.RawMessage("false")
	values["starref_connect_allowed"] = json.RawMessage("false")
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	return domain.AppConfig{Client: cfg.Client, Hash: cfg.Hash + 8000009, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}
