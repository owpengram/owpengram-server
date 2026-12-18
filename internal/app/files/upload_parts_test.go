package files

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

func TestSaveFilePartQuotaTreatsRetryAsOverwrite(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, blobs := newUploadPartTestService(t, media, domain.UploadPartQuota{MaxBytes: 4, MaxParts: 1, MaxFiles: 1})

	if _, err := svc.SaveFilePart(ctx, 10, 100, 0, []byte("1234")); err != nil {
		t.Fatalf("save first part: %v", err)
	}
	firstParts, err := media.LoadFileParts(ctx, 10, 100)
	if err != nil || len(firstParts) != 1 || firstParts[0].ObjectKey == "" {
		t.Fatalf("load first part metadata: parts=%+v err=%v", firstParts, err)
	}
	firstKey := firstParts[0].ObjectKey
	if _, err := svc.SaveFilePart(ctx, 10, 100, 0, []byte("1234")); err != nil {
		t.Fatalf("retry same part should overwrite without extra quota: %v", err)
	}
	parts, err := media.LoadFileParts(ctx, 10, 100)
	if err != nil {
		t.Fatalf("load parts: %v", err)
	}
	if len(parts) != 1 || parts[0].Size != 4 || parts[0].ObjectKey == "" || parts[0].ObjectKey == firstKey {
		t.Fatalf("parts after retry = %+v", parts)
	}
	if _, err := blobs.GetUploadPart(ctx, firstKey); err == nil {
		t.Fatalf("replaced upload part object %q still exists", firstKey)
	}
	data, err := svc.assembleUpload(ctx, 10, 100, 1)
	if err != nil {
		t.Fatalf("assemble upload: %v", err)
	}
	if string(data) != "1234" {
		t.Fatalf("assembled data = %q", data)
	}
}

func TestSaveFilePartQuotaRejectsNewFileOverLimit(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{MaxBytes: 8, MaxParts: 4, MaxFiles: 1})

	if _, err := svc.SaveFilePart(ctx, 10, 100, 0, []byte("1234")); err != nil {
		t.Fatalf("save first file part: %v", err)
	}
	_, err := svc.SaveFilePart(ctx, 10, 101, 0, []byte("12"))
	if !errors.Is(err, domain.ErrUploadQuotaExceeded) {
		t.Fatalf("save second file err = %v, want ErrUploadQuotaExceeded", err)
	}
}

func TestSaveFilePartQuotaRejectsPartAndByteOverLimit(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{MaxBytes: 5, MaxParts: 1, MaxFiles: 2})

	if _, err := svc.SaveFilePart(ctx, 10, 100, 0, []byte("1234")); err != nil {
		t.Fatalf("save first part: %v", err)
	}
	_, err := svc.SaveFilePart(ctx, 10, 100, 1, []byte("12"))
	if !errors.Is(err, domain.ErrUploadQuotaExceeded) {
		t.Fatalf("save second part err = %v, want ErrUploadQuotaExceeded", err)
	}
	_, err = svc.SaveFilePart(ctx, 10, 100, 0, []byte("123456"))
	if !errors.Is(err, domain.ErrUploadQuotaExceeded) {
		t.Fatalf("grow retried part err = %v, want ErrUploadQuotaExceeded", err)
	}
}

