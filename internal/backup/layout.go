package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"telesrv/internal/config"
	"telesrv/internal/embeddedpg"
)

// Layout is where one installation keeps the things a backup covers. It is
// resolved the way owpengram-ctl and config.Load resolve them: the process
// environment wins over .env, and relative paths are taken against Root.
type Layout struct {
	Root    string
	EnvFile string // <root>/.env

	PostgresMode string // config.PostgresModeEmbedded or config.PostgresModeExternal
	PGDir        string // TELESRV_EMBEDDED_POSTGRES_DIR: holds data/ and runtime/
	PGData       string // <PGDir>/data, the actual PGDATA
	PGCache      string // binaries cache next to PGDir, never backed up
	PGPort       int
	DSN          string // the database the server uses (embedded or external)

	BlobBackend    string // "localfs" or "s3"
	BlobDir        string
	BlobStagingDir string
	MapTileDir     string
	DataDir        string // <root>/data

	// Secrets are key files and folders that belong with .env in the config
	// archive (and are kept out of data.tar.gz).
	Secrets []string
}

// LookupFunc returns the value of an environment key, "" when unset.
type LookupFunc func(key string) string

// ReadEnvFile parses a .env file into key/value pairs the same way
// owpengram-ctl does (KEY=VALUE lines, # comments). A missing file is empty.
func ReadEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseEnv(data), nil
}

func parseEnv(data []byte) map[string]string {
	values := map[string]string{}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		values[strings.TrimSpace(line[:idx])] = strings.TrimSpace(line[idx+1:])
	}
	return values
}

// ResolveLayout reads root/.env and overlays the process environment (env,
// normally os.Getenv).
func ResolveLayout(root string, env LookupFunc) (*Layout, error) {
	fileValues, err := ReadEnvFile(filepath.Join(root, ".env"))
	if err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}
	return resolveLayoutFrom(root, fileValues, env)
}

func resolveLayoutFrom(root string, fileValues map[string]string, env LookupFunc) (*Layout, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	value := func(key string) string {
		if env != nil {
			if v := env(key); v != "" {
				return v
			}
		}
		return fileValues[key]
	}
	abs := func(p string) string {
		if p == "" {
			return ""
		}
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(root, filepath.FromSlash(p))
	}
	or := func(key, def string) string {
		if v := value(key); v != "" {
			return v
		}
		return def
	}

	l := &Layout{
		Root:    root,
		EnvFile: filepath.Join(root, ".env"),
		DataDir: filepath.Join(root, "data"),
	}
	l.PostgresMode = config.ResolvePostgresMode(value("TELESRV_POSTGRES_MODE"), value("TELESRV_EDITION"), value("TELESRV_POSTGRES_DSN"))
	l.PGDir = abs(or("TELESRV_EMBEDDED_POSTGRES_DIR", "data/postgres"))
	l.PGData = filepath.Join(l.PGDir, "data")
	l.PGCache = filepath.Join(filepath.Dir(l.PGDir), "pgcache")
	l.PGPort = embeddedpg.DefaultPort
	if v := value("TELESRV_EMBEDDED_POSTGRES_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 65535 {
			return nil, fmt.Errorf("TELESRV_EMBEDDED_POSTGRES_PORT %q is not a port", v)
		}
		l.PGPort = n
	}
	if l.PostgresMode == config.PostgresModeEmbedded {
		l.DSN = embeddedpg.DSN(l.PGPort)
	} else {
		l.DSN = value("TELESRV_POSTGRES_DSN")
	}

	l.BlobBackend = strings.ToLower(strings.TrimSpace(value("TELESRV_BLOB_BACKEND")))
	if l.BlobBackend == "" {
		if strings.TrimSpace(value("TELESRV_S3_ENDPOINT")) != "" {
			l.BlobBackend = "s3"
		} else {
			l.BlobBackend = "localfs"
		}
	}
	l.BlobDir = abs(or("TELESRV_BLOB_DIR", "data/blobs"))
	l.BlobStagingDir = abs(or("TELESRV_BLOB_STAGING_DIR", "data/blob-staging"))
	l.MapTileDir = abs(or("TELESRV_MAPTILE_CACHE_DIR", "data/maptiles"))

	l.Secrets = []string{
		abs(or("TELESRV_RSA_KEY", "data/server_rsa.pem")),
		abs(or("TELESRV_IDENTITY_DIR", "data/identity")),
		abs(or("TELESRV_TELEGRAM_LOGIN_SIGNING_KEYS_FILE", "data/telegram-login/signing-keys.json")),
		abs(or("TELESRV_TELEGRAM_LOGIN_CODE_KEYS_FILE", "data/telegram-login/code-keys.json")),
		abs(or("TELESRV_TELEGRAM_LOGIN_SECRET_PEPPER_FILE", "data/telegram-login/client-secret-pepper")),
	}
	return l, nil
}

// relTo returns p relative to base as a slash path, and false when p is not
// inside base (or is base itself).
func relTo(base, p string) (string, bool) {
	if p == "" {
		return "", false
	}
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

// displayPath is p relative to root when inside it (slash form), else p.
func displayPath(root, p string) string {
	if rel, ok := relTo(root, p); ok {
		return rel
	}
	return p
}

// underAny reports whether slash path rel equals or lies under one of prefixes.
func underAny(rel string, prefixes []string) bool {
	for _, p := range prefixes {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}

// isRestoreLeftover matches the names restore leaves next to what it replaced.
func isRestoreLeftover(rel string) bool {
	base := rel
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		base = rel[i+1:]
	}
	return strings.Contains(base, ".pre-restore-") || strings.Contains(base, ".restoring-")
}
