package admin

import (
	"context"
	"strings"
	"testing"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
)

type fakePayments struct {
	fakeCryptoPay
	calls []string
}

func (f *fakePayments) PaymentsOverview(context.Context) (cryptopay.PaymentsOverview, error) {
	return cryptopay.PaymentsOverview{}, nil
}

func (f *fakePayments) SetProviderEnabled(_ context.Context, id string, on bool, version int64, actor string, dryRun bool) (cryptopay.ProviderCheck, error) {
	mode := "apply"
	if dryRun {
		mode = "dry"
	}
	f.calls = append(f.calls, strings.Join([]string{id, map[bool]string{true: "on", false: "off"}[on], mode, actor}, ":"))
	st := domain.CryptoPayProviderSettings{Version: version + 1}
	st.SetProviderEnabled(id, on)
	return cryptopay.ProviderCheck{Settings: st, Changed: []string{"provider"}}, nil
}

// The per-provider switch is an ordinary command: a dry run first, then
// the change, journalled and replayed by command id.
func TestSetPaymentsProviderEnabledCommand(t *testing.T) {
	fake := &fakePayments{}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), CryptoPay: fake, Now: fixedNow})
	ctx := context.Background()
	if _, err := svc.SetPaymentsProviderEnabled(ctx, PaymentsProviderEnabledRequest{CommandMeta: meta("pe-0", true)}); err == nil {
		t.Fatal("no provider accepted")
	}
	dry, err := svc.SetPaymentsProviderEnabled(ctx, PaymentsProviderEnabledRequest{CommandMeta: meta("pe-dry", true), Provider: " NOWPayments ", ExpectedVersion: 2})
	if err != nil || !dry.DryRun || !strings.Contains(dry.Message, "switch NOWPayments off") || !strings.Contains(dry.Message, "still complete") {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	res, err := svc.SetPaymentsProviderEnabled(ctx, PaymentsProviderEnabledRequest{CommandMeta: meta("pe-1", false), Provider: "nowpayments", Enabled: true, ExpectedVersion: 2})
	if err != nil || res.Message != "NOWPayments switched on" || res.Details["provider"] != "nowpayments" {
		t.Fatalf("apply: %+v %v", res, err)
	}
	replay, err := svc.SetPaymentsProviderEnabled(ctx, PaymentsProviderEnabledRequest{CommandMeta: meta("pe-1", false), Provider: "nowpayments", Enabled: true, ExpectedVersion: 2})
	if err != nil || !replay.AlreadyExecuted {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if strings.Join(fake.calls, ",") != "nowpayments:off:dry:alice,nowpayments:on:apply:alice" {
		t.Fatalf("calls %v", fake.calls)
	}
}
