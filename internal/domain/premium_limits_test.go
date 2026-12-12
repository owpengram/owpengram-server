package domain

import "testing"

func TestPremiumLimitPairForAndMax(t *testing.T) {
	p := PremiumLimitPair{Default: 5, Premium: 10}
	if p.For(false) != 5 || p.For(true) != 10 || p.Max() != 10 {
		t.Fatalf("pair 5/10: For(false)=%d For(true)=%d Max=%d", p.For(false), p.For(true), p.Max())
	}
	// A misconfigured premium tier below the free one never lowers the limit.
	low := PremiumLimitPair{Default: 7, Premium: 3}
	if low.For(true) != 7 || low.Max() != 7 {
		t.Fatalf("pair 7/3: For(true)=%d Max=%d, want 7/7", low.For(true), low.Max())
	}
}

func TestPremiumLimitsUploadParts(t *testing.T) {
	l := DefaultPremiumLimits()
	if l.UploadFileParts(false) != 512 || l.UploadFileParts(true) != 2048 {
		t.Fatalf("default upload parts = %d/%d, want 512/2048", l.UploadFileParts(false), l.UploadFileParts(true))
	}
	for _, tc := range []struct {
		bytes int64
		want  int
	}{
		{0, 1}, {1, 1}, {UploadPartBytes, 1}, {UploadPartBytes + 1, 2}, {MaxUploadFileBytesCap, UploadMaxParts},
	} {
		if got := UploadFilePartsForBytes(tc.bytes); got != tc.want {
			t.Errorf("UploadFilePartsForBytes(%d) = %d, want %d", tc.bytes, got, tc.want)
		}
	}
}

func TestPremiumLimitsAppConfigValues(t *testing.T) {
	values := DefaultPremiumLimits().AppConfigValues()
	if len(values) != 24 {
		t.Fatalf("AppConfigValues has %d keys, want 24", len(values))
	}
	got := make(map[string]int64, len(values))
	for _, v := range values {
		if _, dup := got[v.Key]; dup {
			t.Fatalf("duplicate app config key %q", v.Key)
		}
		got[v.Key] = v.Value
	}
	for key, want := range map[string]int64{
		"upload_max_fileparts_default":  512,
		"upload_max_fileparts_premium":  2048,
		"channels_limit_default":        500,
		"channels_limit_premium":        1000,
		"channels_public_limit_premium": 20,
		"dialog_filters_limit_default":  10,
		"dialog_filters_limit_premium":  30,
		"caption_length_limit_default":  1024,
		"caption_length_limit_premium":  4096,
		"saved_gifs_limit_default":      200,
		"saved_gifs_limit_premium":      400,
		"stickers_faved_limit_default":  5,
		"stickers_faved_limit_premium":  10,
		"about_length_limit_premium":    140,
	} {
		if got[key] != want {
			t.Errorf("%s = %d, want %d", key, got[key], want)
		}
	}
}

func TestCurrentPremiumLimitsSetAndReset(t *testing.T) {
	t.Cleanup(ResetPremiumLimits)
	if CurrentPremiumLimits() != DefaultPremiumLimits() {
		t.Fatal("CurrentPremiumLimits without Set differs from the defaults")
	}
	l := DefaultPremiumLimits()
	l.CaptionLength = PremiumLimitPair{Default: 100, Premium: 200}
	l.DialogsPinned = PremiumLimitPair{Default: 3, Premium: 6}
	SetPremiumLimits(l)
	if CurrentPremiumLimits() != l {
		t.Fatal("CurrentPremiumLimits does not return the installed limits")
	}
	if BotCaptionLengthLimit() != 100 {
		t.Fatalf("BotCaptionLengthLimit = %d, want the free tier 100", BotCaptionLengthLimit())
	}
	if PinnedDialogsLimit(0, false) != 3 || PinnedDialogsLimit(0, true) != 6 {
		t.Fatalf("PinnedDialogsLimit main = %d/%d, want 3/6", PinnedDialogsLimit(0, false), PinnedDialogsLimit(0, true))
	}
	if PinnedDialogsLimit(DialogArchiveFolderID, true) != 200 {
		t.Fatalf("PinnedDialogsLimit archive premium = %d, want 200", PinnedDialogsLimit(DialogArchiveFolderID, true))
	}
	ResetPremiumLimits()
	if BotCaptionLengthLimit() != 1024 {
		t.Fatalf("BotCaptionLengthLimit after reset = %d, want 1024", BotCaptionLengthLimit())
	}
}

func TestStickerCollectionLimits(t *testing.T) {
	t.Cleanup(ResetPremiumLimits)
	if StickerCollectionLimit(StickerCollectionFaved, false) != 5 || StickerCollectionLimit(StickerCollectionFaved, true) != 10 {
		t.Fatal("faved sticker limits are not 5/10")
	}
	if StickerCollectionLimit(StickerCollectionGif, false) != 200 || StickerCollectionLimit(StickerCollectionGif, true) != 400 {
		t.Fatal("saved GIF limits are not 200/400")
	}
	if MaxStickerCollectionItems(StickerCollectionGif) != 400 || MaxStickerCollectionItems(StickerCollectionFaved) != 10 {
		t.Fatalf("list caps = %d/%d, want the premium tiers 400/10", MaxStickerCollectionItems(StickerCollectionGif), MaxStickerCollectionItems(StickerCollectionFaved))
	}
}
