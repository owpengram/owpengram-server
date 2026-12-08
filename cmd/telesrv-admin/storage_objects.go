package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/admin"
	"telesrv/internal/domain"
)

// Storage objects: the read-only inventory of content-addressed blob objects
// (one row per distinct backend + object_key, deduplicated across the
// file_blobs rows that share it), and the orphan reclaim for objects that no
// row references. The inventory never offers a preview: object bytes are
// users' private media, which this panel only opens through the audited,
// password-gated private viewer.

const (
	storageObjectDefaultLimit = 50
	storageObjectMaxLimit     = 200
)

// StorageObjectRow is one object in the inventory. MimeType is the uploader's
// stored hint, not a sniffed type.
type StorageObjectRow struct {
	Backend        string
	ObjectKey      string
	SizeBytes      int64 `json:"SizeBytes,string"`
	ReferenceCount int64 `json:"ReferenceCount,string"`
	MimeType       string
	CreatedAt      time.Time
}

// storageObjectOrderClause maps sort/order tokens to a whitelisted ORDER BY,
// so no caller text reaches the SQL. Default: largest first. The object_key
// tiebreak keeps offset pages stable.
func storageObjectOrderClause(sort, order string) (string, bool) {
	var column string
	switch sort {
	case "", "size":
		column = "size"
	case "created":
		column = "created_at"
	case "references":
		column = "reference_count"
	case "key":
		column = "object_key"
	case "type":
		column = "mime_type"
	default:
		return "", false
	}
	var direction string
	switch order {
	case "", "desc":
		direction = "DESC"
	case "asc":
		direction = "ASC"
	default:
		return "", false
	}
	if sort == "key" {
		return column + " " + direction, true
	}
	return column + " " + direction + ", object_key ASC", true
}

func clampStorageObjectPage(offset, limit int) (int, int) {
	if limit <= 0 {
		limit = storageObjectDefaultLimit
	}
	if limit > storageObjectMaxLimit {
		limit = storageObjectMaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return offset, limit
}

// ListStorageObjects pages the inventory. It is offset-paged because the
// operator sorts by size or age, where a keyset cursor has no stable order.
// Filters: backend, a MIME prefix ("image/") and a substring of the key; the
// LIKE metacharacters in both are escaped.
func (s *readStore) ListStorageObjects(ctx context.Context, backend, mimePrefix, query, sort, order string, offset, limit int) ([]StorageObjectRow, bool, error) {
	offset, limit = clampStorageObjectPage(offset, limit)
	orderClause, ok := storageObjectOrderClause(sort, order)
	if !ok {
		return nil, false, fmt.Errorf("unsupported storage sort %q/%q", sort, order)
	}
	statement := fmt.Sprintf(`
WITH objects AS (
    SELECT backend, object_key,
           MAX(size)::bigint AS size,
           COUNT(*)::bigint AS reference_count,
           MIN(mime_type) AS mime_type,
           MIN(created_at) AS created_at
    FROM file_blobs
    WHERE ($1 = '' OR backend = $1)
      AND ($2 = '' OR mime_type LIKE $2 || '%%')
      AND ($3 = '' OR object_key LIKE '%%' || $3 || '%%')
    GROUP BY backend, object_key
)
SELECT backend, object_key, size, reference_count, mime_type, created_at
FROM objects
ORDER BY %s
LIMIT $4 OFFSET $5`, orderClause)
	rows, err := s.pool.Query(ctx, statement, backend, escapeLikePattern(mimePrefix), escapeLikePattern(query), limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("list storage objects: %w", err)
	}
	defer rows.Close()
	out := make([]StorageObjectRow, 0, limit+1)
	for rows.Next() {
		var item StorageObjectRow
		if err := rows.Scan(&item.Backend, &item.ObjectKey, &item.SizeBytes, &item.ReferenceCount, &item.MimeType, &item.CreatedAt); err != nil {
			return nil, false, fmt.Errorf("scan storage object: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate storage objects: %w", err)
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

func (s *server) handleStorageObjectsAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	q := r.URL.Query()
	if _, ok := storageObjectOrderClause(q.Get("sort"), q.Get("order")); !ok {
		writeAPIError(w, http.StatusBadRequest, "unsupported sort")
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, limit = clampStorageObjectPage(offset, limit)
	rows, hasMore, err := s.read.ListStorageObjects(r.Context(),
		strings.TrimSpace(q.Get("backend")), strings.TrimSpace(q.Get("mime")), strings.TrimSpace(q.Get("q")),
		q.Get("sort"), q.Get("order"), offset, limit)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rows":        rows,
		"has_more":    hasMore,
		"next_offset": offset + len(rows),
	})
}

// handleStorageOrphansAPI proxies the read-only orphan scan. It walks the
// whole active backend, so the page runs it on demand, not on load.
func (s *server) handleStorageOrphansAPI(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var report domain.StorageOrphanReport
	if err := s.callAdminAPIGet(r.Context(), fmt.Sprintf("/v1/storage/orphans?limit=%d", limit), &report); err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

type purgeStorageOrphansAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	Limit     int    `json:"limit"`
}

func (s *server) handlePurgeStorageOrphansAPI(w http.ResponseWriter, r *http.Request) {
	var body purgeStorageOrphansAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.PurgeStorageOrphansRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "purge-storage-orphans"),
		Limit:       body.Limit,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/storage/purge-orphans", req)
	if err == nil && body.Confirm {
		s.stats.invalidateStorage()
	}
	writeCommandResultAPI(w, result, err)
}
