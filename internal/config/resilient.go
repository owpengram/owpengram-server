package config

import (
	"errors"
	"os"
	"regexp"
	"sort"
	"strings"
)

// A bad value in .env used to be all-or-nothing: the first invalid setting
// stopped owpengram-server AND the admin panel (which loads the same file), so
// the one tool that could fix the value was locked out with it.
//
// Two things change that:
//
//   - Optional settings (softKey) no longer stop the server. An invalid value
//     is ignored as if the key were unset -- the server runs with that
//     setting's default -- and the problem is reported loudly (Config.Fallbacks,
//     logged at startup, shown in the admin panel).
//   - The admin panel loads with LoadForPanel, which keeps going past settings
//     that would stop the server, so it always starts unless one of ITS OWN
//     settings is broken, and shows what stops the server so it can be fixed.
//
// Strict validation is unchanged for saving: ValidateEnvFile still refuses any
// invalid value, optional or not, so the panel cannot write one.

// Issue is one invalid setting found while loading.
type Issue struct {
	// Key is the setting at fault, "" when the problem names none.
	Key string `json:"key"`
	// Problem is the validator's message (it names the key).
	Problem string `json:"problem"`
	// Blocking is true when owpengram-server refuses to start because of it;
	// false when the server ignores the value and uses the default instead.
	Blocking bool `json:"blocking"`
}

// softKeyPrefixes and softKeys are the optional settings: a wrong value only
// costs a feature or some tuning, and the default is a safe, working value, so
// the server falls back to it instead of refusing to start.
//
// What is deliberately NOT here (an invalid value still stops the server):
// the database (TELESRV_POSTGRES_*), network identity clients connect to
// (TELESRV_LISTEN*, TELESRV_ADVERTISE_IP, TELESRV_DC, TELESRV_PUBLIC_BASE_URL --
// a fallback would hand out links and addresses of another server), keys and
// credentials, admin rights (TELESRV_ADMIN_*), sign-in and code delivery
// (phone/email/SMTP/OTP, code lengths and TTLs, Telegram Login), anti-abuse
// policies, storage and retention (a wrong default could delete or misplace
// data), and anything about money or quotas (Stars, Premium, prices, upload
// limits). For those a silent default would be the dangerous outcome.
var softKeyPrefixes = []string{
	// Caches, batching and other performance tuning.
	"TELESRV_ACTIVE_CHANNEL_IDS_",
	"TELESRV_AUTH_KEY_GET_BATCH_",
	"TELESRV_BOOTSTRAP_READY_BATCH_",
	"TELESRV_CONTACT_REVERSE_BATCH_",
	"TELESRV_LAYER_ADVANCE_BATCH_",
	"TELESRV_PRESENCE_LAST_SEEN_",
	"TELESRV_READ_MODEL_VERSION_BATCH_",
	"TELESRV_CHANNEL_DIFFERENCE_CACHE_",
	"TELESRV_PROFILE_PHOTO_CACHE_",
	"TELESRV_BROADCAST_WORKER_",
	"TELESRV_RATING_",
	// Optional features that are simply off or default without them.
	"TELESRV_GEOIP_",
	"TELESRV_VENUE_SEARCH_",
	"TELESRV_MAP_TILE_",
	"TELESRV_ASR_",
}

var softKeys = map[string]bool{
	"TELESRV_CONTACT_SNAPSHOT_CACHE_MAX_VIEWERS": true,
	"TELESRV_DIALOG_LIST_SNAPSHOT_REDIS_TTL":     true,
	"TELESRV_UPDATE_REQUEST_TIMEOUT":             true,
	"TELESRV_STORAGE_USAGE_REFRESH_INTERVAL":     true,
	"TELESRV_VERIFICATION_NOTIFY_BATCH":          true,
	"TELESRV_VERIFICATION_NOTIFY_INTERVAL":       true,
	// Public, cosmetic links and names.
	"TELESRV_PUBLIC_SITE_URL":                   true,
	"TELESRV_PUBLIC_WEB_BASE_URL":               true,
	"TELESRV_PUBLIC_APP_NAME":                   true,
	"TELESRV_PUBLIC_DOWNLOAD_URL":               true,
	"TELESRV_PUBLIC_APP_SCHEME":                 true,
	"TELESRV_PUBLIC_APP_LINK_BASE":              true,
	"TELESRV_UPDATE_PUBLIC_URL":                 true,
	"TELESRV_UPDATE_SERVICE_URL":                true,
	"TELESRV_SPEECH_MODELS_BASE_URL":            true,
	"TELESRV_COLLECTIBLE_USERNAME_URL_TEMPLATE": true,
	"TELESRV_DEFAULT_COUNTRY_CODE":              true,
	"TELESRV_AUTOSUBSCRIBE_CHANNELS":            true,
	"TELESRV_PREMIUM_PROMO_HIDE":                true,
	"TELESRV_CHATBOT_KNOWLEDGE_MODE":            true,
}

