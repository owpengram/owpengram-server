package admin

import (
	"context"
	"errors"
	"io"
	"regexp"

	"telesrv/internal/domain"
)

// privateMediaChunkBytes is how much of a stored file is read from storage at
// a time. The viewer seeks inside long videos, so a file is never held whole.
const privateMediaChunkBytes = 1 << 20

// privateMediaKey is the only shape of storage key the viewer may ask for: a
// photo size, a document, or a document thumbnail. Anything else (upload
// parts, encrypted files, blobs by object key) is refused outright.
var privateMediaKey = regexp.MustCompile(`^(photo:[0-9]{1,20}:[A-Za-z0-9_]{1,8}|doc:[0-9]{1,20}(:[A-Za-z0-9_]{1,8})?)$`)

// PrivateMediaFile opens one stored file by its storage location key for the
// console's private-content viewer. Which file a viewer may see is decided by
// the panel (it gates the whole viewer behind a password re-check and an
// audit row); this only fetches bytes, and only for photo/document keys. The
// reader is tied to ctx and loads the file piece by piece, whatever its size.
func (s *Service) PrivateMediaFile(ctx context.Context, locationKey string) (io.ReadSeeker, bool, error) {
	if s == nil || s.photos == nil || !privateMediaKey.MatchString(locationKey) {
		return nil, false, nil
	}
	f := &privateMediaReader{ctx: ctx, files: s.photos, key: locationKey}
	found, err := f.load(0)
	if err != nil || !found || f.size <= 0 {
		return nil, false, err
	}
	return f, true, nil
}

type privateMediaFiles interface {
	GetFile(ctx context.Context, req domain.FileDownloadRequest) (domain.FileChunk, bool, error)
}

// privateMediaReader is an io.ReadSeeker over a stored file that keeps only
// the current chunk in memory.
type privateMediaReader struct {
	ctx   context.Context
	files privateMediaFiles
	key   string

	size    int64
	pos     int64
	buf     []byte
	bufFrom int64
}

func (f *privateMediaReader) load(offset int64) (bool, error) {
	chunk, found, err := f.files.GetFile(f.ctx, domain.FileDownloadRequest{
		LocationKey: f.key,
		Offset:      offset,
		Limit:       privateMediaChunkBytes,
	})
	if err != nil || !found {
		return false, err
	}
	f.buf, f.bufFrom, f.size = chunk.Bytes, offset, chunk.Total
	return true, nil
}

func (f *privateMediaReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if f.pos >= f.size {
		return 0, io.EOF
	}
	if f.pos < f.bufFrom || f.pos >= f.bufFrom+int64(len(f.buf)) {
		found, err := f.load(f.pos)
		if err != nil {
			return 0, err
		}
		if !found || len(f.buf) == 0 {
			// Deleted or cut short while it was being read.
			return 0, io.ErrUnexpectedEOF
		}
	}
	n := copy(p, f.buf[f.pos-f.bufFrom:])
	f.pos += int64(n)
	return n, nil
}

func (f *privateMediaReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.pos
	case io.SeekEnd:
		offset += f.size
	default:
		return 0, errors.New("private media: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("private media: negative position")
	}
	f.pos = offset
	return offset, nil
}
