package transcription

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

const (
	maxDocumentBytes = 25 << 20
	asrResponseLimit = 1 << 20
	dbWriteTimeout   = 10 * time.Second
	ffmpegStderrMax  = 2 << 10

	// wavBytesPerSecond is 16 kHz mono 16-bit PCM, what whisper.cpp reads.
	wavBytesPerSecond = 16000 * 2
	// maxConvertedSeconds bounds the WAV ffmpeg may write when no duration
	// limit is configured (an hour of speech is ~115 MB).
	maxConvertedSeconds = 3600

	defaultLanguage    = "auto"
	defaultConcurrency = 1
	defaultMaxQueue    = 16
	defaultTimeout     = 2 * time.Minute
)

const maxTranscriptionSubscribers = 128

var (
	// ErrUnavailable means the ASR backend is not configured (TELESRV_ASR_URL is
	// empty) or is saturated; the caller maps it to TRANSCRIPTION_FAILED.
	ErrUnavailable = errors.New("transcription backend is not configured")
	// ErrDocument means the voice document is unreadable or over the size limit and cannot be sent to ASR.
	ErrDocument = errors.New("voice document is not available for transcription")
	// ErrTranscriptionFailed means a transcription failed; upload (file) jobs are
	// terminal and are not retried by a polling client.
	ErrTranscriptionFailed = errors.New("transcription failed")
)

type FileSource interface {
	GetFile(ctx context.Context, req domain.FileDownloadRequest) (domain.FileChunk, bool, error)
}

// Options configures the ASR backend (TELESRV_ASR_*).
type Options struct {
	// URL is a whisper.cpp whisper-server base URL (POST {URL}/inference);
	// empty disables transcription.
	URL string
	// Timeout bounds one job end to end: waiting for an ASR slot, the ffmpeg
	// conversion and the whisper request.
	Timeout time.Duration
	// Language is sent as whisper-server's "language" field: "auto" detects
	// it per message (Ukrainian, Russian, English, ...).
	Language string
	// FFmpegPath converts the voice note (OGG/Opus) or round video (MP4) to
	// 16 kHz mono WAV before it is sent; empty sends the file as stored, which
	// only works when whisper-server itself runs with --convert.
	FFmpegPath string
	// MaxDuration rejects longer voice/round messages with MSG_VOICE_TOO_LONG
	// and caps the audio ffmpeg decodes; 0 = no limit.
	MaxDuration time.Duration
	// Concurrency is how many requests are sent to the ASR backend at once.
	// whisper-server decodes one request at a time, so more only queues there.
	Concurrency int
	// MaxQueue bounds the distinct documents queued or running; beyond it a
	// request fails at once instead of waiting longer than Timeout.
	MaxQueue int
	// SyncWait is how long messages.transcribeAudio waits for a job it
	// started (or joined) before answering pending=true; a job that finishes
	// within it is answered with the final text directly. 0 = always pending.
	SyncWait time.Duration
}

type jobRequest struct {
	documentID      int64
	transcriptionID int64
	userID          int64
	peer            domain.Peer
	msgID           int
	// file marks an upload-based job (messages.transcribeAudioFile) whose
	// completion is delivered as updateTranscribedAudioFile, not a message one.
	file bool
}

// flight is one running ASR job and everybody waiting for its result.
type flight struct {
	subscribers []jobRequest
	done        chan struct{}
}

type Service struct {
	store       store.TranscriptionStore
	files       FileSource
	url         string
	timeout     time.Duration
	language    string
	ffmpeg      string
	maxDuration time.Duration
	maxQueue    int
	syncWait    time.Duration
	slots       chan struct{}
	client      *http.Client
	log         *zap.Logger
	requestMu   sync.Mutex
	mu          sync.Mutex
	inflight    map[int64]*flight
	// completed pushes updateTranscribedAudio after the background task writes the DB; it is
	// injected by main after the router is created, to avoid the app layer depending on rpc
	// in the reverse direction.
	completed func(ctx context.Context, userID int64, peer domain.Peer, msgID int, transcriptionID int64, text string)
	// fileCompleted pushes updateTranscribedAudioFile for an upload job.
	fileCompleted func(ctx context.Context, userID int64, transcriptionID int64, text string)
}

