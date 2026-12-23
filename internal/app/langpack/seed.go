package langpack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"telesrv/internal/domain"
)

type seedCandidate struct {
	path string
	meta domain.LangPack
}

// SeedResult is the outcome of a SeedDirectoryInBackground run.
type SeedResult struct {
	// Strings is what SeedDirectory returned: strings written, 0 when
	// every pack was already up to date.
	Strings int
	Elapsed time.Duration
	Err     error
}

// SeedDirectoryInBackground runs SeedDirectory in its own goroutine and
// returns at once. The result arrives on the returned channel, which is
// buffered, so nobody has to read it.
//
// A fresh server writes ~1.5M strings here (about half a minute on a slow
// Windows laptop, minutes before the store and parser got faster), and the
// server must not keep MTProto closed for that: until the seed commits,
// langpack requests are served from what the database already has (nothing
// on a fresh install, so clients keep their built-in strings), and the
// seed's single transaction means nobody ever sees half of it.
func (s *Service) SeedDirectoryInBackground(ctx context.Context, root string) <-chan SeedResult {
	done := make(chan SeedResult, 1)
	go func() {
		started := time.Now()
		seeded, err := s.SeedDirectory(ctx, root)
		done <- SeedResult{Strings: seeded, Elapsed: time.Since(started), Err: err}
	}()
	return done
}

// SeedDirectory 将导出的 .strings 文件清单原子对账到 LangPackStore。
// root 可直接指向 data/langpack，也可指向包含 .strings 的具体平台目录。
//
// The files are the processed seed (process.go): every token is filled here,
// once, with this server's values (fill.go), so serving never rewrites text.
// The fill fingerprint is part of each source hash, so changing the server
// name, URL or Premium limits re-seeds every pack once; a pack whose filled
// text really changed gets a higher version (seedVersion) and clients
// refetch it through langpack.getDifference.
func (s *Service) SeedDirectory(ctx context.Context, root string) (int, error) {
	if s == nil || s.packs == nil || root == "" {
		return 0, nil
	}
	dir := filepath.Clean(root)
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("stat langpack seed dir: %w", err)
	}

	candidates, scopes, err := scanSeedCandidates(dir)
	if err != nil {
		return 0, fmt.Errorf("scan langpack seed dir: %w", err)
	}
	keys := make([]string, 0, len(candidates))
	for key := range candidates {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	seed := domain.LangPackSeed{
		Catalog: seedCatalogID(dir),
		Scopes:  scopes,
		Packs:   make([]domain.LangPackSeedEntry, 0, len(keys)),
	}
	previous, err := s.packs.GetSeedCatalog(ctx, seed.Catalog)
	if err != nil {
		return 0, fmt.Errorf("get previous langpack seed catalog: %w", err)
	}
	previousByKey := make(map[string]domain.LangPackSeedCatalogEntry, len(previous.Packs))
	for _, entry := range previous.Packs {
		previousByKey[entry.LangPack+"\x00"+entry.LangCode] = entry
	}
	fill := s.fill.normalized()
	fillFingerprint := fill.Fingerprint()
	legacyEpoch := -1 // loaded on first use
	for _, key := range keys {
		candidate := candidates[key]
		fileHash, err := fileSHA256(candidate.path)
		if err != nil {
			return 0, fmt.Errorf("hash langpack source %q: %w", candidate.path, err)
		}
		sourceHash := seedSourceHash(fileHash, fillFingerprint)
		old, hasOld := previousByKey[key]
		if hasOld && old.SeedVersion == candidate.meta.Version &&
			old.SourceHash == sourceHash &&
			old.ContentHash != "" && old.StringsCount > 0 && old.Version > 0 {
			pack := candidate.meta
			pack.Version = old.Version
			seed.Packs = append(seed.Packs, domain.LangPackSeedEntry{
				Pack:          pack,
				SeedVersion:   candidate.meta.Version,
				SourceHash:    sourceHash,
				ContentHash:   old.ContentHash,
				StringsCount:  old.StringsCount,
				ContentLoaded: false,
			})
			continue
		}
		pack, err := ParseTDesktopFile(candidate.path)
		if err != nil {
			return 0, err
		}
		pack, err = prepareSeedPack(pack)
		if err != nil {
			return 0, fmt.Errorf("prepare langpack %q: %w", candidate.path, err)
		}
		pack, err = fill.fillPack(pack)
		if err != nil {
			return 0, fmt.Errorf("fill langpack %q: %w", candidate.path, err)
		}
		hash, err := langPackContentHash(pack)
		if err != nil {
			return 0, fmt.Errorf("hash langpack %q: %w", candidate.path, err)
		}
		if legacyEpoch < 0 {
			if legacyEpoch, err = s.legacyProjectionEpoch(ctx); err != nil {
				return 0, err
			}
		}
		version, err := s.seedVersion(ctx, candidate.meta, old, hasOld, hash, legacyEpoch)
		if err != nil {
			return 0, err
		}
		pack.Version = version
		seed.Packs = append(seed.Packs, domain.LangPackSeedEntry{
			Pack:          pack,
			SeedVersion:   candidate.meta.Version,
			SourceHash:    sourceHash,
			ContentHash:   hash,
			StringsCount:  len(pack.Strings),
			ContentLoaded: true,
		})
	}

	seeded, err := s.packs.ReconcileSeed(ctx, seed)
	if err != nil {
		return 0, fmt.Errorf("reconcile langpack seed: %w", err)
	}
	s.flushCaches()
	return seeded, nil
}

