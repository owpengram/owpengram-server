package config

import (
	"os"
	"sort"
	"strings"
)

// envcheck.go warns about TELESRV_* keys that nothing reads: a typo in .env
// (or in the process environment) otherwise silently falls back to the default
// and the operator never learns why a setting "does not work". Idea from
// gramsrv's envcheck.go; gramsrv checks against a full key registry, we check
// against knownEnvKeys, generated from every "TELESRV_*" string literal in the
// Go sources plus .env.example (see TestKnownEnvKeysInSync).

// isDynamicEnvKey reports keys built at runtime from a list rather than spelled
// out in the source (per-provider AI settings: TELESRV_AI_<NAME>_*).
func isDynamicEnvKey(key string) bool {
	if !strings.HasPrefix(key, "TELESRV_AI_") {
		return false
	}
	_, known := knownEnvKeys[key]
	return !known
}

// deprecatedEnvKeys are retired keys with a warning of their own
// (Config.DeprecatedEnvWarnings): still honoured for a while, or ignored
// (removedCryptoPayEnvKeys). They are kept out of knownEnvKeys, so no "did
// you mean" hint ever suggests one, and unknownEnvKeys does not report them
// as unused.
var deprecatedEnvKeys = func() map[string]struct{} {
	keys := map[string]struct{}{
		DeprecatedUploadMaxFileBytesKey: {},
		RemovedGifSeedDirKey:            {},
	}
	for _, key := range removedCryptoPayEnvKeys {
		keys[key] = struct{}{}
	}
	return keys
}()

// unknownEnvKeys lists the TELESRV_* keys set in the process environment or the
// config file that no code reads, each with a "did you mean" hint when a known
// key is close enough to be the intended spelling.
func unknownEnvKeys(file envSource) []string {
	seen := map[string]bool{}
	var keys []string
	add := func(key string) {
		if !strings.HasPrefix(key, "TELESRV_") || seen[key] {
			return
		}
		seen[key] = true
		if _, ok := knownEnvKeys[key]; ok || isDynamicEnvKey(key) {
			return
		}
		if _, ok := deprecatedEnvKeys[key]; ok {
			return
		}
		keys = append(keys, key)
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		add(key)
	}
	for key := range file {
		add(key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if hint := closestKnownEnvKey(key); hint != "" {
			out = append(out, key+" (did you mean "+hint+"?)")
			continue
		}
		out = append(out, key)
	}
	return out
}

// closestKnownEnvKey returns the known key within a small edit distance of key,
// or "" when none is close enough to be a typo of it.
func closestKnownEnvKey(key string) string {
	sorted := make([]string, 0, len(knownEnvKeys))
	for known := range knownEnvKeys {
		sorted = append(sorted, known)
	}
	sort.Strings(sorted)
	// Only a strictly smaller distance wins: editDistance returns the limit
	// itself when it gives up, which must never count as a match.
	best, bestDist := "", 4
	for _, known := range sorted {
		if d := editDistance(key, known, bestDist); d < bestDist {
			best, bestDist = known, d
		}
	}
	return best
}

// editDistance is the Levenshtein distance, giving up (returning limit) once
// every cell of a row reaches limit.
func editDistance(a, b string, limit int) int {
	if d := len(a) - len(b); d >= limit || -d >= limit {
		return limit
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			rowMin = min(rowMin, cur[j])
		}
		if rowMin >= limit {
			return limit
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