func TestCreateDocumentFromUploadStreamsBodyAndCleansParts(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	blobs := &countingUploadPartBackend{LocalFS: local}
	svc := NewService(media, blobs, 2, WithVideoThumbnailer(nil))

	parts := []string{
		strings.Repeat("a", 1024),
		strings.Repeat("b", 1024),
		strings.Repeat("c", 1024),
	}
	for i, part := range parts {
		if _, err := svc.SaveBigFilePart(ctx, 10, 200, i, len(parts), []byte(part)); err != nil {
			t.Fatalf("SaveBigFilePart %d: %v", i, err)
		}
	}
	doc, err := svc.CreateDocumentFromUpload(ctx,
		domain.UploadedFileRef{OwnerUserID: 10, FileID: 200, Parts: len(parts), Name: "large.bin", Big: true},
		domain.DocumentSpec{MimeType: "application/octet-stream"},
	)
	if err != nil {
		t.Fatalf("CreateDocumentFromUpload: %v", err)
	}
	if doc.Size != int64(len(parts[0])+len(parts[1])+len(parts[2])) {
		t.Fatalf("doc size = %d", doc.Size)
	}
	if blobs.getUploadPartCalls != 0 {
		t.Fatalf("streaming document path called GetUploadPart %d times", blobs.getUploadPartCalls)
	}
	if remaining, err := media.LoadFileParts(ctx, 10, 200); err != nil || len(remaining) != 0 {
		t.Fatalf("upload parts after success = %+v err=%v", remaining, err)
	}
	blob, ok, err := media.GetFileBlob(ctx, "doc:"+strconv.FormatInt(doc.ID, 10))
	if err != nil || !ok {
		t.Fatalf("body file blob ok=%v err=%v", ok, err)
	}
	body, err := local.Get(ctx, blob.ObjectKey)
	if err != nil {
		t.Fatalf("read body blob: %v", err)
	}
	if string(body) != strings.Join(parts, "") {
		t.Fatalf("body blob mismatch")
	}
	replayed, err := svc.CreateDocumentFromUpload(ctx,
		domain.UploadedFileRef{OwnerUserID: 10, FileID: 200, Parts: len(parts), Name: "large.bin", Big: true},
		domain.DocumentSpec{MimeType: "application/octet-stream"},
	)
	if err != nil {
		t.Fatalf("replay CreateDocumentFromUpload after part cleanup: %v", err)
	}
	if replayed.ID != doc.ID || replayed.AccessHash != doc.AccessHash {
		t.Fatalf("replayed document = %d/%d, want original %d/%d", replayed.ID, replayed.AccessHash, doc.ID, doc.AccessHash)
	}
	if _, err := svc.CreateDocumentFromUpload(ctx,
		domain.UploadedFileRef{OwnerUserID: 10, FileID: 200, Parts: len(parts), Name: "large.bin", Big: true},
		domain.DocumentSpec{MimeType: "text/plain"},
	); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("changed materialization intent err = %v, want ErrFilePartsInvalid", err)
	}
}

func TestCreatePhotoFromUploadReceiptReplaysAfterPartCleanup(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{})
	file := domain.UploadedFileRef{OwnerUserID: 10, FileID: 201, Parts: 1, Name: "photo.jpg"}
	if _, err := svc.SaveFilePart(ctx, file.OwnerUserID, file.FileID, 0, []byte("image-bytes")); err != nil {
		t.Fatalf("SaveFilePart: %v", err)
	}
	first, err := svc.CreatePhotoFromUpload(ctx, file)
	if err != nil {
		t.Fatalf("CreatePhotoFromUpload: %v", err)
	}
	if remaining, err := media.LoadFileParts(ctx, file.OwnerUserID, file.FileID); err != nil || len(remaining) != 0 {
		t.Fatalf("upload parts after photo materialization = %+v err=%v", remaining, err)
	}
	replayed, err := svc.CreatePhotoFromUpload(ctx, file)
	if err != nil {
		t.Fatalf("replay CreatePhotoFromUpload: %v", err)
	}
	if replayed.ID != first.ID || replayed.AccessHash != first.AccessHash {
		t.Fatalf("replayed photo = %d/%d, want original %d/%d", replayed.ID, replayed.AccessHash, first.ID, first.AccessHash)
	}
	changed := file
	changed.Name = "different.jpg"
	if _, err := svc.CreatePhotoFromUpload(ctx, changed); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("changed photo intent err = %v, want ErrFilePartsInvalid", err)
	}
}

// fixedPremium is a PremiumChecker answering the same for every user.
func fixedPremium(premium bool) PremiumChecker {
	return func(context.Context, int64) bool { return premium }
}

// TestUploadFileLimitRejectsAssembledSizeOverTier covers the per-file size
// limit (TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT/_PREMIUM) at assembly time:
// it is checked against the TOTAL assembled size, and the Premium tier
// allows more. An uploader whose Premium expired is back on the free tier.
func TestUploadFileLimitRejectsAssembledSizeOverTier(t *testing.T) {
	ctx := context.Background()
	const freeLimit, premiumLimit = 2048, 4096
	for _, tc := range []struct {
		name    string
		premium bool
		size    int
		wantErr error
	}{
		{"free at limit", false, freeLimit, nil},
		{"free over limit", false, freeLimit + 1, domain.ErrFileTooLarge},
		{"premium over free limit", true, freeLimit + 1, nil},
		{"premium at premium limit", true, premiumLimit, nil},
		{"premium over premium limit", true, premiumLimit + 1, domain.ErrFileTooLarge},
		{"expired premium over free limit", false, premiumLimit, domain.ErrFileTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			media := newFakeMediaStore()
			local, err := NewLocalFS(t.TempDir())
			if err != nil {
				t.Fatalf("NewLocalFS: %v", err)
			}
			svc := NewService(media, local, 2, WithVideoThumbnailer(nil), WithUploadFileLimits(freeLimit, premiumLimit))
			svc.SetPremiumChecker(fixedPremium(tc.premium))
			if _, err := svc.SaveBigFilePart(ctx, 10, 300, 0, 1, []byte(strings.Repeat("a", tc.size))); err != nil {
				t.Fatalf("SaveBigFilePart: %v", err)
			}
			doc, err := svc.CreateDocumentFromUpload(ctx,
				domain.UploadedFileRef{OwnerUserID: 10, FileID: 300, Parts: 1, Name: "big.bin", Big: true},
				domain.DocumentSpec{MimeType: "application/octet-stream"},
			)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("CreateDocumentFromUpload err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateDocumentFromUpload: %v", err)
			}
			if doc.Size != int64(tc.size) {
				t.Fatalf("doc size = %d, want %d", doc.Size, tc.size)
			}
		})
	}
}