// IsOptionalKey reports whether an invalid value for key makes the server fall
// back to the default rather than refuse to start.
func IsOptionalKey(key string) bool {
	if softKeys[key] {
		return true
	}
	for _, p := range softKeyPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

var envKeyInMessage = regexp.MustCompile(`TELESRV_[A-Z0-9_]*[A-Z0-9]`)

// IssueKey returns the first setting named in a validation message, "" if
// none -- what the admin panel highlights.
func IssueKey(message string) string {
	return envKeyInMessage.FindString(message)
}

// maskedKeyPrefix marks a key in an envSource as "treat as unset". It cannot
// collide with a real entry: readEnvFile only admits TELESRV_* names.
const maskedKeyPrefix = "\x00masked:"

func (e envSource) masked(key string) bool {
	_, ok := e[maskedKeyPrefix+key]
	return ok
}

func (e envSource) isSet(key string) bool {
	if _, ok := os.LookupEnv(key); ok {
		return true
	}
	_, ok := e[key]
	return ok
}

func (e envSource) clone() envSource {
	out := make(envSource, len(e)+4)
	for k, v := range e {
		out[k] = v
	}
	return out
}

// setKeys lists every TELESRV_* key the process environment or the file sets.
func (e envSource) setKeys() []string {
	seen := map[string]bool{}
	for k := range e {
		if strings.HasPrefix(k, "TELESRV_") {
			seen[k] = true
		}
	}
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "TELESRV_") {
			seen[k] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// loadResilient runs loadFromEnv, and when it fails on a setting it may skip,
// marks that setting unset and tries again, collecting what it skipped.
//
// Optional settings are always skipped. With keepGoing (the admin panel) the
// settings that stop the server are skipped too, except those essential(key)
// says the caller itself depends on; an error that names no setting then
// skips every non-essential setting at once. Without keepGoing the first such
// error is returned, exactly as before.
func loadResilient(fileEnv envSource, keepGoing bool, essential func(string) bool) (Config, []Issue, error) {
	env := fileEnv.clone()
	var issues []Issue
	mask := func(keys []string, problem string, blocking bool) {
		for _, k := range keys {
			env[maskedKeyPrefix+k] = ""
			issues = append(issues, Issue{Key: k, Problem: problem, Blocking: blocking})
		}
	}
	// Each round masks at least one more key, so this terminates; the bound
	// is only a guard.
	for round := 0; round < 512; round++ {
		cfg, err := loadFromEnv(env)
		if err == nil {
			return cfg, issues, nil
		}
		problem := err.Error()
		var candidates []string
		seen := map[string]bool{}
		for _, k := range envKeyInMessage.FindAllString(problem, -1) {
			if seen[k] || env.masked(k) || !env.isSet(k) {
				continue
			}
			seen[k] = true
			candidates = append(candidates, k)
		}
		allOptional := len(candidates) > 0
		for _, k := range candidates {
			if !IsOptionalKey(k) {
				allOptional = false
			}
		}
		switch {
		case allOptional:
			mask(candidates, problem, false)
		case !keepGoing:
			return Config{}, issues, err
		case len(candidates) > 0:
			// The first key named is the one at fault; others in the same
			// message are context ("... reuses TELESRV_ADMIN_API_TOKEN") and
			// are only set aside when the caller can do without them.
			if essential != nil && essential(candidates[0]) {
				return Config{}, issues, err
			}
			var skip []string
			for _, k := range candidates {
				if essential == nil || !essential(k) {
					skip = append(skip, k)
				}
			}
			mask(skip, problem, true)
		default:
			// Nothing named: set every non-essential key aside at once, so
			// the panel still gets the settings it needs.
			var rest []string
			for _, k := range env.setKeys() {
				if !env.masked(k) && (essential == nil || !essential(k)) {
					rest = append(rest, k)
				}
			}
			if len(rest) == 0 {
				return Config{}, issues, err
			}
			for _, k := range rest {
				env[maskedKeyPrefix+k] = ""
			}
			issues = append(issues, Issue{Problem: problem, Blocking: true})
		}
	}
	return Config{}, issues, errors.New("config: too many invalid settings")
}

// PanelLoad is what the admin panel gets from LoadForPanel.
type PanelLoad struct {
	// Config is usable for the panel's own needs. Settings listed in Issues
	// hold their defaults here, not the invalid values.
	Config Config
	// Issues lists every invalid setting: Blocking ones stop owpengram-server,
	// the others are ignored by it in favour of the default.
	Issues []Issue
}

// LoadForPanel loads the configuration the way the admin panel needs it: past
// any setting that would stop owpengram-server, so the panel can start and
// show it. It fails only when the env file cannot be read or when a key for
// which essential returns true is invalid.
func LoadForPanel(essential func(key string) bool) (PanelLoad, error) {
	fileEnv, err := loadConfigEnv()
	if err != nil {
		return PanelLoad{}, err
	}
	cfg, issues, err := loadResilient(fileEnv, true, essential)
	if err != nil {
		return PanelLoad{Issues: issues}, err
	}
	cfg.ConfigFile = configFilePath()
	cfg.Fallbacks = nonBlocking(issues)
	return PanelLoad{Config: cfg, Issues: issues}, nil
}

func nonBlocking(issues []Issue) []Issue {
	var out []Issue
	for _, i := range issues {
		if !i.Blocking {
			out = append(out, i)
		}
	}
	return out
}
