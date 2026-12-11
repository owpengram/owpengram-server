package transcription

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
)

// A short voice message finishes within SyncWait and is answered with its
// text directly; the request asks whisper for JSON in the configured language.
func TestTranscribeSyncWaitAnswersFinalText(t *testing.T) {
	store := newFakeTranscriptionStore()
	var fields sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		for _, key := range []string{"language", "response_format", "temperature"} {
			fields.Store(key, r.FormValue(key))
		}
		io.WriteString(w, `{"text":" Привіт, як справи?\n [BLANK_AUDIO]\n"}`)
	}))
	t.Cleanup(server.Close)
	svc := NewService(store, &fakeFileSource{data: []byte("ogg"), total: 3},
		Options{URL: server.URL, Timeout: 5 * time.Second, SyncWait: 3 * time.Second}, zaptest.NewLogger(t))

	got, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 7, domain.Document{ID: 21})
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if got.Pending || got.Text != "Привіт, як справи?" || got.TranscriptionID == 0 {
		t.Fatalf("got = %+v, want the final text at once", got)
	}
	for key, want := range map[string]string{"language": "auto", "response_format": "json", "temperature": "0.0"} {
		if v, _ := fields.Load(key); v != want {
			t.Fatalf("field %s = %v, want %q", key, v, want)
		}
	}
}

