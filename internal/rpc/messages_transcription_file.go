package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"

	"telesrv/internal/domain"
	"telesrv/internal/seed/speechmodels"
)

// maxTranscriptionFileBytes bounds messages.transcribeAudioFile uploads; it
// matches the ASR job's own document limit.
const maxTranscriptionFileBytes = 25 << 20

// registerTranscriptionExtras registers the upload-based transcription, the
// language list (ported from gramsrv internal/rpc/widgets.go), the on-device
// speech model list and transcription ratings.
func (r *Router) registerTranscriptionExtras(d *tlprofile.Dispatcher) {
	registerRPC[*tg.MessagesGetTranscriptionModelsRequest](d, tlprofile.SemanticMethodMessagesGetTranscriptionModels, func(ctx context.Context, req *tg.MessagesGetTranscriptionModelsRequest) (any, error) {
		return r.onMessagesGetTranscriptionModels(ctx, req)
	})
	registerRPC[*tg.MessagesRateTranscribedAudioRequest](d, tlprofile.SemanticMethodMessagesRateTranscribedAudio, func(ctx context.Context, req *tg.MessagesRateTranscribedAudioRequest) (any, error) {
		return r.onMessagesRateTranscribedAudio(ctx, req)
	})
	registerRPC[*tg.MessagesGetTranscriptionLangsRequest](d, tlprofile.SemanticMethodMessagesGetTranscriptionLangs, func(ctx context.Context, req *tg.MessagesGetTranscriptionLangsRequest) (any, error) {
		return r.onMessagesGetTranscriptionLangs(ctx, req)
	})
	registerRPC[*tg.MessagesTranscribeAudioFileRequest](d, tlprofile.SemanticMethodMessagesTranscribeAudioFile, func(ctx context.Context, req *tg.MessagesTranscribeAudioFileRequest) (any, error) {
		return r.onMessagesTranscribeAudioFile(ctx, req)
	})
}

// onMessagesGetTranscriptionLangs: the ASR backend has no fixed language list;
// an empty vector tells the client to use plain message transcription.
func (r *Router) onMessagesGetTranscriptionLangs(ctx context.Context, _ *tg.MessagesGetTranscriptionLangsRequest) ([]string, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	return []string{}, nil
}

// onMessagesGetTranscriptionModels (Layer 234+) lists the on-device speech
// models (tinylid, Silero VAD, tinypar and the tinyasr packs) the clients
// download for dictation and local transcription: internal/seed/speechmodels,
// downloaded and stored by files.Service.SeedSpeechModels. For every line it
// answers the newest stored record the client's library (req.Version) reads.
// It never fails: no files service, nothing stored yet, a lookup error or no
// pack for this version all answer an empty vector, which makes the clients
// hide on-device speech and ask again later (iOS hourly, Android hourly while
// empty); voice messages then go to messages.transcribeAudio.
func (r *Router) onMessagesGetTranscriptionModels(ctx context.Context, req *tg.MessagesGetTranscriptionModelsRequest) ([]tg.TranscriptionModel, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	empty := []tg.TranscriptionModel{}
	if r.deps.Files == nil || req == nil || req.Version <= 0 {
		return empty, nil
	}
	ids := make([]int64, 0, len(speechmodels.Records))
	for _, rec := range speechmodels.Records {
		if rec.MinVersion <= req.Version {
			ids = append(ids, rec.DocumentID)
		}
	}
	if len(ids) == 0 {
		return empty, nil
	}
	docs, err := r.deps.Files.GetDocuments(ctx, ids)
	if err != nil {
		return empty, nil
	}
	stored := make(map[int64]domain.Document, len(docs))
	for _, d := range docs {
		stored[d.ID] = d
	}
	records := speechmodels.ForVersion(req.Version, func(rec speechmodels.Record) bool {
		d, ok := stored[rec.DocumentID]
		return ok && d.Size == rec.Size && d.DCID > 0
	})
	out := make([]tg.TranscriptionModel, 0, len(records))
	for _, rec := range records {
		out = append(out, tg.TranscriptionModel{
			Document:  tgDocument(stored[rec.DocumentID]),
			Languages: append([]string(nil), rec.Languages...),
			Version:   rec.MinVersion,
		})
	}
	return out, nil
}

// onMessagesRateTranscribedAudio accepts the client's "good/bad
// transcription" vote. Nothing trains on it, so it is acknowledged only.
func (r *Router) onMessagesRateTranscribedAudio(ctx context.Context, _ *tg.MessagesRateTranscribedAudioRequest) (bool, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return false, internalErr()
	}
	return true, nil
}

func (r *Router) onMessagesTranscribeAudioFile(ctx context.Context, req *tg.MessagesTranscribeAudioFileRequest) (*tg.MessagesTranscribedAudio, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if r.deps.Transcriptions == nil || r.deps.Files == nil {
		return nil, tgerr400("TRANSCRIPTION_FAILED")
	}
	ref, ok := uploadedFileRef(userID, req.File)
	if !ok {
		return nil, tgerr400("TRANSCRIPTION_FAILED")
	}
	// Each upload is a new document, so every non-premium call spends a
	// trial use; the check runs before the document is created.
	trial, err := r.checkTranscribeTrial(ctx, userID, domain.Document{}, false)
	if err != nil {
		return nil, err
	}
	// Reject an oversized upload before a permanent document is created.
	size, err := r.deps.Files.UploadedFileSize(ctx, ref)
	if err != nil || size <= 0 || size > maxTranscriptionFileBytes {
		return nil, tgerr400("TRANSCRIPTION_FAILED")
	}
	document, err := r.deps.Files.CreateDocumentFromUpload(ctx, ref, domain.DocumentSpec{
		MimeType:   "audio/ogg",
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: ref.Name}},
	})
	if err != nil {
		return nil, tgerr400("TRANSCRIPTION_FAILED")
	}
	res, err := r.deps.Transcriptions.TranscribeFile(ctx, userID, document)
	if err != nil {
		return nil, transcriptionErr(err)
	}
	out := &tg.MessagesTranscribedAudio{
		Pending:         res.Pending,
		TranscriptionID: res.TranscriptionID,
		Text:            res.Text,
	}
	if trial != nil {
		trial.documentID = document.ID
	}
	if err := trial.spend(ctx, r, out); err != nil {
		return nil, err
	}
	return out, nil
}
