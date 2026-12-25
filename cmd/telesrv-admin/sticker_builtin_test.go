package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/admin"
)

// The admin API answers 409 when a command would change a built-in sticker
// set or the system pack; the panel API passes that 409 on (with the reason)
// instead of dressing it up as a 502 gateway failure. Other failures stay 502.
func TestStickerSetActionsPassBuiltInConflictThrough(t *testing.T) {
	const refusal = "this is a built-in system set (animated emoji, dice, status pack, frozen-account mark, ...): the server needs it as it is, so it can't be archived, edited, reordered or deleted"
	handlers := []struct {
		name     string
		upstream string
		body     string
		call     func(*server, http.ResponseWriter, *http.Request)
	}{
		{"archive", "/v1/stickers/set-archived", `{"reason":"x","confirm":true,"set_id":"1666345467034827165","archived":true}`, (*server).handleSetStickerSetArchivedAPI},
		{"order", "/v1/stickers/set-sort-order", `{"reason":"x","confirm":true,"set_id":"1666345467034827165","sort_order":1}`, (*server).handleSetStickerSetSortOrderAPI},
		{"rename", "/v1/stickers/rename", `{"reason":"x","confirm":true,"set_id":"1666345467034827165","title":"New"}`, (*server).handleRenameStickerSetAPI},
		{"delete", "/v1/stickers/delete", `{"reason":"x","confirm":true,"set_id":"1666345467034827165"}`, (*server).handleDeleteStickerSetAPI},
		{"remove sticker", "/v1/stickers/remove", `{"reason":"x","confirm":true,"set_id":"1666345467034827165","document_id":"5"}`, (*server).handleRemoveStickerFromSetAPI},
		{"remove pack", "/v1/sticker-packs/remove", `{"reason":"x","confirm":true,"pack_id":"owpengram-system"}`, (*server).handleRemoveStickerPackAPI},
	}
	for _, h := range handlers {
		for _, tc := range []struct {
			upstreamStatus int
			want           int
		}{{http.StatusConflict, http.StatusConflict}, {http.StatusBadRequest, http.StatusBadGateway}} {
			upstream := &verificationUpstream{status: tc.upstreamStatus, body: admin.CommandResult{CommandID: "c1", Status: "failed", Message: "command failed", Error: refusal}}
			api := httptest.NewServer(upstream.handler(t))
			srv := &server{cfg: uiConfig{AdminAPIURL: api.URL, AdminAPIToken: "api-secret"}}
			req := requestWithActor(httptest.NewRequest(http.MethodPost, "/api/actions/x", strings.NewReader(h.body)), "operator")
			rec := httptest.NewRecorder()
			h.call(srv, rec, req)
			api.Close()
			if upstream.path != h.upstream {
				t.Errorf("%s: upstream path = %q, want %q", h.name, upstream.path, h.upstream)
			}
			if rec.Code != tc.want {
				t.Errorf("%s: upstream %d -> status %d, want %d (body %s)", h.name, tc.upstreamStatus, rec.Code, tc.want, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "built-in system set") {
				t.Errorf("%s: the reason is lost: %s", h.name, rec.Body.String())
			}
		}
	}
}

// Adding a sticker goes up as multipart; its 409 is passed on the same way.
func TestAddStickerToSetPassesBuiltInConflictThrough(t *testing.T) {
	for _, tc := range []struct {
		upstreamStatus int
		want           int
	}{{http.StatusConflict, http.StatusConflict}, {http.StatusBadRequest, http.StatusBadGateway}} {
		upstream := &verificationUpstream{status: tc.upstreamStatus, body: admin.CommandResult{CommandID: "c1", Status: "failed", Error: "built-in system set"}}
		api := httptest.NewServer(upstream.handler(t))
		srv := &server{cfg: uiConfig{AdminAPIURL: api.URL, AdminAPIToken: "api-secret"}}
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		if err := mw.WriteField("metadata", `{"reason":"x","confirm":true,"set_id":"1666345467034827165","emoji":"x"}`); err != nil {
			t.Fatal(err)
		}
		part, err := mw.CreateFormFile("file", "a.webp")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("RIFF0000WEBP"))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/actions/add-sticker-to-set", &form)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		srv.handleAddStickerToSetAPI(rec, requestWithActor(req, "operator"))
		api.Close()
		if upstream.path != "/v1/stickers/add" || rec.Code != tc.want {
			t.Errorf("upstream %d: path=%q status=%d, want %d (body %s)", tc.upstreamStatus, upstream.path, rec.Code, tc.want, rec.Body.String())
		}
	}
}
