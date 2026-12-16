package rpc

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
	"telesrv/internal/seed/speechmodels"
)

// dispatchExact runs one authenticated RPC through the exact-profile
// dispatcher and returns the encoded result as the client receives it.
func dispatchExact(t *testing.T, r *Router, profile tlprofile.Profile, request bin.Object) ([]byte, string) {
	t.Helper()
	body := encodeExactLayerRPC(t, profile, request)
	admitted, err := r.AdmitLayer(profile, &body, tlprofile.Limits{})
	if err != nil {
		t.Fatalf("profile %d admit %T: %v", profile, request, err)
	}
	result, method, err := r.DispatchAdmitted(WithUserID(context.Background(), 1001), [8]byte{1}, 1, 1, 1, admitted)
	if err != nil {
		t.Fatalf("profile %d dispatch %s: %v", profile, method, err)
	}
	var wire bin.Buffer
	if err := result.Encode(&wire); err != nil {
		t.Fatalf("profile %d encode %s result: %v", profile, method, err)
	}
	return wire.Copy(), method
}

// messages.getTranscriptionModels (Layer 234+) is served on every profile
// that defines it with an empty Vector<TranscriptionModel>: iOS 13.5 retried
// the old NOT_IMPLEMENTED twice a second, while an empty list makes it wait an
// hour. Older profiles do not know the method at all.
func TestGetTranscriptionModelsAnswersEmptyVectorPerLayer(t *testing.T) {
	r := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	if !r.dispatcher.Has(tlprofile.SemanticMethodMessagesGetTranscriptionModels) {
		t.Fatal("messages.getTranscriptionModels is not registered")
	}
	emptyVector := []byte{0x15, 0xc4, 0xb5, 0x1c, 0, 0, 0, 0}
	for _, profile := range []tlprofile.Profile{tlprofile.Profile234, tlprofile.Profile235, tlprofile.Profile236, tlprofile.ProfileCanonical} {
		t.Run(fmt.Sprintf("layer_%d", profile), func(t *testing.T) {
			wire, method := dispatchExact(t, r, profile, &tg.MessagesGetTranscriptionModelsRequest{Version: 7})
			if method != "messages.getTranscriptionModels" || !bytes.Equal(wire, emptyVector) {
				t.Fatalf("method %q result % x, want empty vector % x", method, wire, emptyVector)
			}
		})
	}
	// The handler itself answers a typed empty slice (the generated result
	// encoder rejects anything else).
	models, err := r.onMessagesGetTranscriptionModels(WithUserID(context.Background(), 1), &tg.MessagesGetTranscriptionModelsRequest{})
	if err != nil || models == nil || len(models) != 0 {
		t.Fatalf("models = %#v, %v", models, err)
	}
}

// messages.rateTranscribedAudio exists on every supported layer and is
// acknowledged with boolTrue.
func TestRateTranscribedAudioAcknowledgedPerLayer(t *testing.T) {
	r := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	boolTrue := []byte{0xb5, 0x75, 0x72, 0x99}
	for _, profile := range []tlprofile.Profile{tlprofile.Profile225, tlprofile.Profile233, tlprofile.Profile236, tlprofile.ProfileCanonical} {
		wire, method := dispatchExact(t, r, profile, &tg.MessagesRateTranscribedAudioRequest{
			Peer: &tg.InputPeerSelf{}, MsgID: 1, TranscriptionID: 2, Good: true,
		})
		if method != "messages.rateTranscribedAudio" || !bytes.Equal(wire, boolTrue) {
			t.Fatalf("profile %d method %q result % x", profile, method, wire)
		}
	}
}

