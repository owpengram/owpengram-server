package procctl

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"telesrv/internal/updatecheck"
	"telesrv/internal/version"
)

// Updating an install made from a release archive (no go.mod, no git
// checkout): download the newest published archive for this OS/arch,
// check it against the SHA-256 digest GitHub publishes for the asset,
// unpack it to a staging directory and copy only the files a release ships
// over the install. .env, the database and every other file under data/
// are never touched.

const (
	// maxReleaseArchiveBytes bounds one download; current archives are
	// ~250 MB (they carry embedded PostgreSQL).
	maxReleaseArchiveBytes = 1 << 30
	// maxReleaseEntryBytes bounds one unpacked file.
	maxReleaseEntryBytes = 1 << 30
	releaseMetaBodyLimit = 1 << 20
	releaseUpdateDirName = "server-update"
)

// Bounds on every request to GitHub, so an offline server answers "can't
// reach GitHub" instead of leaving the admin panel's check spinning. Vars,
// not consts, only so tests can shorten them.
var (
	// releaseCheckTimeout bounds one latest-release query (DNS, connect,
	// TLS and the JSON answer together).
	releaseCheckTimeout = 20 * time.Second
	// releaseDownloadHeaderTimeout bounds the wait for the archive
	// download to start answering; the transfer itself has the overall
	// releaseDownloadTimeout (archives are ~250 MB).
	releaseDownloadHeaderTimeout = 30 * time.Second
	releaseDownloadTimeout       = 30 * time.Minute
)

// ErrGitHubUnreachable is returned when an update check or release download
// cannot get an answer from GitHub at all: no network, DNS failure, a
// timeout, or a GitHub server error. The admin panel shows it as "Can't
// reach GitHub to check for updates".
var ErrGitHubUnreachable = errors.New("can't reach GitHub")

var releaseTagRe = regexp.MustCompile(`^[Oo](\d+(?:\.\d+)?)$`)

