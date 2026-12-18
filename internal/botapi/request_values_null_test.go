package botapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// python-telegram-bot's first getUpdates sends "offset": null; Telegram reads
// null as "not set". Large ids must also keep every digit.
func TestRequestValuesJSONNullIsAbsent(t *testing.T) {
	r := httptest.NewRequest("POST", "/bot1:x/getUpdates",
		strings.NewReader(`{"offset": null, "timeout": 50, "chat_id": -1001234567890123, "allowed_updates": ["message","callback_query"]}`))
	r.Header.Set("Content-Type", "application/json")
	values, err := requestValues(r)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := values["offset"]; ok {
		t.Fatalf("offset = %q, want absent", v)
	}
	if values["timeout"] != "50" || values["chat_id"] != "-1001234567890123" {
		t.Fatalf("values = %v", values)
	}
	if values["allowed_updates"] != `["message","callback_query"]` {
		t.Fatalf("allowed_updates = %q", values["allowed_updates"])
	}
}
