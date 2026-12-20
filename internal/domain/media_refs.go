package domain

import (
	"errors"
	"reflect"
	"time"
)

// MediaKind identifies which table a media_references row points into.
type MediaKind string

const (
	MediaKindDocument MediaKind = "document"
	MediaKindPhoto    MediaKind = "photo"
)

// MediaRefKind identifies why a document/photo is still considered "live" --
// each distinct kind of place that can hold a durable pointer to media gets
// its own ref_kind, so removing one kind of reference (e.g. a deleted
// message) doesn't accidentally drop a still-live reference of another kind
// (e.g. the same document also set as someone's profile photo).
type MediaRefKind string

const (
	MediaRefKindMessageBox     MediaRefKind = "message_box"
	MediaRefKindChannelMessage MediaRefKind = "channel_message"
	MediaRefKindProfilePhoto   MediaRefKind = "profile_photo"
	MediaRefKindStickerSet     MediaRefKind = "sticker_set"
	MediaRefKindGift           MediaRefKind = "gift"
	// MediaRefKindChannelPhoto / MediaRefKindCommunityPhoto: the current
	// avatar of a channel/community (ref_key "channel:<id>" / "community:<id>").
	MediaRefKindChannelPhoto   MediaRefKind = "channel_photo"
	MediaRefKindCommunityPhoto MediaRefKind = "community_photo"
)

// ErrMediaInUse: a document/photo picked for deletion turned out to be
// referenced or held after all; it is kept and its orphaned_at cleared.
var ErrMediaInUse = errors.New("media still referenced")

// MediaReference is one live pointer to a document/photo. GC (the storage
// retention sweep) only considers a document/photo eligible for deletion
// once every reference to it has been removed.
type MediaReference struct {
	Kind    MediaKind
	MediaID int64
	RefKind MediaRefKind
	RefKey  string
}

// OrphanCandidate is a document/photo whose last reference has been removed
// (orphaned_at is set) and is old enough to be considered for the storage
// retention sweep.
type OrphanCandidate struct {
	Kind       MediaKind
	MediaID    int64
	Backend    MediaBackend
	ObjectKey  string
	Size       int64
	OrphanedAt int64 // unix seconds
}

// EvictionCandidate is one document/photo still owning file_blobs bytes,
// used by the active-eviction sweep (TELESRV_STORAGE_EVICTION_ENABLE) to pick
// the oldest media overall across both tables once total physical storage
// exceeds TELESRV_STORAGE_MAX_TOTAL_BYTES.
type EvictionCandidate struct {
	Kind      MediaKind
	MediaID   int64
	CreatedAt time.Time
}

// MediaRefTarget identifies one document/photo embedded in a message's media
// snapshot.
type MediaRefTarget struct {
	Kind MediaKind
	ID   int64
}

// ExtractMediaRefTargets returns every document/photo id embedded anywhere in
// a message's media snapshot, deduplicated: the main photo/document, a live
// photo's video, a link preview's photo and documents, a service action's
// photo (chat photo changes, suggested profile photos), game, invoice, paid
// media, poll and story media, gift documents -- any Photo or Document value
// reachable from media. Used to register/drop media_references rows when a
// message carrying this media is created/edited/deleted.
//
// It walks the value instead of naming fields: a media kind added later is
// covered without touching this function. Missing one is what made the
// storage sweep delete media still shown in chats.
func ExtractMediaRefTargets(media *MessageMedia) []MediaRefTarget {
	if media == nil {
		return nil
	}
	w := mediaRefWalker{seen: make(map[MediaRefTarget]struct{}, 2)}
	w.walk(reflect.ValueOf(media), 0)
	return w.out
}

var (
	photoType    = reflect.TypeOf(Photo{})
	documentType = reflect.TypeOf(Document{})
)

// mediaRefWalkMaxDepth bounds the walk; media snapshots are shallow trees.
const mediaRefWalkMaxDepth = 32

type mediaRefWalker struct {
	seen map[MediaRefTarget]struct{}
	out  []MediaRefTarget
}

func (w *mediaRefWalker) add(kind MediaKind, id int64) {
	if id == 0 {
		return
	}
	t := MediaRefTarget{Kind: kind, ID: id}
	if _, ok := w.seen[t]; ok {
		return
	}
	w.seen[t] = struct{}{}
	w.out = append(w.out, t)
}

func (w *mediaRefWalker) walk(v reflect.Value, depth int) {
	if depth > mediaRefWalkMaxDepth || !v.IsValid() {
		return
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			w.walk(v.Elem(), depth+1)
		}
	case reflect.Struct:
		switch v.Type() {
		case photoType:
			w.add(MediaKindPhoto, v.FieldByName("ID").Int())
		case documentType:
			w.add(MediaKindDocument, v.FieldByName("ID").Int())
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				w.walk(v.Field(i), depth+1)
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			return // []byte: file references, stripped thumbs
		}
		for i := 0; i < v.Len(); i++ {
			w.walk(v.Index(i), depth+1)
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			w.walk(iter.Value(), depth+1)
		}
	}
}
