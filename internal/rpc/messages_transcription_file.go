package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"

	"telesrv/internal/domain"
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
// models (tinylid, the VAD and tinyasr packs) the clients download for
// dictation and local transcription. The server hosts none, so the list is
// empty: a successful empty answer is what makes the clients back off (iOS
// asks again hourly, TranscriptionModels.swift) and hide on-device speech;
// voice messages are transcribed by the server (messages.transcribeAudio).
func (r *Router) onMessagesGetTranscriptionModels(ctx context.Context, _ *tg.MessagesGetTranscriptionModelsRequest) ([]tg.TranscriptionModel, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	return []tg.TranscriptionModel{}, nil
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
