package domain

import (
	"errors"
	"fmt"
)

// 文件分片上传与媒体相关业务错误。rpc 层据此映射为对应 rpc_error（见 internal/rpc/errors.go）：
// 文件分片（part invalid/parts invalid/part too big）、上传配额、照片与文档。
var (
	ErrFilePartInvalid     = errors.New("file part invalid")
	ErrFilePartsInvalid    = errors.New("file parts invalid")
	ErrFilePartTooBig      = errors.New("file part too big")
	ErrUploadQuotaExceeded = errors.New("upload quota exceeded")
	// ErrFileTooLarge is returned when a file's total assembled size (sum of
	// all its parts, not any single part) exceeds the uploader's tier of
	// TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT/_PREMIUM. Distinct from
	// ErrFilePartTooBig, which is a single oversized part.
	ErrFileTooLarge    = errors.New("file too large")
	ErrPhotoInvalid    = errors.New("photo invalid")
	ErrDocumentInvalid = errors.New("document invalid")
	// ErrStorageFull is returned when the configured low-space guard rejects a
	// write: local disk free bytes (or, on the s3 backend, the configured
	// total-bytes budget) has fallen below the configured threshold.
	ErrStorageFull = errors.New("storage full")
	// ErrMediaContentBlocked is returned when an uploaded document is refused
	// by the upload content policy (known abuse encryption container, or
	// opaque random-looking bytes with no file signature). It wraps
	// ErrDocumentInvalid so every existing caller maps it to MEDIA_INVALID.
	ErrMediaContentBlocked = fmt.Errorf("%w: content blocked by upload policy", ErrDocumentInvalid)
)