func NewService(st store.TranscriptionStore, files FileSource, opts Options, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = defaultConcurrency
	}
	if opts.MaxQueue <= 0 {
		opts.MaxQueue = defaultMaxQueue
	}
	language := strings.TrimSpace(opts.Language)
	if language == "" {
		language = defaultLanguage
	}
	url := strings.TrimRight(strings.TrimSpace(opts.URL), "/")
	ffmpeg := strings.TrimSpace(opts.FFmpegPath)
	if url != "" && ffmpeg != "" {
		resolved, err := exec.LookPath(ffmpeg)
		if err != nil {
			log.Warn("ffmpeg not found: voice notes are sent to the ASR backend unconverted (run whisper-server with --convert, or install ffmpeg)",
				zap.String("ffmpeg", ffmpeg), zap.Error(err))
			ffmpeg = ""
		} else {
			ffmpeg = resolved
		}
	}
	return &Service{
		store:       st,
		files:       files,
		url:         url,
		timeout:     opts.Timeout,
		language:    language,
		ffmpeg:      ffmpeg,
		maxDuration: opts.MaxDuration,
		maxQueue:    opts.MaxQueue,
		syncWait:    opts.SyncWait,
		slots:       make(chan struct{}, opts.Concurrency),
		client:      &http.Client{},
		log:         log,
		inflight:    map[int64]*flight{},
	}
}

// Enabled reports whether an ASR backend is configured.
func (s *Service) Enabled() bool {
	return s != nil && s.url != ""
}

