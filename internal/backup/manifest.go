package backup

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// FormatVersion identifies the bundle layout; verify and restore refuse other
// values.
const FormatVersion = "owpengram-backup/1"

const (
	manifestName = "MANIFEST.json"
	sumsName     = "SHA256SUMS"

	artifactPGData = "postgres.tar.gz"
	artifactPGDump = "postgres.sql.gz"
	artifactMedia  = "media.tar"
	artifactData   = "data.tar.gz"
	artifactConfig = "config.tar.gz"

	// Top-level folders inside the archives.
	prefixPGData = "pgdata"
	prefixMedia  = "blobs"
	prefixData   = "data"

	// pg_dump's last line of a complete plain dump.
	pgDumpCompleteMarker = "-- PostgreSQL database dump complete"
)

// Component kinds.
const (
	ComponentPostgres = "postgres"
	ComponentMedia    = "media"
	ComponentData     = "data"
	ComponentConfig   = "config"
)

// Manifest is MANIFEST.json.
type Manifest struct {
	Format      string       `json:"format"`
	CreatedAt   time.Time    `json:"created_at"`
	Tool        ToolInfo     `json:"tool"`
	Host        string       `json:"host,omitempty"`
	OS          string       `json:"os"`
	Arch        string       `json:"arch"`
	Postgres    PostgresInfo `json:"postgres"`
	BlobBackend string       `json:"blob_backend"`
	Components  []Component  `json:"components"`
	// ConfigPaths maps the members of config.tar.gz back to where they live:
	// Path is relative to the install root (slash form) or absolute.
	ConfigPaths []ConfigPath `json:"config_paths,omitempty"`
	Notes       []string     `json:"notes,omitempty"`
}

// ToolInfo identifies the binary that wrote the bundle.
type ToolInfo struct {
	Release   string `json:"release"`
	Commit    string `json:"commit,omitempty"`
	GoVersion string `json:"go_version"`
}

// PostgresInfo describes the database part.
type PostgresInfo struct {
	Mode          string `json:"mode"` // embedded | external
	ServerVersion string `json:"server_version,omitempty"`
	// SchemaVersion is golang-migrate's schema_migrations.version at backup
	// time; nil when it could not be read.
	SchemaVersion *int64 `json:"schema_version,omitempty"`
	SchemaDirty   *bool  `json:"schema_dirty,omitempty"`
	// DBOfflineSeconds is how long the server and the embedded PostgreSQL
	// were stopped for the cold copy (embedded mode only).
	DBOfflineSeconds float64 `json:"db_offline_seconds,omitempty"`
	SupervisorHeld   bool    `json:"supervisor_held,omitempty"`
}

// Component is one artifact of the bundle.
type Component struct {
	Name     string `json:"name"`
	Artifact string `json:"artifact"`
	Format   string `json:"format"` // tar, tar.gz, sql.gz
	Source   string `json:"source"`
	Files    int64  `json:"files"`
	Bytes    int64  `json:"bytes"`             // uncompressed payload bytes
	Skipped  int64  `json:"skipped,omitempty"` // symlinks, special or vanished files
	Size     int64  `json:"size"`              // artifact size on disk
	SHA256   string `json:"sha256"`
}

// ConfigPath is one member (file or folder) of config.tar.gz.
type ConfigPath struct {
	Name string `json:"name"` // member name in the archive
	Path string `json:"path"` // relative to root (slash form) or absolute
	Dir  bool   `json:"dir,omitempty"`
}

func (m *Manifest) component(name string) *Component {
	for i := range m.Components {
		if m.Components[i].Name == name {
			return &m.Components[i]
		}
	}
	return nil
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeSecretFile(path, data)
}

// writeSecretFile creates path (which must not exist) with mode 0600.
func writeSecretFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ReadManifest loads and sanity-checks bundle/MANIFEST.json.
func ReadManifest(bundle string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(bundle, manifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", manifestName, err)
	}
	if m.Format != FormatVersion {
		return nil, fmt.Errorf("%s: unsupported format %q (want %q)", manifestName, m.Format, FormatVersion)
	}
	for _, c := range m.Components {
		if c.Artifact == "" || c.Artifact != filepath.Base(c.Artifact) || strings.ContainsAny(c.Artifact, `/\:`) {
			return nil, fmt.Errorf("%s: bad artifact name %q", manifestName, c.Artifact)
		}
	}
	for _, cp := range m.ConfigPaths {
		if _, err := safeEntryName(cp.Name); err != nil {
			return nil, fmt.Errorf("%s: config path: %w", manifestName, err)
		}
		if cp.Path == "" {
			return nil, fmt.Errorf("%s: config path %q has no destination", manifestName, cp.Name)
		}
		if !filepath.IsAbs(cp.Path) && !isAbsAnyOS(cp.Path) {
			if _, err := safeEntryName(cp.Path); err != nil {
				return nil, fmt.Errorf("%s: config path destination: %w", manifestName, err)
			}
		}
	}
	return &m, nil
}

// isAbsAnyOS recognises absolute paths of either OS family, so a manifest
// written on Linux is not misread as root-relative on Windows (and back).
func isAbsAnyOS(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// writeSums writes SHA256SUMS in sha256sum(1) text format for names (sorted).
func writeSums(bundle string, sums map[string]string) error {
	names := make([]string, 0, len(sums))
	for n := range sums {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s  %s\n", sums[n], n)
	}
	return writeSecretFile(filepath.Join(bundle, sumsName), []byte(b.String()))
}

var sumLine = regexp.MustCompile(`^([0-9a-fA-F]{64}) [ *](.+)$`)

// readSums parses SHA256SUMS. Both the text ("  ") and binary (" *") markers
// of sha256sum(1) are accepted.
func readSums(bundle string) (map[string]string, error) {
	f, err := os.Open(filepath.Join(bundle, sumsName))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sums := map[string]string{}
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			continue
		}
		mm := sumLine.FindStringSubmatch(line)
		if mm == nil {
			return nil, fmt.Errorf("%s:%d: malformed line", sumsName, lineNo)
		}
		name := mm[2]
		if name != filepath.Base(name) || strings.ContainsAny(name, `/\:`) {
			return nil, fmt.Errorf("%s:%d: unexpected path %q", sumsName, lineNo, name)
		}
		sums[name] = strings.ToLower(mm[1])
	}
	return sums, sc.Err()
}
