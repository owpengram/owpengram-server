package files

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

const (
	// cloudFilesManifestName lists the posts of the cloud files channel; the
	// files it names are relative to the same directory.
	cloudFilesManifestName = "posts.json"
	cloudFilesMaxPosts     = 1024
	cloudFilesMaxFileSize  = int64(64 << 20)
	cloudFilesMaxTextSize  = 64 << 10
	// cloudFilesDate is the fixed date of every post and document, so a
	// re-run of the seed writes byte-identical document rows.
	cloudFilesDate = 1765843200
	// cloudFilesDefaultMime is what Telegram's own channel carries for the
	// emoji set and dictionary zips.
	cloudFilesDefaultMime = "application/zip"
)

// CloudFilesSeedStats reports the startup import of the cloud files channel.
type CloudFilesSeedStats struct {
	Posts   int  // posts the channel serves
	Files   int  // of them, posts carrying a document
	Blobs   int  // file blobs written during this run
	Missing int  // posts left out: file missing, unreadable or invalid
	Skipped bool // no seed directory or no posts.json: the channel is off
}

type cloudFilesSeedJSON struct {
	Posts []cloudFilesPostJSON `json:"posts"`
}

type cloudFilesPostJSON struct {
	ID       int    `json:"id"`
	Text     string `json:"text,omitempty"`
	File     string `json:"file,omitempty"`
	FileName string `json:"file_name,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

// SeedCloudFiles imports the posts of the cloud files channel
// (domain.CloudFilesChannelID, @tdhbcfiles) from root/posts.json: text posts
// as they are, file posts as ordinary documents whose bytes upload.getFile
// serves. A post whose file is missing or invalid is left out with a warning,
// so the client just finds no message at that id; a missing root or manifest
// turns the channel off. An error is returned only for a broken manifest or a
// storage failure, and callers treat it as non-fatal.
//
// Document ids derive from the post id and the file's SHA-256, so an
// unchanged file maps to the same document and blob on every start and a
// changed file to a new one; nothing is rewritten while the bytes are equal.
func (s *Service) SeedCloudFiles(ctx context.Context, root string) (CloudFilesSeedStats, error) {
	var stats CloudFilesSeedStats
	s.setCloudFilesPosts(nil)
	if root == "" {
		stats.Skipped = true
		return stats, nil
	}
	raw, err := os.ReadFile(filepath.Join(root, cloudFilesManifestName))
	if err != nil {
		if os.IsNotExist(err) {
			stats.Skipped = true
			return stats, nil
		}
		return stats, fmt.Errorf("read cloud files manifest: %w", err)
	}
	entries, err := parseCloudFilesSeed(raw)
	if err != nil {
		return stats, fmt.Errorf("validate cloud files manifest: %w", err)
	}

	posts := make([]domain.CloudFilesPost, 0, len(entries))
	for _, entry := range entries {
		post := domain.CloudFilesPost{ID: entry.ID, Date: cloudFilesDate, Text: entry.Text}
		if entry.File != "" {
			doc, wrote, err := s.importCloudFile(ctx, root, entry)
			if err != nil {
				if ctx.Err() != nil {
					return stats, ctx.Err()
				}
				stats.Missing++
				s.warnCloudFile(entry, err)
				continue
			}
			if wrote {
				stats.Blobs++
			}
			post.Document = &doc
			stats.Files++
		}
		posts = append(posts, post)
	}
	stats.Posts = len(posts)
	s.setCloudFilesPosts(posts)
	return stats, nil
}

// CloudFilesPosts returns a copy of the cloud files channel's posts, ordered by
// id; found is false when the channel has no posts (not seeded).
func (s *Service) CloudFilesPosts(_ context.Context) ([]domain.CloudFilesPost, bool) {
	s.cloudFilesMu.RLock()
	defer s.cloudFilesMu.RUnlock()
	if len(s.cloudFiles) == 0 {
		return nil, false
	}
	return copyCloudFilesPosts(s.cloudFiles), true
}

func (s *Service) setCloudFilesPosts(posts []domain.CloudFilesPost) {
	s.cloudFilesMu.Lock()
	defer s.cloudFilesMu.Unlock()
	s.cloudFiles = copyCloudFilesPosts(posts)
}

func copyCloudFilesPosts(posts []domain.CloudFilesPost) []domain.CloudFilesPost {
	if len(posts) == 0 {
		return nil
	}
	out := append([]domain.CloudFilesPost(nil), posts...)
	for i := range out {
		if out[i].Document != nil {
			doc := copyDocuments([]domain.Document{*out[i].Document})[0]
			out[i].Document = &doc
		}
	}
	return out
}

func (s *Service) warnCloudFile(entry cloudFilesPostJSON, err error) {
	if s.log == nil {
		return
	}
	s.log.Warn("cloud files seed: post left out",
		zap.Int("post_id", entry.ID),
		zap.String("file", entry.File),
		zap.Error(err),
	)
}

func parseCloudFilesSeed(raw []byte) ([]cloudFilesPostJSON, error) {
	var parsed cloudFilesSeedJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse %s: %w", cloudFilesManifestName, err)
	}
	if len(parsed.Posts) > cloudFilesMaxPosts {
		return nil, fmt.Errorf("%d posts exceed the limit of %d", len(parsed.Posts), cloudFilesMaxPosts)
	}
	seen := make(map[int]struct{}, len(parsed.Posts))
	out := make([]cloudFilesPostJSON, 0, len(parsed.Posts))
	for i, post := range parsed.Posts {
		if post.ID <= 0 || post.ID > domain.MaxMessageBoxID {
			return nil, fmt.Errorf("posts[%d].id %d is not a valid message id", i, post.ID)
		}
		if _, dup := seen[post.ID]; dup {
			return nil, fmt.Errorf("duplicate post id %d", post.ID)
		}
		seen[post.ID] = struct{}{}
		hasText, hasFile := post.Text != "", post.File != ""
		if hasText == hasFile {
			return nil, fmt.Errorf("post %d must have exactly one of text and file", post.ID)
		}
		if hasText && (len(post.Text) > cloudFilesMaxTextSize || !utf8.ValidString(post.Text)) {
			return nil, fmt.Errorf("post %d text is not UTF-8 of at most %d bytes", post.ID, cloudFilesMaxTextSize)
		}
		if hasFile {
			if !cloudFilesRelativePathOK(post.File) {
				return nil, fmt.Errorf("post %d file %q must be a relative path inside the seed directory", post.ID, post.File)
			}
			if post.FileName == "" {
				post.FileName = filepath.Base(filepath.FromSlash(post.File))
			}
			if strings.ContainsAny(post.FileName, `/\`) || len(post.FileName) > 255 {
				return nil, fmt.Errorf("post %d file_name %q is not a plain file name", post.ID, post.FileName)
			}
			if post.MimeType == "" {
				post.MimeType = cloudFilesDefaultMime
			}
		} else if post.FileName != "" || post.MimeType != "" {
			return nil, fmt.Errorf("post %d has file_name/mime_type without a file", post.ID)
		}
		out = append(out, post)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func cloudFilesRelativePathOK(path string) bool {
	if path == "" || filepath.IsAbs(path) || strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`) || filepath.VolumeName(path) != "" {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

// importCloudFile stores one file post's document and blob, returning the
// document and whether a blob was written.
func (s *Service) importCloudFile(ctx context.Context, root string, entry cloudFilesPostJSON) (domain.Document, bool, error) {
	path := filepath.Join(root, filepath.FromSlash(entry.File))
	info, err := regularFileInfo(path)
	if err != nil {
		return domain.Document{}, false, err
	}
	if info.Size() <= 0 || info.Size() > cloudFilesMaxFileSize {
		return domain.Document{}, false, fmt.Errorf("size %d is outside 1..%d", info.Size(), cloudFilesMaxFileSize)
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return domain.Document{}, false, err
	}
	id, accessHash, fileReference := cloudFilesDocumentIdentity(entry.ID, sum)
	doc := domain.Document{
		ID:            id,
		AccessHash:    accessHash,
		FileReference: fileReference,
		Date:          cloudFilesDate,
		MimeType:      entry.MimeType,
		Size:          info.Size(),
		DCID:          s.dc,
		Attributes: []domain.DocumentAttribute{{
			Kind:     domain.DocAttrFilename,
			FileName: entry.FileName,
		}},
	}
	existing, found, err := s.media.GetDocument(ctx, id)
	if err != nil {
		return domain.Document{}, false, fmt.Errorf("read document %d: %w", id, err)
	}
	if found && existing.AccessHash != accessHash {
		return domain.Document{}, false, fmt.Errorf("document id %d is taken by another document", id)
	}
	wrote, err := s.putPremiumPromoBlob(ctx, fmt.Sprintf("doc:%d", id), path, doc.MimeType, doc.Size, false)
	if err != nil {
		return domain.Document{}, false, fmt.Errorf("import blob: %w", err)
	}
	if !found || !premiumPromoDocumentEqual(existing, doc) {
		if err := s.media.PutDocument(ctx, doc); err != nil {
			return domain.Document{}, false, fmt.Errorf("store document %d: %w", id, err)
		}
	}
	return doc, wrote, nil
}

func fileSHA256(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// cloudFilesDocumentIdentity derives a stable document id, access hash and
// file reference from the post id and the file content.
func cloudFilesDocumentIdentity(postID int, contentSHA256 []byte) (int64, int64, []byte) {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "owpengram-cloud-files\x00%d\x00", postID)
	_, _ = h.Write(contentSHA256)
	sum := h.Sum(nil)
	id := int64(binary.BigEndian.Uint64(sum[0:8]) & math.MaxInt64)
	if id == 0 {
		id = 1
	}
	accessHash := int64(binary.BigEndian.Uint64(sum[8:16]))
	if accessHash == 0 {
		accessHash = 1
	}
	return id, accessHash, append([]byte(nil), sum[16:24]...)
}