// The new and changed transcription results encode on the oldest supported
// and the newest profile: messages.transcribedAudio (pending, final, and the
// empty final of a failed job) and updateTranscribedAudio(File).
func TestTranscriptionResultsEncodeOldestAndNewestLayer(t *testing.T) {
	objects := map[string]func() bin.Object{
		"messages.transcribedAudio pending": func() bin.Object {
			return &tg.MessagesTranscribedAudio{Pending: true, TranscriptionID: 7}
		},
		"messages.transcribedAudio final": func() bin.Object {
			return &tg.MessagesTranscribedAudio{TranscriptionID: 7, Text: "Привіт, як справи?"}
		},
		"messages.transcribedAudio empty final": func() bin.Object {
			return &tg.MessagesTranscribedAudio{TranscriptionID: 7}
		},
		"updates(updateTranscribedAudio)": func() bin.Object {
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateTranscribedAudio{
				Peer: &tg.PeerUser{UserID: 2}, MsgID: 3, TranscriptionID: 7, Text: "",
			}}, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: 1}
		},
	}
	for _, profile := range []tlprofile.Profile{tlprofile.Profile225, tlprofile.ProfileCanonical} {
		for name, build := range objects {
			var buf bin.Buffer
			if err := tlprofile.EncodeObject(profile, build(), &buf); err != nil {
				t.Fatalf("profile %d %s encode: %v", profile, name, err)
			}
			if _, err := tlprofile.DecodeObject(profile, &buf, tlprofile.Limits{}); err != nil {
				t.Fatalf("profile %d %s decode: %v", profile, name, err)
			}
		}
	}
	// updateTranscribedAudioFile is Layer 233+.
	for _, profile := range []tlprofile.Profile{tlprofile.Profile233, tlprofile.ProfileCanonical} {
		var buf bin.Buffer
		obj := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateTranscribedAudioFile{TranscriptionID: 7}}, Users: []tg.UserClass{}, Chats: []tg.ChatClass{}, Date: 1}
		if err := tlprofile.EncodeObject(profile, obj, &buf); err != nil {
			t.Fatalf("profile %d updateTranscribedAudioFile encode: %v", profile, err)
		}
	}
}

// Round videos are transcribed like voice notes; other documents are not.
func TestTranscribeAudioAcceptsRoundVideo(t *testing.T) {
	round := domain.Message{
		ID:   7,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 1002},
		Media: &domain.MessageMedia{
			Kind: domain.MessageMediaKindDocument, Video: true, Round: true,
			Document: &domain.Document{ID: 556, MimeType: "video/mp4"},
		},
	}
	stub := &stubTranscriptions{res: domain.TranscriptionResult{TranscriptionID: 9, Text: "round"}}
	r := newTranscriptionTestRouter(t, &captureMessages{list: domain.MessageList{Messages: []domain.Message{round}}}, stub)
	got, err := r.onMessagesTranscribeAudio(WithUserID(context.Background(), 1001), &tg.MessagesTranscribeAudioRequest{
		Peer: &tg.InputPeerUser{UserID: 1002}, MsgID: 7,
	})
	if err != nil {
		t.Fatalf("round transcribe: %v", err)
	}
	if res := got.(*tg.MessagesTranscribedAudio); res.Text != "round" || stub.docID != 556 {
		t.Fatalf("res = %+v doc %d", res, stub.docID)
	}
}

// A message over the duration limit is answered MSG_VOICE_TOO_LONG, which the
// clients show as "too long" rather than a generic failure.
func TestTranscribeAudioTooLongMapsToOfficialError(t *testing.T) {
	stub := &stubTranscriptions{err: domain.ErrVoiceTooLong}
	r := newTranscriptionTestRouter(t, &captureMessages{list: domain.MessageList{
		Messages: []domain.Message{transcriptionVoiceMessage()},
	}}, stub)
	_, err := r.onMessagesTranscribeAudio(WithUserID(context.Background(), 1001), &tg.MessagesTranscribeAudioRequest{
		Peer: &tg.InputPeerUser{UserID: 1002}, MsgID: 7,
	})
	if !tgerr.Is(err, "MSG_VOICE_TOO_LONG") {
		t.Fatalf("err = %v, want MSG_VOICE_TOO_LONG", err)
	}
}

// speechModelFiles stores a document for every manifest record keep accepts.
func speechModelFiles(keep func(speechmodels.Record) bool) *fakeFiles {
	docs := map[int64]domain.Document{}
	for _, rec := range speechmodels.Records {
		if keep != nil && !keep(rec) {
			continue
		}
		docs[rec.DocumentID] = domain.Document{
			ID:         rec.DocumentID,
			AccessHash: rec.AccessHash,
			MimeType:   speechmodels.MimeType,
			Size:       rec.Size,
			DCID:       2,
			Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: rec.FileName}},
		}
	}
	return &fakeFiles{docs: docs}
}

