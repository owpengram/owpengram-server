package miniapps

import (
	"net/http"
	"strings"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
)

func premiumStateFeatures(t *testing.T, env *testEnv) (map[string]any, map[string]string) {
	t.Helper()
	buyer := env.user("+15550001234", "Buyer")
	r := env.do(http.MethodGet, "/miniapps/api/premium/state", env.launch(testPremiumToken, buyer.ID, env.now), nil)
	if r.code != http.StatusOK {
		t.Fatalf("state: %d %s", r.code, r.raw)
	}
	limits, ok := r.body["limits"].(map[string]any)
	if !ok {
		t.Fatalf("state has no limits: %s", r.raw)
	}
	list, ok := r.body["features"].([]any)
	if !ok || len(list) == 0 {
		t.Fatalf("state has no features: %s", r.raw)
	}
	features := make(map[string]string, len(list))
	for _, item := range list {
		f := item.(map[string]any)
		features[f["id"].(string)] = f["title"].(string) + ": " + f["text"].(string)
	}
	return limits, features
}

func limitPair(t *testing.T, limits map[string]any, key string) (float64, float64) {
	t.Helper()
	p, ok := limits[key].(map[string]any)
	if !ok {
		t.Fatalf("limits.%s missing: %v", key, limits)
	}
	return p["free"].(float64), p["premium"].(float64)
}

func TestPremiumStateServesConfiguredLimitsAndTruthfulFeatures(t *testing.T) {
	env := newTestEnv(t)
	limits, features := premiumStateFeatures(t, env)

	for key, want := range map[string][2]float64{
		"upload_max_bytes":      {256 << 20, 1 << 30},
		"channels":              {500, 1000},
		"folders":               {10, 30},
		"pinned_chats":          {5, 10},
		"archive_pinned_chats":  {100, 200},
		"saved_pinned_chats":    {5, 100},
		"chats_per_folder":      {100, 200},
		"public_links":          {5, 20},
		"caption_length":        {1024, 4096},
		"bio_length":            {70, 140},
		"saved_gifs":            {200, 400},
		"faved_stickers":        {5, 10},
		"reactions_per_message": {1, 3},
		"ai_tones":              {5, 20},
	} {
		if free, premium := limitPair(t, limits, key); free != want[0] || premium != want[1] {
			t.Errorf("limits.%s = %v/%v, want %v/%v", key, free, premium, want[0], want[1])
		}
	}
	for _, id := range []string{"double_limits", "more_upload", "longer_texts", "emoji_status", "peer_colors", "profile_badge",
		"ai_compose", "business", "saved_tags", "infinite_reactions", "voice_to_text", "translations", "stories", "support"} {
		if _, ok := features[id]; !ok {
			t.Errorf("feature %q missing; got %v", id, features)
		}
	}
	if len(features) != 14 {
		t.Errorf("features = %d, want 14: %v", len(features), features)
	}
	for id, text := range features {
		lower := strings.ToLower(text)
		if strings.Contains(lower, " ads") || strings.Contains(lower, "4 gb") || strings.Contains(lower, "sticker effect") {
			t.Errorf("feature %q makes a claim this server does not keep: %q", id, text)
		}
	}
	for id, want := range map[string]string{
		"more_upload":        "up to 1 GB each (free: 256 MB)",
		"double_limits":      "Join 1000 channels (free: 500), make 30 folders (10) of 200 chats each (100), pin 10 chats (5), keep 20 public links (5), 400 saved GIFs (200) and 10 favorite stickers (5)",
		"longer_texts":       "140 characters (free: 70) and captions of up to 4096 (free: 1024)",
		"ai_compose":         "20 writing tones (free: 5)",
		"infinite_reactions": "Put up to 3 reactions on a message (free: 1)",
	} {
		if !strings.Contains(features[id], want) {
			t.Errorf("feature %q = %q, want it to contain %q", id, features[id], want)
		}
	}
}

func TestPremiumStateFollowsConfigChanges(t *testing.T) {
	env := newTestEnv(t)
	custom := premiumtext.DefaultLimits()
	custom.UploadMaxFileBytes.Default = 512 << 20
	custom.UploadMaxFileBytes.Premium = 2 << 30
	custom.Channels.Premium = 777
	custom.CaptionLength.Premium = 2048
	custom.Reactions.Premium = 5
	env.h.cfg.PremiumLimits = custom

	limits, features := premiumStateFeatures(t, env)
	if free, premium := limitPair(t, limits, "upload_max_bytes"); free != 512<<20 || premium != 2<<30 {
		t.Fatalf("upload limits = %v/%v", free, premium)
	}
	if _, premium := limitPair(t, limits, "channels"); premium != 777 {
		t.Fatalf("channels premium = %v, want 777", premium)
	}
	for id, want := range map[string]string{
		"more_upload":        "up to 2 GB each (free: 512 MB)",
		"double_limits":      "Join 777 channels",
		"longer_texts":       "captions of up to 2048",
		"infinite_reactions": "Put up to 5 reactions",
	} {
		if !strings.Contains(features[id], want) {
			t.Errorf("feature %q = %q, want it to contain %q", id, features[id], want)
		}
	}
}

// Without an override the mini app reads the limits the server enforces
// (domain.CurrentPremiumLimits, installed from TELESRV_*_LIMIT_* at start).
func TestPremiumStateReadsEnforcedLimits(t *testing.T) {
	limits := domain.DefaultPremiumLimits()
	limits.DialogFilters = domain.PremiumLimitPair{Default: 7, Premium: 25}
	limits.UploadMaxFileBytes.Premium = 3 << 30
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)

	env := newTestEnv(t)
	served, features := premiumStateFeatures(t, env)
	if free, premium := limitPair(t, served, "folders"); free != 7 || premium != 25 {
		t.Fatalf("folders = %v/%v, want 7/25", free, premium)
	}
	for id, want := range map[string]string{
		"double_limits": "make 25 folders (7)",
		"more_upload":   "up to 3 GB each",
	} {
		if !strings.Contains(features[id], want) {
			t.Errorf("feature %q = %q, want it to contain %q", id, features[id], want)
		}
	}
}