// A job slower than SyncWait is answered pending; its text then arrives
// through the completion handler and is cached.
func TestTranscribeSyncWaitFallsBackToPending(t *testing.T) {
	store := newFakeTranscriptionStore()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, `{"text":"slow"}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	pushed := make(chan string, 1)
	svc := NewService(store, &fakeFileSource{data: []byte("ogg"), total: 3},
		Options{URL: server.URL, Timeout: 5 * time.Second, SyncWait: 50 * time.Millisecond}, zaptest.NewLogger(t))
	svc.SetCompletionHandler(func(_ context.Context, _ int64, _ domain.Peer, _ int, _ int64, text string) { pushed <- text })

	got, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 7, domain.Document{ID: 22})
	if err != nil || !got.Pending {
		t.Fatalf("got = %+v, %v; want pending", got, err)
	}
	close(release)
	select {
	case text := <-pushed:
		if text != "slow" {
			t.Fatalf("pushed %q", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no completion pushed")
	}
	if row := waitForDone(t, store, 22); row.Text != "slow" {
		t.Fatalf("cached %q", row.Text)
	}
}

// A failed job completes the pending answer with an empty text (the clients
// show "could not transcribe") and a later tap retries it.
func TestTranscribeFailurePushesEmptyText(t *testing.T) {
	store := newFakeTranscriptionStore()
	var hits atomic.Int32
	server := newASRServer(t, http.StatusInternalServerError, "boom", &hits)
	pushed := make(chan string, 1)
	svc := newTestService(store, &fakeFileSource{data: []byte("ogg"), total: 3}, server.URL, 5*time.Second, zaptest.NewLogger(t))
	svc.SetCompletionHandler(func(_ context.Context, _ int64, _ domain.Peer, msgID int, transcriptionID int64, text string) {
		if msgID != 7 || transcriptionID == 0 {
			t.Errorf("push msg=%d id=%d", msgID, transcriptionID)
		}
		pushed <- text
	})
	if _, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 7, domain.Document{ID: 23}); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	select {
	case text := <-pushed:
		if text != "" {
			t.Fatalf("failure pushed %q, want empty", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("failure not pushed")
	}
}

// With SyncWait, a job that fails within it is answered TRANSCRIPTION_FAILED
// (ErrTranscriptionFailed) instead of a pending answer.
func TestTranscribeSyncWaitReportsFailure(t *testing.T) {
	store := newFakeTranscriptionStore()
	var hits atomic.Int32
	server := newASRServer(t, http.StatusInternalServerError, "boom", &hits)
	svc := NewService(store, &fakeFileSource{data: []byte("ogg"), total: 3},
		Options{URL: server.URL, Timeout: 5 * time.Second, SyncWait: 3 * time.Second}, zaptest.NewLogger(t))
	_, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 7, domain.Document{ID: 24})
	if !errors.Is(err, ErrTranscriptionFailed) {
		t.Fatalf("err = %v, want ErrTranscriptionFailed", err)
	}
}

// A message longer than MaxDuration is refused before any ASR work.
func TestTranscribeRejectsTooLongVoice(t *testing.T) {
	store := newFakeTranscriptionStore()
	var hits atomic.Int32
	server := newASRServer(t, http.StatusOK, `{"text":"x"}`, &hits)
	svc := NewService(store, &fakeFileSource{data: []byte("ogg"), total: 3},
		Options{URL: server.URL, Timeout: 5 * time.Second, MaxDuration: time.Minute}, zaptest.NewLogger(t))
	voice := domain.Document{ID: 25, Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAudio, Voice: true, AudioDuration: 61}}}
	if _, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 7, voice); !errors.Is(err, domain.ErrVoiceTooLong) {
		t.Fatalf("voice err = %v, want ErrVoiceTooLong", err)
	}
	round := domain.Document{ID: 26, Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrVideo, RoundMessage: true, Duration: 60.5}}}
	if _, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 8, round); !errors.Is(err, domain.ErrVoiceTooLong) {
		t.Fatalf("round err = %v, want ErrVoiceTooLong", err)
	}
	if _, found, _ := store.GetTranscription(context.Background(), 25); found {
		t.Fatal("a too-long voice created a transcription row")
	}
	ok := domain.Document{ID: 27, Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrAudio, Voice: true, AudioDuration: 60}}}
	if _, err := svc.Transcribe(context.Background(), 1001, domain.Peer{Type: domain.PeerTypeUser, ID: 1002}, 9, ok); err != nil {
		t.Fatalf("60 s voice: %v", err)
	}
	waitForDone(t, store, 27)
	if hits.Load() != 1 {
		t.Fatalf("ASR calls = %d, want 1", hits.Load())
	}
}

// whisper-server reports some failures as {"error": ...}.
func TestTranscribeTreatsASRErrorBodyAsFailure(t *testing.T) {
	store := newFakeTranscriptionStore()
	var hits atomic.Int32
	server := newASRServer(t, http.StatusOK, `{"error":"failed to read audio data"}`, &hits)
	svc := NewService(store, &fakeFileSource{data: []byte("ogg"), total: 3},
		Options{URL: server.URL, Timeout: 5 * time.Second, SyncWait: 3 * time.Second}, zaptest.NewLogger(t))
	if _, err := svc.Transcribe(context.Background(), 1, domain.Peer{Type: domain.PeerTypeUser, ID: 2}, 3, domain.Document{ID: 28}); !errors.Is(err, ErrTranscriptionFailed) {
		t.Fatalf("err = %v, want ErrTranscriptionFailed", err)
	}
	if row := store.row(t, 28); row.Status != domain.TranscriptionStatusFailed {
		t.Fatalf("status = %q", row.Status)
	}
}

func TestCleanTranscript(t *testing.T) {
	for raw, want := range map[string]string{
		"":                        "",
		" [BLANK_AUDIO]\n":        "",
		" (музыка)\n [Music] ♪\n": "",
		" Привет.\n Как дела?\n":  "Привет. Как дела?",
		" (сміється) Добре,  дякую!\n *sigh*\n": "(сміється) Добре, дякую!",
		"Hello world": "Hello world",
		" Раз, два.\n[BLANK_AUDIO]\n Три.\n": "Раз, два. Три.",
	} {
		if got := cleanTranscript(raw); got != want {
			t.Errorf("cleanTranscript(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDocumentDuration(t *testing.T) {
	doc := domain.Document{Attributes: []domain.DocumentAttribute{
		{Kind: domain.DocAttrFilename, FileName: "a.ogg"},
		{Kind: domain.DocAttrAudio, Voice: true, AudioDuration: 12},
	}}
	if got := documentDuration(doc); got != 12*time.Second {
		t.Fatalf("voice duration = %v", got)
	}
	if got := documentDuration(domain.Document{}); got != 0 {
		t.Fatalf("no attributes = %v", got)
	}
}

// With ffmpeg on PATH a real OGG/Opus voice note (and an MP4 round video) is
// converted to 16 kHz mono WAV before it reaches whisper, and a non-media
// file (an HLS playlist pointing at a URL) is refused.
func TestConvertToWAVWithFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	encode := func(args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		cmd := exec.Command(ffmpeg, append([]string{"-nostdin", "-hide_banner", "-loglevel", "error"}, args...)...)
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Skipf("ffmpeg cannot encode the fixture: %v", err)
		}
		return out.Bytes()
	}
	ogg := encode("-f", "lavfi", "-i", "sine=frequency=440:duration=3", "-c:a", "libopus", "-f", "ogg", "pipe:1")
	svc := NewService(newFakeTranscriptionStore(), nil,
		Options{URL: "http://127.0.0.1:1", FFmpegPath: "ffmpeg", MaxDuration: 2 * time.Second}, zaptest.NewLogger(t))
	if svc.ffmpeg == "" {
		t.Fatal("ffmpeg was not resolved")
	}
	wav, err := svc.convertToWAV(context.Background(), ogg, domain.Document{MimeType: "audio/ogg"})
	if err != nil {
		t.Fatalf("convert ogg: %v", err)
	}
	if !bytes.HasPrefix(wav, []byte("RIFF")) || !bytes.Contains(wav[:64], []byte("WAVE")) {
		t.Fatalf("not a WAV: % x", wav[:16])
	}
	// MaxDuration (2 s) caps the 3 s input: 2 s of 16 kHz 16-bit mono.
	if pcm := len(wav) - 44; pcm < 2*wavBytesPerSecond-wavBytesPerSecond/10 || pcm > 2*wavBytesPerSecond+wavBytesPerSecond/10 {
		t.Fatalf("WAV carries %d PCM bytes, want ~%d", pcm, 2*wavBytesPerSecond)
	}
	playlist := []byte("#EXTM3U\n#EXTINF:1,\nhttp://127.0.0.1:9/x.ts\n")
	if _, err := svc.convertToWAV(context.Background(), playlist, domain.Document{MimeType: "audio/ogg"}); err == nil {
		t.Fatal("a playlist was converted")
	}
}
