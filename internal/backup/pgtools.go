package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func lookPath(file string) (string, error) { return exec.LookPath(file) }

// passwordKV matches password=... in a key/value DSN (quoted or bare).
var passwordKV = regexp.MustCompile(`(?i)(^|\s)password\s*=\s*('(?:[^'\\]|\\.)*'|\S*)`)

// splitPassword removes the password from dsn so it does not show up in the
// process list; it is handed to pg_dump/psql through PGPASSWORD instead.
func splitPassword(dsn string) (string, string) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil || u.User == nil {
			return dsn, ""
		}
		pw, ok := u.User.Password()
		if !ok {
			return dsn, ""
		}
		u.User = url.User(u.User.Username())
		return u.String(), pw
	}
	m := passwordKV.FindStringSubmatch(dsn)
	if m == nil {
		return dsn, ""
	}
	pw := m[2]
	if strings.HasPrefix(pw, "'") && strings.HasSuffix(pw, "'") && len(pw) >= 2 {
		pw = strings.NewReplacer(`\'`, `'`, `\\`, `\`).Replace(pw[1 : len(pw)-1])
	}
	return strings.TrimSpace(passwordKV.ReplaceAllString(dsn, "")), pw
}

// redactDSN is dsn without its password, for logs and the manifest.
func redactDSN(dsn string) string {
	clean, _ := splitPassword(dsn)
	return clean
}

func pgEnv(password string) []string {
	env := os.Environ()
	if password != "" {
		env = append(env, "PGPASSWORD="+password)
	}
	return env
}

// runPGDump streams `pg_dump` plain SQL through gzip into dst.
func runPGDump(ctx context.Context, pgDump, dsn, dst string) (archiveStats, string, error) {
	var stats archiveStats
	conn, pw := splitPassword(dsn)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return stats, "", err
	}
	hasher := sha256.New()
	gzw := gzip.NewWriter(io.MultiWriter(out, hasher))
	counter := &tailCounter{w: gzw}

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, pgDump,
		"--format=plain", "--clean", "--if-exists", "--no-owner", "--no-privileges",
		"--dbname="+conn)
	cmd.Env = pgEnv(pw)
	cmd.Stdout = counter
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	closeErr := gzw.Close()
	if runErr == nil && closeErr == nil {
		closeErr = out.Sync()
	}
	if err := out.Close(); closeErr == nil {
		closeErr = err
	}
	if runErr != nil {
		_ = os.Remove(dst)
		return stats, "", fmt.Errorf("pg_dump failed: %v: %s", runErr, strings.TrimSpace(stderr.String()))
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return stats, "", closeErr
	}
	if !strings.Contains(string(counter.tail), pgDumpCompleteMarker) {
		_ = os.Remove(dst)
		return stats, "", fmt.Errorf("pg_dump output is incomplete (no %q at the end)", pgDumpCompleteMarker)
	}
	stats.Bytes = counter.n
	stats.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	return stats, dumpServerVersion(counter.head), nil
}

// tailCounter counts bytes and keeps the first and last few KiB written.
type tailCounter struct {
	w    io.Writer
	n    int64
	head []byte
	tail []byte
}

const keepBytes = 4096

func (t *tailCounter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	t.n += int64(n)
	if len(t.head) < keepBytes {
		k := keepBytes - len(t.head)
		if k > n {
			k = n
		}
		t.head = append(t.head, p[:k]...)
	}
	t.tail = append(t.tail, p[:n]...)
	if len(t.tail) > keepBytes {
		t.tail = append([]byte(nil), t.tail[len(t.tail)-keepBytes:]...)
	}
	return n, err
}

var dumpedFrom = regexp.MustCompile(`-- Dumped from database version (\S+)`)

func dumpServerVersion(head []byte) string {
	if m := dumpedFrom.FindSubmatch(head); m != nil {
		return string(m[1])
	}
	return ""
}

// runPSQL feeds a gzip'd plain SQL dump to psql in one transaction.
func runPSQL(ctx context.Context, psql, dsn, dumpFile string) error {
	conn, pw := splitPassword(dsn)
	f, err := os.Open(dumpFile)
	if err != nil {
		return err
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(dumpFile), err)
	}
	defer gzr.Close()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, psql,
		"-X", "-q", "-v", "ON_ERROR_STOP=1", "--single-transaction",
		"--dbname="+conn, "-f", "-")
	cmd.Env = pgEnv(pw)
	cmd.Stdin = gzr
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("psql failed: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