func (s *Service) SetCompletionHandler(handler func(ctx context.Context, userID int64, peer domain.Peer, msgID int, transcriptionID int64, text string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completed = handler
}

func (s *Service) SetFileCompletionHandler(handler func(ctx context.Context, userID int64, transcriptionID int64, text string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fileCompleted = handler
}

// Transcribe returns the currently known state: if done it returns the text
// directly; otherwise it ensures the background task is running, waits up to
// SyncWait for it, and returns pending if it is still running. A pending
// answer is completed by updateTranscribedAudio (an empty text when the job
// failed, which the clients show as "could not transcribe").
func (s *Service) Transcribe(
	ctx context.Context,
	userID int64,
	peer domain.Peer,
	msgID int,
	document domain.Document,
) (domain.TranscriptionResult, error) {
	res, done, err := s.begin(ctx, userID, peer, msgID, document, false)
	if err != nil || !res.Pending || done == nil || s.syncWait <= 0 {
		return res, err
	}
	return s.awaitBriefly(ctx, document.ID, res, done)
}

// TranscribeFile transcribes an uploaded file (messages.transcribeAudioFile).
// A previously failed file job is terminal (ErrTranscriptionFailed) and never
// starts another ASR job, so a polling client cannot consume the global ASR
// slots; on completion the file completion handler pushes updateTranscribedAudioFile.
func (s *Service) TranscribeFile(
	ctx context.Context,
	userID int64,
	document domain.Document,
) (domain.TranscriptionResult, error) {
	res, _, err := s.begin(ctx, userID, domain.Peer{}, 0, document, true)
	return res, err
}

// awaitBriefly waits up to SyncWait for the job and answers with its final
// state; when the job outlives the wait (or the caller goes away) the pending
// answer stands and the result is pushed.
func (s *Service) awaitBriefly(ctx context.Context, documentID int64, pending domain.TranscriptionResult, done <-chan struct{}) (domain.TranscriptionResult, error) {
	timer := time.NewTimer(s.syncWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		return pending, nil
	case <-ctx.Done():
		return pending, nil
	}
	row, found, err := s.store.GetTranscription(ctx, documentID)
	if err != nil || !found {
		return pending, nil
	}
	switch row.Status {
	case domain.TranscriptionStatusDone:
		return domain.TranscriptionResult{TranscriptionID: row.TranscriptionID, Text: row.Text}, nil
	case domain.TranscriptionStatusFailed:
		return domain.TranscriptionResult{}, ErrTranscriptionFailed
	}
	return pending, nil
}

func (s *Service) begin(
	ctx context.Context,
	userID int64,
	peer domain.Peer,
	msgID int,
	document domain.Document,
	file bool,
) (domain.TranscriptionResult, <-chan struct{}, error) {
	if s == nil || s.url == "" {
		return domain.TranscriptionResult{}, nil, ErrUnavailable
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	if document.ID == 0 {
		return domain.TranscriptionResult{}, nil, ErrDocument
	}
	row, found, err := s.store.GetTranscription(ctx, document.ID)
	if err != nil {
		return domain.TranscriptionResult{}, nil, err
	}
	if found && row.Status == domain.TranscriptionStatusDone {
		return domain.TranscriptionResult{TranscriptionID: row.TranscriptionID, Text: row.Text}, nil, nil
	}
	if found && row.Status == domain.TranscriptionStatusFailed && file {
		// Terminal for upload jobs: do not reset and re-run ASR on every poll.
		return domain.TranscriptionResult{}, nil, ErrTranscriptionFailed
	}
	if s.maxDuration > 0 && documentDuration(document) > s.maxDuration {
		return domain.TranscriptionResult{}, nil, domain.ErrVoiceTooLong
	}
	job := jobRequest{
		documentID:      document.ID,
		transcriptionID: row.TranscriptionID,
		userID:          userID,
		peer:            peer,
		msgID:           msgID,
		file:            file,
	}
	if !found {
		job.transcriptionID, err = newTranscriptionID()
		if err != nil {
			return domain.TranscriptionResult{}, nil, err
		}
		_, inserted, err := s.store.CreateTranscriptionPending(ctx, domain.PendingTranscriptionRequest{
			DocumentID:      job.documentID,
			TranscriptionID: job.transcriptionID,
			RequestedBy:     userID,
			Peer:            peer,
			MsgID:           msgID,
		})
		if err != nil {
			return domain.TranscriptionResult{}, nil, err
		}
		if !inserted {
			// A concurrent first call already inserted the row: re-read, and if it completed in the meantime return the text directly.
			row, found, err = s.store.GetTranscription(ctx, document.ID)
			if err != nil {
				return domain.TranscriptionResult{}, nil, err
			}
			if !found {
				return domain.TranscriptionResult{}, nil, ErrDocument
			}
			if row.Status == domain.TranscriptionStatusDone {
				return domain.TranscriptionResult{TranscriptionID: row.TranscriptionID, Text: row.Text}, nil, nil
			}
			job.transcriptionID = row.TranscriptionID
		}
	} else if row.Status == domain.TranscriptionStatusFailed {
		job.transcriptionID, err = newTranscriptionID()
		if err != nil {
			return domain.TranscriptionResult{}, nil, err
		}
		if _, _, err := s.store.ResetTranscriptionPending(ctx, domain.PendingTranscriptionRequest{
			DocumentID:      job.documentID,
			TranscriptionID: job.transcriptionID,
			RequestedBy:     userID,
			Peer:            peer,
			MsgID:           msgID,
		}); err != nil {
			return domain.TranscriptionResult{}, nil, err
		}
	}
	done, ok := s.startJob(document, job)
	if !ok {
		return domain.TranscriptionResult{}, nil, ErrUnavailable
	}
	return domain.TranscriptionResult{TranscriptionID: job.transcriptionID, Pending: true}, done, nil
}

// startJob joins the running job for the document or starts one; it returns
// the job's done channel, or false when the queue (or the job's subscriber
// list) is full.
func (s *Service) startJob(document domain.Document, job jobRequest) (<-chan struct{}, bool) {
	s.mu.Lock()
	if running, busy := s.inflight[job.documentID]; busy {
		for _, subscriber := range running.subscribers {
			if subscriber == job {
				s.mu.Unlock()
				return running.done, true
			}
		}
		if len(running.subscribers) >= maxTranscriptionSubscribers {
			s.mu.Unlock()
			return nil, false
		}
		running.subscribers = append(running.subscribers, job)
		s.mu.Unlock()
		return running.done, true
	}
	if len(s.inflight) >= s.maxQueue {
		s.mu.Unlock()
		return nil, false
	}
	started := &flight{subscribers: []jobRequest{job}, done: make(chan struct{})}
	s.inflight[job.documentID] = started
	s.mu.Unlock()
	go s.run(context.Background(), document, job)
	return started.done, true
}

func (s *Service) run(parent context.Context, document domain.Document, job jobRequest) {
	ctx, cancel := context.WithTimeout(parent, s.timeout)
	defer cancel()
	started := time.Now()
	text, err := s.transcribeQueued(ctx, document)
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	var subscribers []jobRequest
	s.mu.Lock()
	completed := s.completed
	fileCompleted := s.fileCompleted
	running := s.inflight[job.documentID]
	if running != nil {
		subscribers = append(subscribers, running.subscribers...)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflight, job.documentID)
		s.mu.Unlock()
		if running != nil {
			close(running.done)
		}
	}()
	dbCtx, cancelDB := context.WithTimeout(context.Background(), dbWriteTimeout)
	defer cancelDB()
	if err != nil {
		s.log.Warn("transcription failed",
			zap.Int64("document_id", job.documentID),
			zap.Int64("user_id", job.userID),
			zap.Duration("elapsed", time.Since(started)),
			zap.Error(err))
		if markErr := s.store.MarkTranscriptionFailed(dbCtx, job.documentID, err.Error()); markErr != nil {
			s.log.Warn("mark transcription failed", zap.Error(markErr))
		}
		// A pending answer must be completed either way: an empty final text
		// is what the clients show as "could not transcribe".
		text = ""
	} else {
		s.log.Info("transcription done",
			zap.Int64("document_id", job.documentID),
			zap.Int("chars", len([]rune(text))),
			zap.Duration("elapsed", time.Since(started)))
		if err := s.store.MarkTranscriptionDone(dbCtx, job.documentID, text); err != nil {
			s.log.Warn("mark transcription done", zap.Error(err))
			text = ""
		}
	}
	for _, subscriber := range subscribers {
		if subscriber.userID == 0 {
			continue
		}
		if subscriber.file {
			if fileCompleted != nil {
				fileCompleted(dbCtx, subscriber.userID, job.transcriptionID, text)
			}
			continue
		}
		if subscriber.msgID > 0 && completed != nil {
			completed(dbCtx, subscriber.userID, subscriber.peer, subscriber.msgID, job.transcriptionID, text)
		}
	}
}

// transcribeQueued waits for an ASR slot (Concurrency) within the job's
// deadline, then runs the document through ffmpeg and whisper.
func (s *Service) transcribeQueued(ctx context.Context, document domain.Document) (string, error) {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return "", fmt.Errorf("waiting for an ASR slot: %w", ctx.Err())
	}
	defer func() { <-s.slots }()
	return s.transcribeDocument(ctx, document)
}

func (s *Service) transcribeDocument(ctx context.Context, document domain.Document) (string, error) {
	chunk, found, err := s.files.GetFile(ctx, domain.FileDownloadRequest{
		LocationKey: fmt.Sprintf("doc:%d", document.ID),
		Limit:       maxDocumentBytes + 1,
	})
	if err != nil {
		return "", err
	}
	if !found || chunk.Total <= 0 || chunk.Total > maxDocumentBytes ||
		int64(len(chunk.Bytes)) != chunk.Total {
		return "", ErrDocument
	}
	audio, filename := chunk.Bytes, uploadName(document)
	if s.ffmpeg != "" {
		audio, err = s.convertToWAV(ctx, chunk.Bytes, document)
		if err != nil {
			return "", err
		}
		filename = "voice.wav"
	}
	return s.infer(ctx, audio, filename)
}

// infer posts one audio file to whisper-server's /inference.
func (s *Service) infer(ctx context.Context, audio []byte, filename string) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(audio); err != nil {
		return "", err
	}
	for _, field := range [][2]string{
		{"response_format", "json"},
		{"language", s.language},
		{"temperature", "0.0"},
		{"translate", "false"},
	} {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return "", err
		}
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/inference", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, asrResponseLimit))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("asr responded %d", resp.StatusCode)
	}
	var parsed struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return "", fmt.Errorf("decode asr response: %w", err)
	}
	if parsed.Error != "" {
		return "", fmt.Errorf("asr error: %s", parsed.Error)
	}
	return cleanTranscript(parsed.Text), nil
}

