package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"telesrv/internal/backup"
	"telesrv/internal/procctl"
)

// startDir is the working directory owpengram-ctl was started in, before it
// changed into the root.
var startDir string

// userPath resolves a command-line path against startDir.
func userPath(p string) string {
	if p == "" || filepath.IsAbs(p) || startDir == "" {
		return p
	}
	return filepath.Join(startDir, p)
}

// parseArgs parses flags that may come before or after the positional
// arguments (`restore BUNDLE --force` as well as `restore --force BUNDLE`).
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func newFlagSet(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: owpengram-ctl %s\n", usage)
		fs.PrintDefaults()
	}
	return fs
}

func cmdBackup(ctx context.Context, m *procctl.Manager, args []string) error {
	fs := newFlagSet("backup", "backup [--out DIR] [--no-media]")
	out := fs.String("out", "", "folder to write the bundle into (default <root>/backups)")
	noMedia := fs.Bool("no-media", false, "leave local media (data/blobs) out of the bundle")
	rest, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		fs.Usage()
		return fmt.Errorf("unexpected argument %q", rest[0])
	}
	res, err := backup.Backup(ctx, backup.Options{
		Root:    m.Root,
		OutDir:  userPath(*out),
		NoMedia: *noMedia,
		Hold:    m.Hold,
		Log:     prefixed(os.Stdout),
	})
	if err != nil {
		return err
	}
	man := res.Manifest
	fmt.Println()
	fmt.Printf("Backup written to %s\n", res.Bundle)
	for _, c := range man.Components {
		fmt.Printf("  %-16s %8d files %14d bytes  (%s)\n", c.Artifact, c.Files, c.Bytes, c.Source)
	}
	if v := man.Postgres.SchemaVersion; v != nil {
		fmt.Printf("  schema version   %d\n", *v)
	}
	if man.Postgres.SupervisorHeld {
		fmt.Printf("  database offline %.1fs\n", man.Postgres.DBOfflineSeconds)
	}
	for _, n := range man.Notes {
		fmt.Printf("  note: %s\n", n)
	}
	fmt.Println()
	fmt.Println("WARNING: the bundle contains secrets (.env with passwords and API keys,")
	fmt.Println("the server's private keys, and the whole database). Keep it private,")
	fmt.Println("encrypt it before copying it off this machine, and never publish it.")
	return nil
}

func cmdVerify(args []string) error {
	fs := newFlagSet("verify", "verify BUNDLE")
	rest, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		fs.Usage()
		return fmt.Errorf("verify needs exactly one bundle folder")
	}
	rep, err := backup.Verify(userPath(rest[0]))
	if err != nil {
		return err
	}
	for _, line := range rep.Checked {
		fmt.Printf("ok       %s\n", line)
	}
	for _, w := range rep.Warnings {
		fmt.Printf("warning  %s\n", w)
	}
	for _, p := range rep.Problems {
		fmt.Printf("FAILED   %s\n", p)
	}
	if !rep.OK() {
		return fmt.Errorf("%s: %d problem(s)", rest[0], len(rep.Problems))
	}
	if man := rep.Manifest; man != nil {
		fmt.Printf("\nBundle OK: created %s by %s, PostgreSQL %s", man.CreatedAt.Format("2006-01-02 15:04:05 MST"), man.Tool.Release, man.Postgres.Mode)
		if v := man.Postgres.SchemaVersion; v != nil {
			fmt.Printf(", schema %d", *v)
		}
		fmt.Println(".")
	}
	return nil
}

func cmdRestore(ctx context.Context, m *procctl.Manager, args []string) error {
	fs := newFlagSet("restore", "restore BUNDLE [--force]")
	force := fs.Bool("force", false, "restore over existing data, moving it aside to *.pre-restore-<time> (never deleted)")
	rest, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		fs.Usage()
		return fmt.Errorf("restore needs exactly one bundle folder")
	}
	res, err := backup.Restore(ctx, backup.RestoreOptions{
		Root:   m.Root,
		Bundle: userPath(rest[0]),
		Force:  *force,
		SupervisorRunning: func() bool {
			st := m.Status()
			return st.CtlAlive || st.ServerAlive || st.AdminAlive
		},
		Log: prefixed(os.Stdout),
	})
	var conflict *backup.ConflictError
	if errors.As(err, &conflict) {
		return err
	}
	if res != nil {
		for _, line := range res.Restored {
			fmt.Printf("restored  %s\n", line)
		}
		if len(res.MovedAside) > 0 {
			fmt.Println("\nMoved aside (delete them yourself once the restored server works):")
			for _, p := range res.MovedAside {
				fmt.Printf("  %s\n", p)
			}
		}
		for _, n := range res.Notes {
			fmt.Printf("note: %s\n", n)
		}
	}
	if err != nil {
		return err
	}
	fmt.Println("\nRestore finished. Start the server with `owpengram-ctl` (or your pm2/systemd unit);")
	fmt.Println("it applies any newer database migrations on start.")
	return nil
}

// prefixed indents progress lines so they stand apart from the summary.
func prefixed(w io.Writer) io.Writer { return &linePrefixer{w: w, prefix: "  ... "} }

type linePrefixer struct {
	w      io.Writer
	prefix string
}

func (l *linePrefixer) Write(p []byte) (int, error) {
	for _, line := range strings.SplitAfter(string(p), "\n") {
		if line == "" {
			continue
		}
		if _, err := io.WriteString(l.w, l.prefix+line); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}
