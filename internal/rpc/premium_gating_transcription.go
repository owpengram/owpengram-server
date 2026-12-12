package rpc

import (
	"context"
	"math"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Voice-to-text is a Premium feature with a weekly trial for everybody else,
// as on Telegram:
//   - Premium accounts (and the system accounts) transcribe without limit;
//   - other accounts get transcribe_audio_trial_weekly_number transcriptions
//     per rolling week, each of a message no longer than
//     transcribe_audio_trial_duration_max seconds (MSG_VOICE_TOO_LONG);
//     asking again for a message already counted in the window is free;
//   - an exhausted trial answers FLOOD_WAIT_<seconds until a use comes back>:
//     DrKLO (TranscribeButton) and iOS (Transcription.swift,
//     AudioFileTranscription.swift) turn exactly that error into the trial
//     cooldown and the Premium offer; TDesktop locks the button from
//     trial_remains_num / transcribe_audio_trial_cooldown_until;
//   - every non-premium answer carries trial_remains_num and
//     trial_remains_until_date;
//   - bots get no trial (PREMIUM_ACCOUNT_REQUIRED), and neither does anybody
//     when the trial is disabled (TELESRV_TRANSCRIBE_TRIAL_WEEKLY=0).
// A use is spent only after the transcription was accepted, so a failing ASR
// backend does not eat the trial.

// transcribeTrial is the trial bookkeeping of one non-premium request; nil
// means the requester is not limited.
type transcribeTrial struct {
	userID     int64
	documentID int64
	limit      int
}

// checkTranscribeTrial decides whether userID may transcribe document now.
// durationKnown is false for uploaded files, which carry no duration.
func (r *Router) checkTranscribeTrial(ctx context.Context, userID int64, document domain.Document, durationKnown bool) (*transcribeTrial, error) {
	if domain.IsSystemUserID(userID) || r.deps.Users == nil {
		return nil, nil
	}
	u, err := r.deps.Users.Self(ctx, userID)
	if err != nil {
		return nil, internalErr()
	}
	now := r.clock.Now()
	if u.PremiumActiveAt(now.Unix()) {
		return nil, nil
	}
	limits := r.premiumGatingLimits()
	if u.Bot || limits.TranscribeTrialWeekly <= 0 || r.deps.TranscribeTrials == nil {
		return nil, premiumAccountRequiredErr()
	}
	if durationKnown && transcribeDocumentSeconds(document) > float64(limits.TranscribeTrialDurationMax) {
		return nil, tgerr400("MSG_VOICE_TOO_LONG")
	}
	state, err := r.deps.TranscribeTrials.TranscribeTrialState(ctx, userID, document.ID, int(now.Unix()), limits.TranscribeTrialWeekly)
	if err != nil {
		return nil, internalErr()
	}
	if !state.Allowed {
		wait := state.UntilDate - int(now.Unix())
		return nil, floodWaitErr(wait)
	}
	return &transcribeTrial{userID: userID, documentID: document.ID, limit: limits.TranscribeTrialWeekly}, nil
}

// spend records the use and fills the trial fields of the answer.
func (t *transcribeTrial) spend(ctx context.Context, r *Router, out *tg.MessagesTranscribedAudio) error {
	if t == nil || out == nil {
		return nil
	}
	state, err := r.deps.TranscribeTrials.RecordTranscribeTrial(ctx, t.userID, t.documentID, int(r.clock.Now().Unix()), t.limit)
	if err != nil {
		return internalErr()
	}
	out.SetTrialRemainsNum(state.Remaining)
	if state.UntilDate > 0 {
		out.SetTrialRemainsUntilDate(state.UntilDate)
	}
	return nil
}

// transcribeDocumentSeconds is the voice/round duration from the document
// attributes (0 when absent), measured like the ASR service does.
func transcribeDocumentSeconds(document domain.Document) float64 {
	seconds := 0.0
	for _, attr := range document.Attributes {
		switch attr.Kind {
		case domain.DocAttrAudio:
			seconds = math.Max(seconds, float64(attr.AudioDuration))
		case domain.DocAttrVideo:
			seconds = math.Max(seconds, attr.Duration)
		}
	}
	return seconds
}
