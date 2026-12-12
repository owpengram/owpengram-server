package procctl

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"telesrv/internal/config"
)

// envBackupPrefix names the copy MigrateEnv keeps of an .env before it
// rewrites it: .env.pre-migrate-<YYYYMMDD-HHMMSS>, next to .env (ignored by
// git via .env.*), the same "<name>.pre-<what>-<time>" form restore uses.
const envBackupPrefix = ".env.pre-migrate-"

func (m *Manager) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// MigrateEnv applies config.MigrateEnvText to .env (today: the retired
// single-tier upload cap becomes TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT /
// _PREMIUM). It is one-time and idempotent: when nothing is pending it does
// not touch the file. Before rewriting it copies the current .env to
// .env.pre-migrate-<time> (0600, it holds secrets), then replaces .env
// atomically. Only the migrated lines change; every other line keeps its
// bytes. Each change is logged, and returned, as one note.
//
// owpengram-ctl runs it at startup (BootstrapEnv), before the server reads
// .env, and WriteEnvValues runs it before every save -- the save rebuilds
// .env from .env.example, which no longer has the old key, so without this
// a save from the panel would silently drop the old value.
func (m *Manager) MigrateEnv() ([]string, error) {
	envPath := filepath.Join(m.Root, ".env")
	data, err := os.ReadFile(envPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}
	res := config.MigrateEnvText(string(data))
	if !res.Changed {
		return nil, nil
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(envPath); err == nil {
		mode = info.Mode().Perm()
	}
	backup, err := writeEnvBackup(m.Root, data)
	if err != nil {
		return nil, err
	}
	tmpPath := envPath + ".migrating"
	if err := os.WriteFile(tmpPath, []byte(res.Text), mode); err != nil {
		return nil, fmt.Errorf("write migrated .env: %w", err)
	}
	if err := os.Rename(tmpPath, envPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("replace .env: %w", err)
	}
	notes := append(res.Notes, "previous .env kept as "+filepath.Base(backup))
	for _, note := range notes {
		m.logf(".env migration: %s", note)
	}
	return notes, nil
}

// writeEnvBackup stores data as a new .env.pre-migrate-<time> file in root;
// it never overwrites an earlier backup.
func writeEnvBackup(root string, data []byte) (string, error) {
	base := filepath.Join(root, envBackupPrefix+time.Now().Format("20060102-150405"))
	for i := 0; i < 100; i++ {
		path := base
		if i > 0 {
			path = fmt.Sprintf("%s-%d", base, i)
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("back up .env: %w", err)
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return "", fmt.Errorf("back up .env: %w", err)
		}
		if err := f.Close(); err != nil {
			return "", fmt.Errorf("back up .env: %w", err)
		}
		return path, nil
	}
	return "", fmt.Errorf("back up .env: too many backups named %s*", filepath.Base(base))
}