// With the models stored, each client version gets one record per line, the
// newest its library reads: iOS and desktop (6) 14, Android (9) 41.
func TestGetTranscriptionModelsListsStoredModelsPerVersion(t *testing.T) {
	r := New(Config{}, Deps{Files: speechModelFiles(nil)}, zaptest.NewLogger(t), clock.System)
	ctx := WithUserID(context.Background(), 1001)
	want := map[int]int{1: 0, 2: 0, 3: 7, 6: 14, 7: 14, 8: 15, 9: 41, 10: 41}
	for version, n := range want {
		models, err := r.onMessagesGetTranscriptionModels(ctx, &tg.MessagesGetTranscriptionModelsRequest{Version: version})
		if err != nil || models == nil {
			t.Fatalf("version %d: models=%v err=%v", version, models, err)
		}
		if len(models) != n {
			t.Fatalf("version %d: %d records, want %d", version, len(models), n)
		}
		for _, m := range models {
			if m.Version > version {
				t.Fatalf("version %d got a record of version %d", version, m.Version)
			}
		}
	}

	models, _ := r.onMessagesGetTranscriptionModels(ctx, &tg.MessagesGetTranscriptionModelsRequest{Version: 6})
	byName := map[string]tg.TranscriptionModel{}
	for _, m := range models {
		doc := m.Document.(*tg.Document)
		var name string
		for _, a := range doc.Attributes {
			if fn, ok := a.(*tg.DocumentAttributeFilename); ok {
				name = fn.FileName
			}
		}
		if doc.MimeType != "application/gzip" || doc.DCID != 2 || doc.Size <= 0 || name == "" {
			t.Fatalf("document = %+v", doc)
		}
		byName[name] = m
	}
	if m := byName["ar.tzf.gz"]; m.Version != 4 {
		t.Fatalf("version 6 gets Arabic v%d, want the TZF4 file (4)", m.Version)
	}
	if m := byName["silero_vad.onnx.gz"]; m.Version != 1 || m.Languages[0] != "silero-vad" {
		t.Fatalf("version 6 VAD = %+v, want Silero v5 (1)", m)
	}
	if _, ok := byName["tinypar.tpar.gz"]; ok {
		t.Fatalf("tinypar listed for version 6 (iOS would take it for a pack)")
	}
	if got := byName["en-ru-uk.tzf.gz"].Languages; len(got) != 3 || got[0] != "en" || got[2] != "uk" {
		t.Fatalf("en-ru-uk languages = %v", got)
	}

	// On the wire, for the Layer 236 profile Android and iOS speak.
	wire, method := dispatchExact(t, r, tlprofile.Profile236, &tg.MessagesGetTranscriptionModelsRequest{Version: 9})
	if method != "messages.getTranscriptionModels" {
		t.Fatalf("method = %q", method)
	}
	var decoded tg.TranscriptionModelVector
	if err := decoded.Decode(&bin.Buffer{Buf: wire}); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(decoded.Elems) != 41 {
		t.Fatalf("wire records = %d, want 41", len(decoded.Elems))
	}
}

// Only stored documents are listed; a line whose newest file is not stored
// yet serves the older one, and the method never fails.
func TestGetTranscriptionModelsPartialOrUnavailable(t *testing.T) {
	ctx := WithUserID(context.Background(), 1001)
	newer := "890dcd172bbcb04db72b5539b44c519a920670a4"
	r := New(Config{}, Deps{Files: speechModelFiles(func(rec speechmodels.Record) bool { return rec.Commit != newer })}, zaptest.NewLogger(t), clock.System)
	models, err := r.onMessagesGetTranscriptionModels(ctx, &tg.MessagesGetTranscriptionModelsRequest{Version: 9})
	if err != nil || len(models) != 41 {
		t.Fatalf("models = %d err=%v, want 41", len(models), err)
	}
	for _, m := range models {
		if m.Version == 7 {
			t.Fatalf("listed a version-7 record whose document is not stored: %v", m.Languages)
		}
	}

	wrongSize := speechModelFiles(nil)
	for id, d := range wrongSize.docs {
		d.Size++
		wrongSize.docs[id] = d
	}
	cases := map[string]Deps{
		"no files service":     {},
		"nothing stored":       {Files: &fakeFiles{docs: map[int64]domain.Document{}}},
		"only tinylid and vad": {Files: speechModelFiles(func(rec speechmodels.Record) bool { return !rec.IsPack() })},
		"wrong sizes":          {Files: wrongSize},
		"lookup error":         {Files: failingDocumentFiles{speechModelFiles(nil)}},
	}
	for name, deps := range cases {
		r := New(Config{}, deps, zaptest.NewLogger(t), clock.System)
		models, err := r.onMessagesGetTranscriptionModels(ctx, &tg.MessagesGetTranscriptionModelsRequest{Version: 9})
		if err != nil || models == nil || len(models) != 0 {
			t.Fatalf("%s: models=%#v err=%v, want an empty vector", name, models, err)
		}
	}
}

type failingDocumentFiles struct{ *fakeFiles }

func (failingDocumentFiles) GetDocuments(context.Context, []int64) ([]domain.Document, error) {
	return nil, fmt.Errorf("database unavailable")
}
