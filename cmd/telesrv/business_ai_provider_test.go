package main

import (
	"testing"

	"go.uber.org/zap"

	"telesrv/internal/config"
)

// The quick-reply template is the default: greeting/away replies are the
// account owner's own messages, never the customer's text echoed back.
func TestBusinessAutomationDefaultsToTemplate(t *testing.T) {
	for provider, want := range map[string]int{"": 1, "template": 1, "quick_reply": 1, "echo": 2} {
		opts := newBusinessAutomationOptions(config.Config{BusinessAIProvider: provider}, nil, nil, zap.NewNop())
		if len(opts) != want {
			t.Errorf("provider %q: %d options, want %d (online checker + reply provider only for echo)", provider, len(opts), want)
		}
	}
}
