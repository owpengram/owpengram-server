// Package attachmenuicon bundles the neutral icon the server sends for an
// attachment-menu bot that has no icon of its own.
//
// Clients draw attachMenuBot icons from SVG documents: Telegram Desktop and
// the web client take the "default_static" icon, Android also its
// "android_side_menu_static" one; Desktop uses the SVG as a mask and tints it
// with the menu icon colour, so the shape must be a single solid fill.
// default_static.svg is a 24x24 "apps" glyph (three rounded squares and a
// circle) drawn for this server.
//
// A different SVG must get a new DocumentID: clients cache documents by id.
package attachmenuicon

import (
	_ "embed"
)

// SVG is the icon document's content.
//
//go:embed default_static.svg
var SVG []byte

// SHA256 is the hex digest of SVG.
const SHA256 = "1a0acf3fbcb12217c17e5db1e15d6395afe277fef68b3c5b0ae4efab6dc60719"

// DocumentID is the system document that carries SVG.
const DocumentID int64 = 2814884320970340489

// DocumentAccessHash pairs with DocumentID.
const DocumentAccessHash int64 = 3019975992004267967

// MimeType of the icon document.
const MimeType = "image/svg+xml"

// FileName of the icon document.
const FileName = "attach_menu_default.svg"

// IconNames are the attachMenuBotIcon names the default icon is sent under
// when a bot has no icon of that name.
var IconNames = []string{"default_static", "android_side_menu_static"}
