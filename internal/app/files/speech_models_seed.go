package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/seed/speechmodels"
)

// SpeechModelFetchConfig tells SeedSpeechModels where the model files come
// from.
type SpeechModelFetchConfig struct {
	// Fetch allows downloads. Off, only files already stored or found in Dir
	// are seeded.
	Fetch bool
	// BaseURL replaces speechmodels.DefaultBaseURL (a mirror laid out as
	// <base>/<commit>/<path>).
	BaseURL string
	// Dir is checked before any download: <Dir>/<commit>/<file name> or
	// <Dir>/<file name>, used when its sha256 matches.
	Dir string
	// HTTPClient defaults to a client with a 15-minute timeout per attempt.
	HTTPClient *http.Client
	// Attempts per file (default 5) and the first retry delay (default 10s,
	// doubled each time, at most 5 minutes).
	Attempts int
	Backoff  time.Duration
	// Workers is how many files are fetched at once (default 2).
	Workers int
	// Logger defaults to the service's.
	Logger *zap.Logger
	// Records defaults to speechmodels.Records (tests replace it).
	Records []speechmodels.Record
}

// SpeechModelSeedStats counts the outcome per record.
type SpeechModelSeedStats struct {
	Imported int // stored now (downloaded or from Dir)
	Skipped  int // already stored
	Missing  int // not stored: fetching off and not in Dir
	Failed   int // every attempt failed
}

// speechModelFileReference is a fixed reference for the model documents; the
// server does not check file references on upload.getFile.
var speechModelFileReference, _ = hex.DecodeString("5e7a1c3b9d04f6e2a8c17b30d95e4f6a21")

// errSpeechModelMismatch: the bytes are not the pinned file. Retrying a
// download can still help (a truncated transfer reads as a mismatch).
var errSpeechModelMismatch = errors.New("speech model sha256/size mismatch")

// SpeechModelSeeded reports whether r's document and blob are stored, without
// any network access.
func (s *Service) SpeechModelSeeded(ctx context.Context, r speechmodels.Record) (bool, error) {
	existing, found, err := s.media.GetDocument(ctx, r.DocumentID)
	if err != nil {
		return false, err
	}
	if !found || existing.ID != r.DocumentID || existing.Size != r.Size {
		return false, nil
	}
	blob, ok, err := s.media.GetFileBlob(ctx, speechModelLocationKey(r))
	if err != nil {
		return false, err
	}
	return ok && blob.Size == r.Size, nil
}

func speechModelLocationKey(r speechmodels.Record) string {
	return fmt.Sprintf("doc:%d", r.DocumentID)
}

