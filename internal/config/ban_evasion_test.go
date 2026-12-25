package config

import (
	"strings"
	"testing"
	"time"
)

func TestBanEvasionDefaults(t *testing.T) {
	cfg, err := loadBanEvasionConfig(envSource{})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LoginHistoryEnabled || cfg.LoginHistoryRetention != 90*24*time.Hour || cfg.SharedIPMaxAccounts != 20 {
		t.Fatalf("defaults: %+v", cfg)
	}
	if len(cfg.ProxyProtocolTrusted) != 0 || len(cfg.WebSocketTrustedProxies) != 0 || len(cfg.IgnoreNetworks) != 0 {
		t.Fatalf("real-IP trust must be off by default: %+v", cfg)
	}
}

func TestBanEvasionParsesNetworks(t *testing.T) {
	cfg, err := loadBanEvasionConfig(envSource{
		"TELESRV_EVASION_IGNORE_NETWORKS":         "152.89.254.50, 2001:db8::/48",
		"TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS": "152.89.254.50/32",
		"TELESRV_WEBSOCKET_TRUSTED_PROXIES":       "172.16.0.0/12,127.0.0.1",
		"TELESRV_LOGIN_HISTORY_ENABLE":            "false",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.IgnoreNetworks[0].String(); got != "152.89.254.50/32" {
		t.Fatalf("bare IP = %s", got)
	}
	if len(cfg.WebSocketTrustedProxies) != 2 || cfg.ProxyProtocolTrusted[0].String() != "152.89.254.50/32" || cfg.LoginHistoryEnabled {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestBanEvasionRejectsBadValues(t *testing.T) {
	for _, env := range []envSource{
		{"TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS": "abc"},
		{"TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS": "1"},
		{"TELESRV_LOGIN_HISTORY_RETENTION": "1h"},
		{"TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS": "not-a-network"},
	} {
		if _, err := loadBanEvasionConfig(env); err == nil {
			t.Errorf("want an error for %v", env)
		} else if !strings.Contains(err.Error(), "TELESRV_") {
			t.Errorf("error must name the key: %v", err)
		}
	}
}
