package domain

import "strings"

// The cloud files channel is this server's stand-in for Telegram's
// @tdhbcfiles: Telegram Desktop fetches its optional emoji sets and the
// spellchecker dictionaries (a JSON manifest post plus one zip post per
// language) from posts of that public channel, resolved by username on the
// account's own server (chat_helpers/emoji_sets_manager.cpp,
// chat_helpers/spellchecker_common.cpp, mtproto/dedicated_file_loader.cpp).
//
// It is not a row in the channels table: contacts.resolveUsername and
// channels.getMessages answer it from the startup seed
// (files.Service.SeedCloudFiles), and the files are ordinary documents served
// by upload.getFile. The id is far above anything the channel id allocator
// hands out, and the access hash is fixed so a resolved channel stays valid
// across restarts.
const (
	CloudFilesChannelID         int64 = 777000000001
	CloudFilesChannelAccessHash int64 = 4410917265033468317
	CloudFilesChannelUsername         = "tdhbcfiles"
	CloudFilesChannelTitle            = "Cloud Files"
)

// CloudFilesPost is one post of the cloud files channel: either text (the
// dictionaries manifest) or a document (an emoji set or dictionary zip).
type CloudFilesPost struct {
	ID       int
	Date     int
	Text     string
	Document *Document
}

// IsCloudFilesChannelUsername reports whether username names the cloud
// files channel (case-insensitive, leading "@" ignored).
func IsCloudFilesChannelUsername(username string) bool {
	return strings.EqualFold(NormalizeUsername(username), CloudFilesChannelUsername)
}
