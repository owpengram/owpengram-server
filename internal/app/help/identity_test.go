package help

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestAppConfigIdentityKeyOnEmailServers(t *testing.T) {
	ctx := context.Background()
	phone := NewService(nil, nil)
	phoneCfg, _, err := phone.GetAppConfig(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(phoneCfg.JSON, []byte(IdentityKey)) {
		t.Fatalf("phone server app config carries %s: %s", IdentityKey, phoneCfg.JSON)
	}
	var phoneValues map[string]json.RawMessage
	if err := json.Unmarshal(phoneCfg.JSON, &phoneValues); err != nil {
		t.Fatal(err)
	}
	if string(phoneValues["fragment_prefixes"]) != `["888"]` {
		t.Fatalf("phone server fragment_prefixes = %s", phoneValues["fragment_prefixes"])
	}

	email := NewService(nil, nil, WithEmailSignupEnable(true), WithEmailSignupPhonePrefixes([]string{"777", "8880"}))
	emailCfg, _, err := email.GetAppConfig(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(emailCfg.JSON, &values); err != nil {
		t.Fatal(err)
	}
	if string(values[IdentityKey]) != `"email"` {
		t.Fatalf("%s = %s, want \"email\"", IdentityKey, values[IdentityKey])
	}
	if string(values["fragment_prefixes"]) != `["777","8880"]` || string(values["email_signup_phone_prefixes"]) != `["777","8880"]` {
		t.Fatalf("fragment_prefixes = %s, email_signup_phone_prefixes = %s, want equal", values["fragment_prefixes"], values["email_signup_phone_prefixes"])
	}
	if emailCfg.Hash == phoneCfg.Hash {
		t.Fatal("email server app config shares the phone server hash")
	}
}
