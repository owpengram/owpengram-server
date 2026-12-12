package domain

import (
	"encoding/json"
	"testing"
)

func TestWallpaperWithDocumentCloneEqualAndJSON(t *testing.T) {
	uploaded := UserWallpaper{
		ID: 1, AccessHash: 2, Slug: "slug", OwnerUserID: 3,
		Document: Document{ID: 10, AccessHash: 11, MimeType: "image/jpeg", FileReference: []byte{1},
			Thumbs: []PhotoSize{{Kind: PhotoSizeKindDefault, Type: "m", W: 155, H: 320, Size: 9}}},
		Settings: WallpaperSettings{Blur: true},
	}
	wp := uploaded.ChatWallpaper(nil)
	if !wp.Settings.Blur || wp.Document == nil || wp.Document.ID != 10 {
		t.Fatalf("ChatWallpaper = %+v", wp)
	}
	custom := uploaded.ChatWallpaper(&WallpaperSettings{Motion: true})
	if custom.Settings.Blur || !custom.Settings.Motion {
		t.Fatalf("ChatWallpaper settings override = %+v", custom.Settings)
	}

	clone := CloneWallpaperPtr(wp)
	if clone.Document == wp.Document || !WallpaperEqual(clone, wp) {
		t.Fatalf("clone must be equal but not share the document")
	}
	clone.Document.Thumbs[0].W = 999
	if wp.Document.Thumbs[0].W != 155 {
		t.Fatalf("clone shares thumbs with the original")
	}
	other := CloneWallpaperPtr(wp)
	other.Document.ID = 20
	if WallpaperEqual(other, wp) {
		t.Fatalf("different documents compare equal")
	}
	noDoc := CloneWallpaperPtr(wp)
	noDoc.Document = nil
	if WallpaperEqual(noDoc, wp) || WallpaperEqual(wp, noDoc) {
		t.Fatalf("document vs none compare equal")
	}
	settingsChanged := CloneWallpaperPtr(wp)
	settingsChanged.Settings.Motion = true
	if WallpaperEqual(settingsChanged, wp) {
		t.Fatalf("settings change ignored")
	}

	raw, err := json.Marshal(MessageChatWallpaperAction{Wallpaper: *wp, ForBoth: true})
	if err != nil {
		t.Fatal(err)
	}
	var back MessageChatWallpaperAction
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !back.ForBoth || !WallpaperEqual(&back.Wallpaper, wp) || len(back.Wallpaper.Document.Thumbs) != 1 {
		t.Fatalf("JSON round trip = %+v", back)
	}
}