// convertToWAV decodes the stored voice note (OGG/Opus), audio file or round
// video into the 16 kHz mono PCM WAV whisper.cpp reads natively (its built-in
// decoder has no Opus). The input is untrusted: only local files and the
// listed container formats may be opened, so a playlist or concat file cannot
// make ffmpeg fetch URLs or read other files.
func (s *Service) convertToWAV(ctx context.Context, input []byte, document domain.Document) ([]byte, error) {
	dir, err := os.MkdirTemp("", "owpg-asr-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in")
	out := filepath.Join(dir, "out.wav")
	if err := os.WriteFile(in, input, 0o600); err != nil {
		return nil, err
	}
	seconds := maxConvertedSeconds
	if s.maxDuration > 0 {
		seconds = int(math.Ceil(s.maxDuration.Seconds()))
	}
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-protocol_whitelist", "file",
		"-format_whitelist", "ogg,mov,mp3,wav,flac,matroska,aac",
		"-i", in,
		"-t", strconv.Itoa(seconds),
		"-map", "0:a:0", "-vn", "-sn", "-dn",
		"-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le",
		"-f", "wav", out,
	}
	cmd := exec.CommandContext(ctx, s.ffmpeg, args...)
	stderr := &cappedBuffer{limit: ffmpegStderrMax}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg (%s): %w: %s", document.MimeType, err, strings.TrimSpace(stderr.String()))
	}
	info, err := os.Stat(out)
	if err != nil {
		return nil, err
	}
	if info.Size() <= 44 || info.Size() > int64(seconds+1)*wavBytesPerSecond+4096 {
		return nil, fmt.Errorf("ffmpeg wrote %d bytes of audio", info.Size())
	}
	return os.ReadFile(out)
}