// TestUploadFileLimitRejectsPartsBeyondTier: a full-size part whose index or
// declared part count means the file must exceed the tier's byte limit is
// refused up front with FILE_PARTS_INVALID, before anything is written;
// Premium raises the bound.
func TestUploadFileLimitRejectsPartsBeyondTier(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	// 2 parts free, 4 parts with Premium.
	svc := NewService(media, local, 2, WithVideoThumbnailer(nil), WithUploadFileLimits(2*MaxUploadPartBytes, 4*MaxUploadPartBytes))
	premium := false
	svc.SetPremiumChecker(func(context.Context, int64) bool { return premium })
	part := make([]byte, MaxUploadPartBytes)
	if _, err := svc.SaveBigFilePart(ctx, 10, 400, 1, 2, part); err != nil {
		t.Fatalf("free part 1 of 2: %v", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 401, 0, 3, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("free declared 3 parts err = %v, want ErrFilePartsInvalid", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 402, 2, UnknownBigFileTotalParts, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("free part index 2 err = %v, want ErrFilePartsInvalid", err)
	}
	if _, err := svc.SaveFilePart(ctx, 10, 403, 2, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("free small-file part index 2 err = %v, want ErrFilePartsInvalid", err)
	}
	premium = true
	if _, err := svc.SaveBigFilePart(ctx, 10, 404, 3, 4, part); err != nil {
		t.Fatalf("premium part 3 of 4: %v", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 405, 0, 5, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("premium declared 5 parts err = %v, want ErrFilePartsInvalid", err)
	}
}

// TestUploadFileLimitDefaultsToCurrentPremiumLimits: without an override the
// service enforces domain.CurrentPremiumLimits -- 256 MB (512 parts) free,
// 1 GB (2048 parts) with Premium by default.
func TestUploadFileLimitDefaultsToCurrentPremiumLimits(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{})
	part := make([]byte, MaxUploadPartBytes)
	if _, err := svc.SaveBigFilePart(ctx, 10, 500, 511, 512, part); err != nil {
		t.Fatalf("free part 511 of 512: %v", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 501, 0, 513, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("free 513 parts err = %v, want ErrFilePartsInvalid", err)
	}
	svc.SetPremiumChecker(fixedPremium(true))
	if _, err := svc.SaveBigFilePart(ctx, 10, 502, 2047, 2048, part); err != nil {
		t.Fatalf("premium part 2047 of 2048: %v", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 503, 0, 2049, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("premium 2049 parts err = %v, want ErrFilePartsInvalid", err)
	}
	limits := domain.DefaultPremiumLimits()
	limits.UploadMaxFileBytes.Default = 3 * MaxUploadPartBytes
	limits.UploadMaxFileBytes.Premium = 3 * MaxUploadPartBytes
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)
	if _, err := svc.SaveBigFilePart(ctx, 10, 504, 3, 4, part); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("configured 3-part limit err = %v, want ErrFilePartsInvalid", err)
	}
}

// TestUploadPartLimitFollowsClientPartSize: clients choose the part size
// (tdesktop: 32-512 KB, at most 4000 parts), so the count ceiling is
// Telegram's 4000/8000 and only the bytes a part implies count against the
// byte limit.
func TestUploadPartLimitFollowsClientPartSize(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{})
	// A 72 MB video from tdesktop: 547 parts of 128 KB, under the 256 MB
	// default. Used to fail with FILE_PARTS_INVALID (547 > 512).
	part128 := make([]byte, 128*1024)
	if _, err := svc.SaveBigFilePart(ctx, 10, 600, 0, 547, part128); err != nil {
		t.Fatalf("tdesktop 128 KB part 0 of 547: %v", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 600, 546, 547, part128[:4096]); err != nil {
		t.Fatalf("tdesktop last part of 547: %v", err)
	}
	// 4000 small parts are fine; 4001 are not without Premium.
	part32 := make([]byte, 32*1024)
	if _, err := svc.SaveBigFilePart(ctx, 10, 601, 0, 4000, part32); err != nil {
		t.Fatalf("free 4000 parts: %v", err)
	}
	if _, err := svc.SaveBigFilePart(ctx, 10, 602, 0, 4001, part32); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("free 4001 parts err = %v, want ErrFilePartsInvalid", err)
	}
	svc.SetPremiumChecker(fixedPremium(true))
	if _, err := svc.SaveBigFilePart(ctx, 10, 603, 0, 4001, part32); err != nil {
		t.Fatalf("premium 4001 parts: %v", err)
	}
	// 2100 parts of 512 KB is over 1 GB even with Premium.
	part512 := make([]byte, MaxUploadPartBytes)
	if _, err := svc.SaveBigFilePart(ctx, 10, 604, 0, 2100, part512); !errors.Is(err, domain.ErrFilePartsInvalid) {
		t.Fatalf("premium 2100 x 512 KB err = %v, want ErrFilePartsInvalid", err)
	}
}

func TestUploadPartBytesMatchesDomain(t *testing.T) {
	if MaxUploadPartBytes != domain.UploadPartBytes || MaxUploadParts != domain.UploadMaxParts {
		t.Fatalf("files %d/%d != domain %d/%d", MaxUploadPartBytes, MaxUploadParts, domain.UploadPartBytes, domain.UploadMaxParts)
	}
}

// TestSmallUploadAcceptedUnderDefaultLimit: an ordinary small upload is far
// below every tier and never touches the Premium check.
func TestSmallUploadAcceptedUnderDefaultLimit(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{})
	svc.SetPremiumChecker(func(context.Context, int64) bool {
		t.Fatal("premium checked for a small upload")
		return false
	})
	file := domain.UploadedFileRef{OwnerUserID: 10, FileID: 302, Parts: 1, Name: "photo.jpg"}
	if _, err := svc.SaveFilePart(ctx, file.OwnerUserID, file.FileID, 0, []byte(strings.Repeat("z", 4096))); err != nil {
		t.Fatalf("SaveFilePart: %v", err)
	}
	if _, err := svc.CreatePhotoFromUpload(ctx, file); err != nil {
		t.Fatalf("CreatePhotoFromUpload: %v", err)
	}
}

