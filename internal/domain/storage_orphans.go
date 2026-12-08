package domain

// StorageOrphan is one permanent blob object on the active backend that no
// file_blobs row references. SizeBytes is read from the object itself.
type StorageOrphan struct {
	ObjectKey string
	SizeBytes int64
}

// StorageOrphanReport is the read-only result of reconciling the active blob
// backend against the file_blobs reference set. Supported is false when the
// backend or store cannot enumerate objects; the panel then hides the feature
// instead of reading the empty report as "nothing to clean".
//
// Orphans is bounded by the caller's limit; OrphanCount/OrphanBytes always
// describe the full scan. YoungCount counts orphans too recent to purge (an
// upload may still be writing its file_blobs row).
type StorageOrphanReport struct {
	Backend         string
	Supported       bool
	OnDiskCount     int64
	ReferencedCount int64
	OrphanCount     int64
	OrphanBytes     int64
	YoungCount      int64
	Orphans         []StorageOrphan
	Truncated       bool
}

// PurgeStorageOrphansResult reports one purge pass. Deleted counts objects
// removed (or that would be, in a dry run); Skipped counts objects a reference
// re-check or the minimum age saved; Failed counts objects that errored.
type PurgeStorageOrphansResult struct {
	Scanned    int64
	Deleted    int64
	Skipped    int64
	Failed     int64
	FreedBytes int64
	FirstError string
}