// releaseManagedPaths are the archive-relative paths an update replaces.
// A directory entry (trailing "/") replaces every file under it that the
// archive carries; files only present in the install are kept.
var releaseManagedPaths = []string{
	"bin/",
	"owpengram-ctl",
	"owpengram-ctl.exe",
	".env.example",
	"README.md",
	"start.sh",
	"start.bat",
	"deploy/docker-compose.yml",
	"data/langpack/",
	"data/system-pack/",
	"data/premium-promo/",
	"data/pgcache/",
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		Digest             string `json:"digest"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// releaseArchiveName is the asset build-release.sh produces for one target.
func releaseArchiveName(tag, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("owpengram-server-%s-%s-%s%s", tag, goos, goarch, ext)
}

// UpdateFromRelease installs the newest published server release over an
// archive install. It returns a human-readable log; when this build is
// already the newest release it changes nothing and says so.
func (m *Manager) UpdateFromRelease(ctx context.Context) (string, error) {
	var log strings.Builder
	release, err := m.fetchLatestRelease(ctx)
	if err != nil {
		return "", err
	}
	match := releaseTagRe.FindStringSubmatch(release.TagName)
	if release.Draft || release.Prerelease || match == nil {
		return "", fmt.Errorf("latest release %q is not a published O-release", release.TagName)
	}
	latest := "O" + match[1]
	current := version.Release
	fmt.Fprintf(&log, "installed %s, latest published %s\n", current, latest)
	if !version.Newer(latest, current) {
		log.WriteString("already up to date -- nothing to install\n")
		return log.String(), ErrAlreadyUpToDate
	}

	name := releaseArchiveName(release.TagName, runtime.GOOS, runtime.GOARCH)
	var url, digest string
	var size int64
	for _, a := range release.Assets {
		if a.Name == name {
			url, digest, size = a.BrowserDownloadURL, a.Digest, a.Size
			break
		}
	}
	if url == "" {
		return log.String(), fmt.Errorf("release %s has no %s archive", release.TagName, name)
	}
	wantSum, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || len(wantSum) != sha256.Size*2 {
		return log.String(), fmt.Errorf("release asset %s has no sha256 digest to verify against", name)
	}
	if size <= 0 || size > maxReleaseArchiveBytes {
		return log.String(), fmt.Errorf("release asset %s has an unexpected size %d", name, size)
	}

	workDir := filepath.Join(m.Root, "data", releaseUpdateDirName)
	if err := os.RemoveAll(workDir); err != nil {
		return log.String(), fmt.Errorf("clear %s: %w", workDir, err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return log.String(), fmt.Errorf("create %s: %w", workDir, err)
	}
	defer os.RemoveAll(workDir)

	archivePath := filepath.Join(workDir, name)
	fmt.Fprintf(&log, "downloading %s (%d MB)\n", name, size>>20)
	if err := m.downloadVerified(ctx, url, archivePath, wantSum); err != nil {
		return log.String(), err
	}
	log.WriteString("sha256 verified\n")

	stage := filepath.Join(workDir, "staging")
	if strings.HasSuffix(name, ".zip") {
		err = unpackZip(archivePath, stage)
	} else {
		err = unpackTarGz(archivePath, stage)
	}
	if err != nil {
		return log.String(), fmt.Errorf("unpack %s: %w", name, err)
	}
	// build-release.sh packs everything under one top-level directory.
	top := filepath.Join(stage, strings.TrimSuffix(strings.TrimSuffix(name, ".zip"), ".tar.gz"))
	if _, err := os.Stat(filepath.Join(top, "bin")); err != nil {
		return log.String(), fmt.Errorf("archive %s has no bin/ directory", name)
	}
	installed, err := installReleaseFiles(top, m.Root)
	if err != nil {
		return log.String(), err
	}
	fmt.Fprintf(&log, "installed %d files from %s\n", installed, latest)
	return log.String(), nil
}

// IsArchiveInstall reports whether this install came from a release
// archive (no Go module checked out), i.e. Update installs releases instead
// of pulling commits.
func (m *Manager) IsArchiveInstall() bool { return !m.hasSourceTree() }

// CheckRelease asks GitHub for the newest published release and reports it
// together with whether it is newer than the running build.
func (m *Manager) CheckRelease(ctx context.Context) (latest string, available bool, err error) {
	release, err := m.fetchLatestRelease(ctx)
	if err != nil {
		return "", false, err
	}
	match := releaseTagRe.FindStringSubmatch(release.TagName)
	if release.Draft || release.Prerelease || match == nil {
		return "", false, nil
	}
	latest = "O" + match[1]
	return latest, version.Newer(latest, version.Release), nil
}

// ErrAlreadyUpToDate is returned by Update for an archive install that
// already runs the newest release: nothing was changed and nothing needs
// restarting.
var ErrAlreadyUpToDate = errors.New("already up to date")

func (m *Manager) fetchLatestRelease(ctx context.Context) (githubRelease, error) {
	url := m.ReleaseURL
	if url == "" {
		url = updatecheck.DefaultURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "owpengram-server/"+version.Release)
	resp, err := (&http.Client{Timeout: releaseCheckTimeout}).Do(req)
	if err != nil {
		return githubRelease{}, fmt.Errorf("%w: fetch latest release: %v", ErrGitHubUnreachable, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return githubRelease{}, fmt.Errorf("fetch latest release: GitHub answered HTTP %d (rate limit, try again in an hour)", resp.StatusCode)
	case resp.StatusCode >= 500:
		return githubRelease{}, fmt.Errorf("%w: fetch latest release: HTTP %d", ErrGitHubUnreachable, resp.StatusCode)
	default:
		return githubRelease{}, fmt.Errorf("fetch latest release: HTTP %d", resp.StatusCode)
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, releaseMetaBodyLimit)).Decode(&release); err != nil {
		if isNetworkTimeout(err) {
			return githubRelease{}, fmt.Errorf("%w: read latest release: %v", ErrGitHubUnreachable, err)
		}
		return githubRelease{}, fmt.Errorf("decode latest release: %w", err)
	}
	return release, nil
}

// isNetworkTimeout reports a read that stopped because a deadline passed.
func isNetworkTimeout(err error) bool {
	var netErr interface{ Timeout() bool }
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
}

// releaseDownloadClient fetches a release archive: the overall
// releaseDownloadTimeout, and a stalled server is given up on after
// releaseDownloadHeaderTimeout instead of holding the update for half an hour.
func releaseDownloadClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = releaseDownloadHeaderTimeout
	return &http.Client{Timeout: releaseDownloadTimeout, Transport: transport}
}

func (m *Manager) downloadVerified(ctx context.Context, url, dst, wantSum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "owpengram-server/"+version.Release)
	resp, err := releaseDownloadClient().Do(req)
	if err != nil {
		return fmt.Errorf("%w: download release: %v", ErrGitHubUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download release: HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxReleaseArchiveBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download release: %w", err)
	}
	if n > maxReleaseArchiveBytes {
		return fmt.Errorf("download release: archive larger than %d bytes", maxReleaseArchiveBytes)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSum) {
		return fmt.Errorf("download release: sha256 mismatch (got %s, want %s)", got, wantSum)
	}
	return nil
}

// safeJoin resolves an archive entry name under dir, refusing absolute
// paths and any ".." escape.
func safeJoin(dir, name string) (string, error) {
	clean := path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if clean == "." || strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || filepath.VolumeName(clean) != "" {
		return "", fmt.Errorf("unsafe archive entry %q", name)
	}
	return filepath.Join(dir, filepath.FromSlash(clean)), nil
}

func writeEntry(dst string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, maxReleaseEntryBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxReleaseEntryBytes {
		err = fmt.Errorf("archive entry %s is too large", filepath.Base(dst))
	}
	return err
}

func unpackZip(archive, dir string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		dst, err := safeJoin(dir, f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeEntry(dst, rc, 0o755)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func unpackTarGz(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		dst, err := safeJoin(dir, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			if err := writeEntry(dst, tr, mode); err != nil {
				return err
			}
		}
		// links and other entry types are never part of a release
	}
}

// installReleaseFiles copies the managed paths from an unpacked release
// into root and returns how many files it replaced or added.
func installReleaseFiles(src, root string) (int, error) {
	count := 0
	for _, managed := range releaseManagedPaths {
		from := filepath.Join(src, filepath.FromSlash(strings.TrimSuffix(managed, "/")))
		info, err := os.Stat(from)
		if errors.Is(err, os.ErrNotExist) {
			continue // e.g. start.bat in a linux archive
		}
		if err != nil {
			return count, err
		}
		if !info.IsDir() {
			if err := replaceFile(from, filepath.Join(root, filepath.FromSlash(managed)), info.Mode()); err != nil {
				return count, err
			}
			count++
			continue
		}
		err = filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			if err := replaceFile(p, filepath.Join(root, rel), fi.Mode()); err != nil {
				return err
			}
			count++
			return nil
		})
		if err != nil {
			return count, err
		}
	}
	return count, nil
}

// replaceFile puts src at dst. The new file is written next to dst first and
// then renamed over it; a running executable (the supervisor's own
// owpengram-ctl, or a binary Windows still holds) is moved aside to
// "<name>.old" first, which Windows allows for a running image.
func replaceFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	if err := writeEntry(tmp, in, mode.Perm()|0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err == nil {
		return nil
	}
	old := dst + ".old"
	_ = os.Remove(old)
	if err := os.Rename(dst, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(tmp)
		return fmt.Errorf("move aside %s: %w", filepath.Base(dst), err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Rename(old, dst)
		_ = os.Remove(tmp)
		return fmt.Errorf("install %s: %w", filepath.Base(dst), err)
	}
	return nil
}
