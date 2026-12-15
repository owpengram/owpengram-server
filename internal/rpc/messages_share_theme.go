package rpc

import "github.com/owpengram/owpengram-td/tg"

// shareThemeBackdropsHash is the hash of the (empty) share-theme backdrop
// catalog. It must not be 0: a client with no cache asks with hash 0, and
// answering that with shareThemeBackdropsNotModified would leave it without
// a catalog (the iOS QR studio waits for the first real answer). Change it
// whenever the catalog below changes.
const shareThemeBackdropsHash = 0x0b4d0001

// shareThemeBackdrops answers messages.getShareThemeBackdrops: the colour
// backdrops offered for the profile QR / share card. There is no catalog on
// this server yet, so the list is empty; clients then show only their own
// palettes. The method must still answer: iOS retries a 500 every 2 seconds
// for as long as the screen is open.
func shareThemeBackdrops(hash int) tg.ShareThemeBackdropsClass {
	if hash == shareThemeBackdropsHash {
		return &tg.ShareThemeBackdropsNotModified{}
	}
	return &tg.ShareThemeBackdrops{
		Hash:      shareThemeBackdropsHash,
		Backdrops: []tg.ShareThemeBackdropOption{},
	}
}