// seedSourceHash ties a seed file to the values its tokens are filled with.
func seedSourceHash(fileHash, fillFingerprint string) string {
	sum := sha256.Sum256([]byte(fileHash + "\x00" + fillFingerprint))
	return hex.EncodeToString(sum[:])
}

// seedVersion is the version a freshly filled pack is stored and served
// with. The file version (Telegram's) is the floor; on top of it the
// version only ever grows, by one, when the filled text differs from what
// was seeded before, so clients holding the old text refetch it once:
//
//   - same file version and same filled text as last time: unchanged;
//   - otherwise: above both the file version and everything served before.
//
// Catalog entries written before this pipeline (no seed_version) were
// served with the old per-request projection's epoch added
// (legacyProjectionEpoch); that epoch is part of "served before". Without a
// catalog entry the stored version stands in for it.
func (s *Service) seedVersion(ctx context.Context, meta domain.LangPack, old domain.LangPackSeedCatalogEntry, hasOld bool, contentHash string, legacyEpoch int) (int, error) {
	fileVersion := meta.Version
	served := 0
	switch {
	case hasOld && old.SeedVersion > 0:
		if old.SeedVersion == fileVersion && old.ContentHash == contentHash && old.Version > 0 {
			return old.Version, nil
		}
		served = old.Version
	case hasOld:
		served = old.Version + legacyEpoch
	default:
		if versions, ok := s.packs.(seedVersionStore); ok {
			stored, found, err := versions.GetLangPackVersion(ctx, meta.LangPack, meta.LangCode)
			if err != nil {
				return 0, fmt.Errorf("get langpack version %s/%s: %w", meta.LangPack, meta.LangCode, err)
			}
			if found {
				served = stored + legacyEpoch
			}
		}
	}
	if served <= 0 {
		return fileVersion, nil
	}
	return max(fileVersion, served+1), nil
}

// seedVersionStore is the optional store side of seedVersion.
type seedVersionStore interface {
	GetLangPackVersion(ctx context.Context, langPack, langCode string) (int, bool, error)
}

// ProjectionStateStore is a small persistent value per key next to the
// langpack seed state.
type ProjectionStateStore interface {
	GetLangPackProjectionState(ctx context.Context, key string) (string, bool, error)
	PutLangPackProjectionState(ctx context.Context, key, value string) error
}

// legacyProjectionStateKey held {fingerprint, epoch} of the old per-request
// Premium copy projection, whose epoch was added to every served version.
const legacyProjectionStateKey = "premium-limits"