// documentDuration is the voice/round message length from its attributes
// (0 when none is recorded).
func documentDuration(document domain.Document) time.Duration {
	var seconds float64
	for _, attr := range document.Attributes {
		switch attr.Kind {
		case domain.DocAttrAudio:
			seconds = math.Max(seconds, float64(attr.AudioDuration))
		case domain.DocAttrVideo:
			seconds = math.Max(seconds, attr.Duration)
		}
	}
	return time.Duration(seconds * float64(time.Second))
}

// uploadName names the unconverted upload so whisper-server --convert (and
// its logs) see a sensible extension.
func uploadName(document domain.Document) string {
	switch mime := strings.ToLower(document.MimeType); {
	case strings.Contains(mime, "mp4"), strings.Contains(mime, "m4a"):
		return "voice.mp4"
	case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
		return "voice.mp3"
	case strings.Contains(mime, "wav"):
		return "voice.wav"
	}
	return "voice.ogg"
}

// nonSpeechLine matches a whole whisper segment that only annotates sound,
// e.g. "[BLANK_AUDIO]", "(music)", "[Музыка]", "*sigh*".
var nonSpeechLine = regexp.MustCompile(`^(\s*(\[[^\]]*\]|\([^)]*\)|\*[^*]*\*|♪+)\s*)+$`)

// cleanTranscript joins whisper's segments (one per line) into one text and
// drops segments that only annotate non-speech; silence yields "".
func cleanTranscript(raw string) string {
	var parts []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || nonSpeechLine.MatchString(line) {
			continue
		}
		parts = append(parts, line)
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

// cappedBuffer keeps the first limit bytes written (ffmpeg's error output).
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string { return b.buf.String() }

func newTranscriptionID() (int64, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, err
	}
	id := int64(binary.LittleEndian.Uint64(buf[:]) & math.MaxInt64)
	if id == 0 {
		id = 1
	}
	return id, nil
}
