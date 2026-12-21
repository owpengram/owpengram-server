package help

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// TestAppConfigGifSearchEmojies: TDesktop's GIF panel footer lists these
// emoji as search sections (gif_search_emojies). Telegram sends this exact
// list; without it the client falls back to its own older list.
func TestAppConfigGifSearchEmojies(t *testing.T) {
	cfg, _, err := (*Service)(nil).GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		GifSearchUsername string   `json:"gif_search_username"`
		GifSearchEmojies  []string `json:"gif_search_emojies"`
	}
	if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
		t.Fatalf("app config json invalid: %v", err)
	}
	want := []string{"👍", "🤔", "😍", "😡", "🥳", "😂", "😮", "🙄", "😎", "👎"}
	if !reflect.DeepEqual(decoded.GifSearchEmojies, want) {
		t.Fatalf("gif_search_emojies = %q, want %q", decoded.GifSearchEmojies, want)
	}
	if decoded.GifSearchUsername != "gif" {
		t.Fatalf("gif_search_username = %q, want gif", decoded.GifSearchUsername)
	}
}