type countingUploadPartBackend struct {
	*LocalFS
	getUploadPartCalls    int
	putUploadPartCalls    int
	deleteUploadPartCalls int
}

func (c *countingUploadPartBackend) GetUploadPart(ctx context.Context, objectKey string) ([]byte, error) {
	c.getUploadPartCalls++
	return c.LocalFS.GetUploadPart(ctx, objectKey)
}

func (c *countingUploadPartBackend) PutUploadPart(ctx context.Context, ownerUserID, fileID int64, part int, data []byte) (uploadPartObject, error) {
	c.putUploadPartCalls++
	return c.LocalFS.PutUploadPart(ctx, ownerUserID, fileID, part, data)
}

func (c *countingUploadPartBackend) DeleteUploadPart(ctx context.Context, objectKey string) error {
	c.deleteUploadPartCalls++
	return c.LocalFS.DeleteUploadPart(ctx, objectKey)
}

func newUploadPartTestService(t *testing.T, media *fakeMediaStore, quota domain.UploadPartQuota) (*Service, *LocalFS) {
	t.Helper()
	blobs, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	return NewService(media, blobs, 2,
		WithVideoThumbnailer(nil),
		WithUploadPartQuota(quota),
	), blobs
}

// Android uploads a video while it is still being compressed and sends
// file_total_parts=-1 until the final part; the real count arrives in
// inputFileBig.parts at send time.
func TestSaveBigFilePartAcceptsUnknownTotalParts(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{})

	parts := []string{"ab", "cd", "e"}
	for i, part := range parts {
		total := UnknownBigFileTotalParts
		if i == len(parts)-1 {
			total = len(parts)
		}
		if _, err := svc.SaveBigFilePart(ctx, 10, 400, i, total, []byte(part)); err != nil {
			t.Fatalf("save part %d with total %d: %v", i, total, err)
		}
	}
	data, err := svc.assembleUpload(ctx, 10, 400, len(parts))
	if err != nil {
		t.Fatalf("assemble upload: %v", err)
	}
	if string(data) != "abcde" {
		t.Fatalf("assembled data = %q", data)
	}
}

func TestSaveBigFilePartRejectsInvalidTotalParts(t *testing.T) {
	ctx := context.Background()
	media := newFakeMediaStore()
	svc, _ := newUploadPartTestService(t, media, domain.UploadPartQuota{})

	for _, total := range []int{0, -2, MaxUploadParts + 1} {
		if _, err := svc.SaveBigFilePart(ctx, 10, 401, 0, total, []byte("x")); !errors.Is(err, domain.ErrFilePartsInvalid) {
			t.Fatalf("total %d: err = %v, want ErrFilePartsInvalid", total, err)
		}
	}
}
