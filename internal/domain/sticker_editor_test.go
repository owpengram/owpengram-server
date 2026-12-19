package domain

import "testing"

func TestValidBotStickerSetShortName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"cats_by_TestBot", true},
		{"Cats2_by_testbot", true},
		{"a_b_by_testbot", true},
		{"_by_testbot", false},
		{"cats_by_otherbot", false},
		{"2cats_by_testbot", false},
		{"ca__ts_by_testbot", false},
		{"cats__by_testbot", false},
		{"cats-x_by_testbot", false},
		{"cats", false},
		{"a_by_testbot", true},
	}
	for _, tc := range cases {
		if got := ValidBotStickerSetShortName(tc.name, "TestBot"); got != tc.want {
			t.Fatalf("%q = %v, want %v", tc.name, got, tc.want)
		}
	}
	long := "a"
	for len(long)+len("_by_testbot") < MaxBotStickerSetShortNameLen {
		long += "b"
	}
	if !ValidBotStickerSetShortName(long+"_by_testbot", "testbot") || ValidBotStickerSetShortName(long+"b_by_testbot", "testbot") {
		t.Fatal("64-character limit not applied")
	}
	if ValidBotStickerSetShortName("cats_by_", "") {
		t.Fatal("empty bot username accepted")
	}
}

func TestSplitStickerEmojis(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"😀", 1},
		{"😀😁", 2},
		{"❤️", 1},
		{"👍🏽", 1},
		{"👨‍👩‍👧", 1},
		{"🇺🇦🇺🇸", 2},
		{"1️⃣", 1},
		{"abc", 0},
		{"😀a", 0},
		{"", 0},
	}
	for _, tc := range cases {
		if got := SplitStickerEmojis(tc.raw); len(got) != tc.want {
			t.Fatalf("%q = %q, want %d parts", tc.raw, got, tc.want)
		}
	}
	if !ValidStickerEmoji("👨‍👩‍👧") || ValidStickerEmoji("😀😁") || ValidStickerEmoji("x") {
		t.Fatal("ValidStickerEmoji")
	}
}

func TestMaxStickerSetItemsFor(t *testing.T) {
	if MaxStickerSetItemsFor(StickerSetKindEmoji, false) != MaxCustomEmojiSetItems || MaxStickerSetItemsFor(StickerSetKindStickers, false) != 120 {
		t.Fatal("set limits")
	}
}
