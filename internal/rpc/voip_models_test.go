package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
	"telesrv/internal/seed/voipmodel"
)

func voipModelTestDocument() domain.Document {
	return domain.Document{
		ID:         voipmodel.DocumentID,
		AccessHash: voipmodel.DocumentAccessHash,
		MimeType:   voipmodel.MimeType,
		Size:       voipmodel.Size,
		DCID:       2,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: voipmodel.FileName}},
	}
}

// TestMessagesGetVoipModelsReturnsSeededModel checks the shape Telegram Desktop
// needs (calls_instance.cpp applyVoipModel): the first voipModel carries a
// document with a non-zero id, a positive dc_id and exactly kVoipModelSize bytes.
func TestMessagesGetVoipModelsReturnsSeededModel(t *testing.T) {
	files := &fakeFiles{docs: map[int64]domain.Document{voipmodel.DocumentID: voipModelTestDocument()}}
	r := New(Config{}, Deps{Files: files}, zaptest.NewLogger(t), clock.System)

	models, err := r.onMessagesGetVoipModels(context.Background(), 1)
	if err != nil {
		t.Fatalf("getVoipModels: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("models = %d, want 1", len(models))
	}
	if models[0].Version != 1 {
		t.Fatalf("model version = %d, want 1", models[0].Version)
	}
	doc, ok := models[0].Document.(*tg.Document)
	if !ok {
		t.Fatalf("document = %T, want *tg.Document", models[0].Document)
	}
	if doc.ID != voipmodel.DocumentID || doc.AccessHash != voipmodel.DocumentAccessHash {
		t.Fatalf("document id/hash = %d/%d", doc.ID, doc.AccessHash)
	}
	if doc.Size != 1998208 {
		t.Fatalf("document size = %d, want 1998208 (tdesktop kVoipModelSize)", doc.Size)
	}
	if doc.DCID <= 0 {
		t.Fatalf("document dc_id = %d, want > 0", doc.DCID)
	}

	ctx := WithUserID(context.Background(), 1000000001)
	result, method := dispatchExactLayerRPCTest(t, r, ctx, tlprofile.ProfileCanonical, &tg.MessagesGetVoipModelsRequest{Version: 1})
	if method != "messages.getVoipModels" {
		t.Fatalf("dispatched method = %q", method)
	}
	var out bin.Buffer
	if err := result.Encode(&out); err != nil {
		t.Fatalf("encode response: %v", err)
	}
	var decoded tg.VoipModelVector
	if err := decoded.Decode(&out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(decoded.Elems) != 1 {
		t.Fatalf("wire models = %d, want 1", len(decoded.Elems))
	}
	if wire, ok := decoded.Elems[0].Document.(*tg.Document); !ok || wire.Size != voipmodel.Size {
		t.Fatalf("wire document = %#v", decoded.Elems[0].Document)
	}
}

// TestMessagesGetVoipModelsEmptyWhenUnavailable: the method never errors; every
// unavailable case answers an empty vector.
func TestMessagesGetVoipModelsEmptyWhenUnavailable(t *testing.T) {
	wrongSize := voipModelTestDocument()
	wrongSize.Size = 1234
	noDC := voipModelTestDocument()
	noDC.DCID = 0
	cases := []struct {
		name    string
		deps    Deps
		version int
	}{
		{name: "no files service", deps: Deps{}, version: 1},
		{name: "not seeded", deps: Deps{Files: &fakeFiles{docs: map[int64]domain.Document{}}}, version: 1},
		{name: "wrong size", deps: Deps{Files: &fakeFiles{docs: map[int64]domain.Document{voipmodel.DocumentID: wrongSize}}}, version: 1},
		{name: "no dc", deps: Deps{Files: &fakeFiles{docs: map[int64]domain.Document{voipmodel.DocumentID: noDC}}}, version: 1},
		{name: "unknown version", deps: Deps{Files: &fakeFiles{docs: map[int64]domain.Document{voipmodel.DocumentID: voipModelTestDocument()}}}, version: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New(Config{}, tc.deps, zaptest.NewLogger(t), clock.System)
			models, err := r.onMessagesGetVoipModels(context.Background(), tc.version)
			if err != nil {
				t.Fatalf("getVoipModels: %v", err)
			}
			if models == nil || len(models) != 0 {
				t.Fatalf("models = %#v, want empty non-nil vector", models)
			}
		})
	}
}