// legacyProjectionEpoch reads that epoch (0 when there never was one), so
// the first seed after the upgrade serves versions above it.
func (s *Service) legacyProjectionEpoch(ctx context.Context) (int, error) {
	stateStore, ok := s.packs.(ProjectionStateStore)
	if !ok {
		return 0, nil
	}
	raw, found, err := stateStore.GetLangPackProjectionState(ctx, legacyProjectionStateKey)
	if err != nil {
		return 0, fmt.Errorf("load legacy langpack projection state: %w", err)
	}
	if !found {
		return 0, nil
	}
	var state struct {
		Epoch int `json:"epoch"`
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil || state.Epoch < 0 {
		return 0, nil
	}
	return state.Epoch, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func scanSeedCandidates(root string) (map[string]seedCandidate, []string, error) {
	candidates := make(map[string]seedCandidate)
	scopeSet := make(map[string]struct{})
	hasChildDirs := false
	hasFiles := false

	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if rel != "." && filepath.Dir(rel) == "." {
				hasChildDirs = true
				scope := normalizePack(entry.Name())
				if langPackNameRE.MatchString(scope) {
					scopeSet[scope] = struct{}{}
				}
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".strings") {
			return nil
		}
		hasFiles = true
		meta, err := packFromFilename(path)
		if err != nil {
			return err
		}
		if relDir := filepath.Dir(rel); relDir != "." {
			firstDir := strings.Split(relDir, string(filepath.Separator))[0]
			scope := normalizePack(firstDir)
			if !langPackNameRE.MatchString(scope) || scope != meta.LangPack {
				return fmt.Errorf("langpack file %q is under pack directory %q", path, firstDir)
			}
		}
		scopeSet[meta.LangPack] = struct{}{}
		key := meta.LangPack + "\x00" + meta.LangCode
		if previous, ok := candidates[key]; ok {
			switch {
			case meta.Version < previous.meta.Version:
				return nil
			case meta.Version == previous.meta.Version:
				return fmt.Errorf("duplicate langpack version %s/%s v%d in %q and %q", meta.LangPack, meta.LangCode, meta.Version, previous.path, path)
			}
		}
		candidates[key] = seedCandidate{path: path, meta: meta}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if !hasChildDirs && !hasFiles {
		scope := normalizePack(filepath.Base(root))
		if langPackNameRE.MatchString(scope) {
			scopeSet[scope] = struct{}{}
		}
	}

	scopes := make([]string, 0, len(scopeSet))
	for scope := range scopeSet {
		scopes = append(scopes, scope)
	}
	sort.Strings(scopes)
	return candidates, scopes, nil
}

func prepareSeedPack(pack domain.LangPack) (domain.LangPack, error) {
	pack.LangPack = normalizePack(pack.LangPack)
	pack.LangCode = normalizeCode(pack.LangCode)
	pack.FromVersion = 0
	if len(pack.Strings) == 0 {
		return domain.LangPack{}, errors.New("language file contains no strings")
	}
	deduplicated := make([]domain.LangPackString, 0, len(pack.Strings))
	indexes := make(map[string]int, len(pack.Strings))
	for _, item := range pack.Strings {
		if item.Key == "" || utf8.RuneCountInString(item.Key) > 128 {
			return domain.LangPack{}, fmt.Errorf("invalid string key %q", item.Key)
		}
		if index, exists := indexes[item.Key]; exists {
			deduplicated[index] = item
			continue
		}
		indexes[item.Key] = len(deduplicated)
		deduplicated = append(deduplicated, item)
	}
	pack.Strings = deduplicated
	sort.Slice(pack.Strings, func(i, j int) bool {
		return pack.Strings[i].Key < pack.Strings[j].Key
	})
	return pack, nil
}

// langPackContentHash identifies the filled strings of a pack, whatever
// version it is stored with.
func langPackContentHash(pack domain.LangPack) (string, error) {
	pack.Version, pack.FromVersion = 0, 0
	encoded, err := json.Marshal(pack)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func seedCatalogID(root string) string {
	base := normalizePack(filepath.Base(root))
	if langPackNameRE.MatchString(base) {
		return base
	}
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return "path-" + hex.EncodeToString(sum[:8])
}
