package adminapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"telesrv/internal/admin"
	"telesrv/internal/app/stickerpack"
	"telesrv/internal/domain"
)

// A command refused because it would change built-in content (a system /
// system pack / frozen-account mark sticker set, or the system pack) answers
// 409; other command failures keep their 400.
func TestWriteCommandResultBuiltInRefusalIsConflict(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"built-in set", domain.ErrStickerSetSystem, http.StatusConflict},
		{"wrapped built-in set", fmt.Errorf("delete: %w", domain.ErrStickerSetSystem), http.StatusConflict},
		{"system pack removal", stickerpack.ErrSystemPackRemoval, http.StatusConflict},
		{"pack set", domain.ErrStickerSetFromPack, http.StatusBadRequest},
		{"generic invalid set", domain.ErrStickerSetInvalid, http.StatusBadRequest},
		{"other", errors.New("boom"), http.StatusBadRequest},
		{"ok", nil, http.StatusOK},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		writeCommandResult(rec, admin.CommandResult{CommandID: "c", Status: "failed"}, tc.err)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
