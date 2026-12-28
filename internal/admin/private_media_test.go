package admin

import (
	"bytes"
	"context"
	"io"
	"testing"
	"testing/iotest"

	"telesrv/internal/domain"
)

type fakePrivateFiles struct {
	data     []byte
	maxLimit int
}

func (f *fakePrivateFiles) GetFile(_ context.Context, req domain.FileDownloadRequest) (domain.FileChunk, bool, error) {
	f.maxLimit = max(f.maxLimit, req.Limit)
	total := int64(len(f.data))
	from := min(req.Offset, total)
	return domain.FileChunk{Bytes: f.data[from:min(from+int64(req.Limit), total)], Total: total}, true, nil
}

func TestPrivateMediaReaderReadsInChunks(t *testing.T) {
	data := make([]byte, 3*privateMediaChunkBytes+123)
	for i := range data {
		data[i] = byte(i * 7 >> 3)
	}
	files := &fakePrivateFiles{data: data}
	f := &privateMediaReader{ctx: context.Background(), files: files, key: "doc:1"}
	if found, err := f.load(0); err != nil || !found {
		t.Fatalf("load = %v, %v", found, err)
	}
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d bytes, err %v; want %d", len(got), err, len(data))
	}
	if files.maxLimit != privateMediaChunkBytes {
		t.Fatalf("asked storage for %d bytes at once", files.maxLimit)
	}

	// The general reader contract, seeks included.
	small := &privateMediaReader{ctx: context.Background(), files: &fakePrivateFiles{data: data[:5000]}, key: "doc:1"}
	if _, err := small.load(0); err != nil {
		t.Fatal(err)
	}
	if err := iotest.TestReader(small, data[:5000]); err != nil {
		t.Fatal(err)
	}
}
