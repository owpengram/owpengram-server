package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// VerifyReport lists what Verify checked and what is wrong.
type VerifyReport struct {
	Manifest *Manifest
	Checked  []string // one line per artifact that passed
	Problems []string // missing, corrupt or inconsistent
	Warnings []string // not fatal
}

// OK reports whether the bundle passed.
func (r *VerifyReport) OK() bool { return len(r.Problems) == 0 }

// Verify re-hashes every file listed in SHA256SUMS, reads every archive to
// the end and cross-checks the file and byte counts against MANIFEST.json.
// The returned error is only for a bundle that cannot be read at all; a
// readable but damaged bundle comes back as Problems.
func Verify(bundle string) (*VerifyReport, error) {
	r := &VerifyReport{}
	info, err := os.Stat(bundle)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a backup folder", bundle)
	}
	sums, err := readSums(bundle)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", sumsName, err)
	}

	// 1. Every listed file is present and hashes right.
	names := make([]string, 0, len(sums))
	for n := range sums {
		names = append(names, n)
	}
	sort.Strings(names)
	hashOK := map[string]bool{}
	for _, n := range names {
		got, err := fileSHA256(filepath.Join(bundle, n))
		switch {
		case os.IsNotExist(err):
			r.Problems = append(r.Problems, fmt.Sprintf("%s: missing", n))
		case err != nil:
			r.Problems = append(r.Problems, fmt.Sprintf("%s: %v", n, err))
		case got != sums[n]:
			r.Problems = append(r.Problems, fmt.Sprintf("%s: checksum mismatch (corrupt or modified)", n))
		default:
			hashOK[n] = true
		}
	}
	if _, listed := sums[manifestName]; !listed {
		r.Problems = append(r.Problems, fmt.Sprintf("%s is not listed in %s", manifestName, sumsName))
	}
	entries, err := os.ReadDir(bundle)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() == sumsName {
			continue
		}
		if _, listed := sums[e.Name()]; !listed {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: not listed in %s (ignored)", e.Name(), sumsName))
		}
	}

	man, err := ReadManifest(bundle)
	if err != nil {
		r.Problems = append(r.Problems, err.Error())
		return r, nil
	}
	r.Manifest = man

	// 2. Every component is listed, matches the manifest and reads cleanly.
	for _, c := range man.Components {
		sum, listed := sums[c.Artifact]
		if !listed {
			r.Problems = append(r.Problems, fmt.Sprintf("%s: in the manifest but not in %s", c.Artifact, sumsName))
			continue
		}
		if sum != strings.ToLower(c.SHA256) {
			r.Problems = append(r.Problems, fmt.Sprintf("%s: manifest and %s disagree on the checksum", c.Artifact, sumsName))
			continue
		}
		if !hashOK[c.Artifact] {
			continue // already reported
		}
		if fi, err := os.Stat(filepath.Join(bundle, c.Artifact)); err == nil && fi.Size() != c.Size {
			r.Problems = append(r.Problems, fmt.Sprintf("%s: size %d, manifest says %d", c.Artifact, fi.Size(), c.Size))
			continue
		}
		problems := verifyComponent(bundle, man, c)
		if len(problems) > 0 {
			r.Problems = append(r.Problems, problems...)
			continue
		}
		r.Checked = append(r.Checked, fmt.Sprintf("%-16s %-8s %8d files %14d bytes", c.Artifact, c.Name, c.Files, c.Bytes))
	}
	for n := range sums {
		if n != manifestName && man.componentByArtifact(n) == nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: listed in %s but not in the manifest", n, sumsName))
		}
	}
	if man.component(ComponentPostgres) == nil {
		r.Warnings = append(r.Warnings, "the bundle has no database")
	}
	if man.component(ComponentConfig) == nil {
		r.Warnings = append(r.Warnings, "the bundle has no configuration (.env, keys)")
	}
	return r, nil
}

func (m *Manifest) componentByArtifact(artifact string) *Component {
	for i := range m.Components {
		if m.Components[i].Artifact == artifact {
			return &m.Components[i]
		}
	}
	return nil
}

func verifyComponent(bundle string, man *Manifest, c Component) []string {
	path := filepath.Join(bundle, c.Artifact)
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, c.Artifact+": "+fmt.Sprintf(format, args...))
	}

	if c.Format == "sql.gz" {
		n, tail, err := readGzipTail(path)
		if err != nil {
			bad("%v", err)
			return problems
		}
		if n != c.Bytes {
			bad("%d bytes of SQL, manifest says %d", n, c.Bytes)
		}
		if !bytes.Contains(tail, []byte(pgDumpCompleteMarker)) {
			bad("the dump is truncated (no %q at the end)", pgDumpCompleteMarker)
		}
		return problems
	}

	var gz bool
	switch c.Format {
	case "tar.gz":
		gz = true
	case "tar":
	default:
		bad("unknown format %q", c.Format)
		return problems
	}
	var files, size int64
	seen := map[string]bool{}
	err := walkArchive(path, gz, func(e archiveEntry, r io.Reader) error {
		seen[e.Name] = true
		if !e.Dir {
			n, err := io.Copy(io.Discard, r)
			if err != nil {
				return fmt.Errorf("%s: %w", e.Name, err)
			}
			if n != e.Size {
				return fmt.Errorf("%s: short member", e.Name)
			}
			files++
			size += n
		}
		return nil
	})
	if err != nil {
		bad("unreadable: %v", err)
		return problems
	}
	if files != c.Files {
		bad("%d files, manifest says %d", files, c.Files)
	}
	if size != c.Bytes {
		bad("%d bytes, manifest says %d", size, c.Bytes)
	}
	switch c.Name {
	case ComponentPostgres:
		for _, need := range []string{prefixPGData + "/PG_VERSION", prefixPGData + "/global/pg_control"} {
			if !seen[need] {
				bad("%s is missing: not a PostgreSQL data folder", need)
			}
		}
	case ComponentConfig:
		for _, cp := range man.ConfigPaths {
			if !seen[cp.Name] {
				bad("%s (%s) is missing", cp.Name, cp.Path)
			}
		}
	}
	return problems
}

// readGzipTail decompresses a whole gzip file and returns its length and the
// last few KiB.
func readGzipTail(path string) (int64, []byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return 0, nil, err
	}
	defer gzr.Close()
	t := &tailCounter{w: io.Discard}
	if _, err := io.Copy(t, gzr); err != nil {
		return 0, nil, err
	}
	return t.n, t.tail, nil
}
