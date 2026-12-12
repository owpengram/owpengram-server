package config

import (
	"fmt"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// The per-file upload limit used to be one key for every account. It was
// replaced by the two-tier TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT/_PREMIUM
// pair (domain.PremiumLimits.UploadMaxFileBytes). Two things keep an install
// that still has the old key working:
//
//   - MigrateEnvText rewrites the .env once: owpengram-ctl runs it at startup
//     and the admin panel before every .env save (internal/procctl), with a
//     backup of the previous file.
//   - If the server still finds the old key at load time (the migration did
//     not run, or the key comes from the process environment),
//     deprecatedUploadMaxFileBytes applies it for that run with the old
//     fallback semantics and returns one warning naming the new keys.
//
// These are the only places the old name may appear.

const (
	// DeprecatedUploadMaxFileBytesKey is the retired single-tier upload cap.
	//
	// Deprecated: use UploadMaxFileBytesDefaultKey/UploadMaxFileBytesPremiumKey.
	// Only the .env migration and the load-time fallback read it.
	DeprecatedUploadMaxFileBytesKey = "TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES"

	// UploadMaxFileBytesDefaultKey / UploadMaxFileBytesPremiumKey are the
	// largest single upload for accounts without / with Premium.
	UploadMaxFileBytesDefaultKey = "TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT"
	UploadMaxFileBytesPremiumKey = "TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM"
)

// deprecatedUploadMaxFileBytes reads the retired key for this run only. It
// returns the value loadPremiumLimits should use as its legacy fallback (0 =
// none) and the warning to log ("" when the key is not set at all). Negative
// and above-ceiling values are refused, as they always were; anything else
// starts the server.
func deprecatedUploadMaxFileBytes(e envSource) (int64, string, error) {
	raw := strings.TrimSpace(e.envOr(DeprecatedUploadMaxFileBytesKey, ""))
	if raw == "" {
		return 0, "", nil
	}
	defaultSet := strings.TrimSpace(e.envOr(UploadMaxFileBytesDefaultKey, "")) != ""
	premiumSet := strings.TrimSpace(e.envOr(UploadMaxFileBytesPremiumKey, "")) != ""
	newKeys := UploadMaxFileBytesDefaultKey + " / " + UploadMaxFileBytesPremiumKey

	v, err := strconv.ParseInt(raw, 10, 64)
	switch {
	case err != nil:
		return 0, fmt.Sprintf("%s is deprecated and %q is not a number, so it is ignored; remove it and set %s instead", DeprecatedUploadMaxFileBytesKey, raw, newKeys), nil
	case v < 0:
		return 0, "", fmt.Errorf("%s (deprecated) must be non-negative; remove it and set %s instead", DeprecatedUploadMaxFileBytesKey, newKeys)
	case v > domain.MaxUploadFileBytesCap:
		return 0, "", fmt.Errorf("%s (deprecated) (%d) must not exceed the protocol upload ceiling of %d bytes (%d parts x %d bytes); remove it and set %s instead", DeprecatedUploadMaxFileBytesKey, v, domain.MaxUploadFileBytesCap, domain.UploadMaxParts, domain.UploadPartBytes, newKeys)
	case v == 0:
		return 0, fmt.Sprintf("%s is deprecated and 0 means not set, so it has no effect; remove it (the upload limits are %s)", DeprecatedUploadMaxFileBytesKey, newKeys), nil
	case defaultSet && premiumSet:
		return 0, fmt.Sprintf("%s=%d is deprecated and ignored: %s are set and win; remove it", DeprecatedUploadMaxFileBytesKey, v, newKeys), nil
	}
	return v, fmt.Sprintf("%s is deprecated: applying %d for this run (as the limit for accounts without Premium unless %s is set; Premium never below it); move it to %s -- owpengram-ctl does this on its next start", DeprecatedUploadMaxFileBytesKey, v, UploadMaxFileBytesDefaultKey, newKeys), nil
}

// EnvMigration is what MigrateEnvText did to one .env text.
type EnvMigration struct {
	// Text is the migrated file; equal to the input when Changed is false.
	Text    string
	Changed bool
	// Notes describe each change for the operator's log. They name keys and
	// the (numeric) values moved, never anything else from the file.
	Notes []string
}

// legacyUploadKeyComments are the comment lines .env.example has carried
// directly above the retired key; MigrateEnvText drops them with it.
var legacyUploadKeyComments = map[string]bool{
	"Old single limit for every account, kept as a fallback: when set (> 0) and":  true,
	"TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT is not, it becomes the free-tier":      true,
	"upload limit. Prefer TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT/_PREMIUM.":        true,
	"0 = not set. Must not exceed the protocol ceiling (~4GB).":                   true,
	"Reject a single upload once its total assembled size (sum of all its parts)": true,
	"would exceed this. <=0 disables this check (the protocol's own part-count":   true,
	"ceiling of ~4GB still applies). Must not exceed that ceiling.":               true,
}

// MigrateEnvText applies every pending .env migration to text and reports
// what it changed. It is idempotent: a migrated text comes back unchanged.
// Lines it does not migrate keep their exact bytes, and CRLF files stay CRLF.
//
// Today there is one migration, the retired per-file upload cap:
//   - old key > 0 and a new key missing (or empty): the new key gets the old
//     value for TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT and max(old, the 1 GB
//     Premium default) for TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM -- exactly
//     what the server derived from the old key at load time;
//   - both new keys already set: they win, the old key is only removed;
//   - old key 0, empty or not a number (it meant "not set"): only removed.
func MigrateEnvText(text string) EnvMigration {
	res := EnvMigration{Text: text}
	lines := strings.Split(text, "\n")
	crlf := strings.Contains(text, "\r\n")

	oldIdx := []int{}
	oldVal := ""
	defaultIdx, premiumIdx := -1, -1
	defaultVal, premiumVal := "", ""
	for i, line := range lines {
		key, value, ok := parseEnvLine(line)
		if !ok {
			continue
		}
		switch key {
		case DeprecatedUploadMaxFileBytesKey:
			oldIdx = append(oldIdx, i)
			oldVal = value
		case UploadMaxFileBytesDefaultKey:
			defaultIdx, defaultVal = i, value
		case UploadMaxFileBytesPremiumKey:
			premiumIdx, premiumVal = i, value
		}
	}
	if len(oldIdx) == 0 {
		return res
	}

	withEOL := func(s string) string {
		if crlf {
			return s + "\r"
		}
		return s
	}
	replace := map[int]string{}
	var insert []string
	put := func(idx int, key string, value int64) {
		line := withEOL(key + "=" + strconv.FormatInt(value, 10))
		if idx >= 0 {
			replace[idx] = line
		} else {
			insert = append(insert, line)
		}
		res.Notes = append(res.Notes, fmt.Sprintf("set %s=%d (from %s)", key, value, DeprecatedUploadMaxFileBytesKey))
	}

	v, err := strconv.ParseInt(oldVal, 10, 64)
	switch {
	case err != nil || v <= 0:
		res.Notes = append(res.Notes, fmt.Sprintf("removed %s=%q: it meant \"not set\", so the upload limits stay at %s / %s or their defaults", DeprecatedUploadMaxFileBytesKey, oldVal, UploadMaxFileBytesDefaultKey, UploadMaxFileBytesPremiumKey))
	case defaultVal != "" && premiumVal != "":
		res.Notes = append(res.Notes, fmt.Sprintf("removed %s=%d: %s=%s and %s=%s are set and win", DeprecatedUploadMaxFileBytesKey, v, UploadMaxFileBytesDefaultKey, defaultVal, UploadMaxFileBytesPremiumKey, premiumVal))
	default:
		if defaultVal == "" {
			put(defaultIdx, UploadMaxFileBytesDefaultKey, v)
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("kept %s=%s (already set, wins over %s=%d)", UploadMaxFileBytesDefaultKey, defaultVal, DeprecatedUploadMaxFileBytesKey, v))
		}
		if premiumVal == "" {
			premium := domain.DefaultPremiumLimits().UploadMaxFileBytes.Premium
			if v > premium {
				premium = v
			}
			put(premiumIdx, UploadMaxFileBytesPremiumKey, premium)
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("kept %s=%s (already set, wins over %s=%d)", UploadMaxFileBytesPremiumKey, premiumVal, DeprecatedUploadMaxFileBytesKey, v))
		}
		res.Notes = append(res.Notes, fmt.Sprintf("removed %s", DeprecatedUploadMaxFileBytesKey))
	}
	if len(insert) > 0 {
		insert = append([]string{withEOL("# Largest file one upload may be, in bytes: without / with Premium.")}, insert...)
	}

	drop := map[int]bool{}
	for _, idx := range oldIdx {
		drop[idx] = true
		for j := idx - 1; j >= 0; j-- {
			comment := strings.TrimSpace(lines[j])
			if !strings.HasPrefix(comment, "#") || !legacyUploadKeyComments[strings.TrimSpace(strings.TrimLeft(comment, "#"))] {
				break
			}
			drop[j] = true
		}
	}
	out := make([]string, 0, len(lines)+len(insert))
	for i, line := range lines {
		if i == oldIdx[0] {
			out = append(out, insert...)
		}
		if drop[i] {
			continue
		}
		if r, ok := replace[i]; ok {
			out = append(out, r)
			continue
		}
		out = append(out, line)
	}
	res.Text = strings.Join(out, "\n")
	res.Changed = true
	return res
}

// parseEnvLine reads one KEY=VALUE line the way readEnvFile does (export
// prefix, quotes), without its errors: anything else is reported as !ok.
func parseEnvLine(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
	key, value, ok = strings.Cut(line, "=")
	if !ok {
		return "", "", false
	}
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	if unquoted, isQuoted := unquoteEnvValue(value); isQuoted {
		value = unquoted
	}
	return key, value, true
}