// SeedSpeechModels stores every record of speechmodels.Records that is not
// stored yet: from cfg.Dir when a matching file is there, else downloaded
// (when cfg.Fetch) and checked against its sha256. Records already stored
// are skipped without network access, so a restart only fetches what is
// still missing. It runs cfg.Workers files at a time, retries each with
// backoff and logs every failure; it returns when all are done or ctx ends.
// It is meant to run in the background: nothing waits for it, and
// messages.getTranscriptionModels lists whatever is stored at the time.
func (s *Service) SeedSpeechModels(ctx context.Context, cfg SpeechModelFetchConfig) (SpeechModelSeedStats, error) {
	var stats SpeechModelSeedStats
	log := cfg.Logger
	if log == nil {
		log = s.log
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Minute}
	}
	if cfg.Attempts <= 0 {
		cfg.Attempts = 5
	}
	if cfg.Backoff <= 0 {
		cfg.Backoff = 10 * time.Second
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 2
	}

	records := cfg.Records
	if records == nil {
		records = speechmodels.Records
	}
	var pending []speechmodels.Record
	for _, r := range records {
		ok, err := s.SpeechModelSeeded(ctx, r)
		if err != nil {
			return stats, err
		}
		if ok {
			stats.Skipped++
			continue
		}
		pending = append(pending, r)
	}

	var mu sync.Mutex
	jobs := make(chan speechmodels.Record)
	var wg sync.WaitGroup
	for i := 0; i < cfg.Workers && i < len(pending); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range jobs {
				outcome := s.seedSpeechModel(ctx, r, cfg, log)
				mu.Lock()
				switch outcome {
				case speechSeedImported:
					stats.Imported++
				case speechSeedMissing:
					stats.Missing++
				default:
					stats.Failed++
				}
				mu.Unlock()
			}
		}()
	}
	for _, r := range pending {
		select {
		case jobs <- r:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	return stats, ctx.Err()
}

type speechSeedOutcome int

const (
	speechSeedImported speechSeedOutcome = iota
	speechSeedMissing
	speechSeedFailed
)

func (s *Service) seedSpeechModel(ctx context.Context, r speechmodels.Record, cfg SpeechModelFetchConfig, log *zap.Logger) speechSeedOutcome {
	fields := []zap.Field{zap.String("file", r.FileName), zap.String("commit", r.Commit), zap.Int64("document_id", r.DocumentID)}
	if cfg.Dir != "" {
		ok, err := s.seedSpeechModelFromDir(ctx, r, cfg.Dir)
		if ok {
			log.Info("speech model imported from directory", fields...)
			return speechSeedImported
		}
		if err != nil {
			log.Warn("speech model directory import failed", append(fields, zap.Error(err))...)
		}
	}
	if !cfg.Fetch {
		return speechSeedMissing
	}
	url := r.URL(cfg.BaseURL)
	delay := cfg.Backoff
	for attempt := 1; attempt <= cfg.Attempts; attempt++ {
		err := s.downloadSpeechModel(ctx, r, url, cfg.HTTPClient)
		if err == nil {
			log.Info("speech model downloaded", append(fields, zap.Int64("size", r.Size))...)
			return speechSeedImported
		}
		if ctx.Err() != nil {
			return speechSeedFailed
		}
		log.Warn("speech model download failed",
			append(fields, zap.String("url", url), zap.Int("attempt", attempt), zap.Int("attempts", cfg.Attempts), zap.Error(err))...)
		if attempt == cfg.Attempts {
			break
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return speechSeedFailed
		}
		delay *= 2
		if delay > 5*time.Minute {
			delay = 5 * time.Minute
		}
	}
	return speechSeedFailed
}

// seedSpeechModelFromDir imports r from dir when a file there matches it.
func (s *Service) seedSpeechModelFromDir(ctx context.Context, r speechmodels.Record, dir string) (bool, error) {
	var lastErr error
	for _, path := range []string{filepath.Join(dir, r.Commit, r.FileName), filepath.Join(dir, r.FileName)} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != r.Size {
			continue
		}
		if err := verifySpeechModelFile(path, r); err != nil {
			if !errors.Is(err, errSpeechModelMismatch) {
				lastErr = err
			}
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			lastErr = err
			continue
		}
		err = s.storeSpeechModel(ctx, r, f)
		_ = f.Close()
		if err != nil {
			return false, err
		}
		return true, nil
	}
	return false, lastErr
}

func verifySpeechModelFile(path string, r speechmodels.Record) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n != r.Size || hex.EncodeToString(h.Sum(nil)) != r.SHA256 {
		return errSpeechModelMismatch
	}
	return nil
}

// downloadSpeechModel fetches url into a temporary file, checks its size and
// sha256, then stores it. Nothing reaches blob storage unless it matches.
func (s *Service) downloadSpeechModel(ctx context.Context, r speechmodels.Record, url string, client *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "telesrv-speech-models")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http status %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp("", "speech-model-*.gz")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	h := sha256.New()
	n, err := copyWithContext(ctx, io.MultiWriter(tmp, h), io.LimitReader(resp.Body, r.Size+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n != r.Size {
		return fmt.Errorf("%w: got %d bytes, want %d", errSpeechModelMismatch, n, r.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != r.SHA256 {
		return fmt.Errorf("%w: sha256 %s", errSpeechModelMismatch, got)
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return s.storeSpeechModel(ctx, r, f)
}

// storeSpeechModel puts verified bytes in blob storage and writes the blob row
// and the system document.
func (s *Service) storeSpeechModel(ctx context.Context, r speechmodels.Record, body io.Reader) error {
	objectKey, size, sum, err := s.blobs.PutReader(ctx, body)
	if err != nil {
		return err
	}
	if size != r.Size || hex.EncodeToString(sum) != r.SHA256 {
		return fmt.Errorf("%w: stored %d bytes", errSpeechModelMismatch, size)
	}
	if err := s.media.PutFileBlob(ctx, domain.FileBlob{
		LocationKey: speechModelLocationKey(r),
		Backend:     domain.MediaBackend(s.blobs.Name()),
		ObjectKey:   objectKey,
		Size:        r.Size,
		MimeType:    speechmodels.MimeType,
	}); err != nil {
		return err
	}
	return s.media.PutDocument(ctx, domain.Document{
		ID:            r.DocumentID,
		AccessHash:    r.AccessHash,
		FileReference: append([]byte(nil), speechModelFileReference...),
		Date:          int(time.Now().Unix()),
		MimeType:      speechmodels.MimeType,
		Size:          r.Size,
		DCID:          s.dc,
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrFilename, FileName: r.FileName},
		},
	})
}
