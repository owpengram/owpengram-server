package main

import (
	"bytes"
	"flag"
	"io"
	"strings"
	"testing"
)

func TestParseArgsInterspersed(t *testing.T) {
	for _, args := range [][]string{
		{"BUNDLE", "--force"},
		{"--force", "BUNDLE"},
		{"-force", "BUNDLE"},
	} {
		fs := flag.NewFlagSet("restore", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		force := fs.Bool("force", false, "")
		rest, err := parseArgs(fs, args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !*force || len(rest) != 1 || rest[0] != "BUNDLE" {
			t.Errorf("%v: force=%v rest=%v", args, *force, rest)
		}
	}

	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	out := fs.String("out", "", "")
	noMedia := fs.Bool("no-media", false, "")
	rest, err := parseArgs(fs, []string{"--out", `C:\backups`, "--no-media"})
	if err != nil || *out != `C:\backups` || !*noMedia || len(rest) != 0 {
		t.Fatalf("out=%q noMedia=%v rest=%v err=%v", *out, *noMedia, rest, err)
	}

	fs = flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if _, err := parseArgs(fs, []string{"--bogus"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func TestLinePrefixer(t *testing.T) {
	var b bytes.Buffer
	w := prefixed(&b)
	io.WriteString(w, "one\ntwo\n")
	io.WriteString(w, "three\n")
	if got := b.String(); got != "  ... one\n  ... two\n  ... three\n" {
		t.Fatalf("got %q", got)
	}
	if strings.Count(b.String(), "...") != 3 {
		t.Fatal("prefix count")
	}
}
