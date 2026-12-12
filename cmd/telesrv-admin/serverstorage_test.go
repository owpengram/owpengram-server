package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/config"
	"telesrv/internal/procctl"
)

func newStorageTestServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	return &server{cfg: uiConfig{RepoRoot: dir}, serverCtl: procctl.NewManager(dir)}
}

func TestStorageEnvValuesEmbeddedLocalDisk(t *testing.T) {
	s := newStorageTestServer(t)
	values, err := s.storageEnvValues(context.Background(), storageSettings{PostgresMode: "embedded", BlobBackend: "localfs"})
	if err != nil {
		t.Fatalf("storageEnvValues: %v", err)
	}
	for key, want := range map[string]string{
		"TELESRV_POSTGRES_MODE":         "embedded",
		"TELESRV_EMBEDDED_POSTGRES_DIR": "data/postgres",
		"TELESRV_POSTGRES_DSN":          "",
		"TELESRV_BLOB_BACKEND":          "localfs",
		"TELESRV_BLOB_DIR":              "data/blobs",
	} {
		if got, ok := values[key]; !ok || got != want {
			t.Errorf("%s = %q (set=%v), want %q", key, got, ok, want)
		}
	}
}

func TestStorageEnvValuesRejectsIncompleteChoices(t *testing.T) {
	s := newStorageTestServer(t)
	for name, in := range map[string]storageSettings{
		"no database choice":    {BlobBackend: "localfs"},
		"external without dsn":  {PostgresMode: "external", BlobBackend: "localfs"},
		"no media choice":       {PostgresMode: "embedded"},
		"s3 endpoint scheme":    {PostgresMode: "embedded", BlobBackend: "s3", S3Endpoint: "http://minio:9000", S3Bucket: "b", S3AccessKeyID: "a", S3SecretAccessKey: "s"},
		"s3 without bucket":     {PostgresMode: "embedded", BlobBackend: "s3", S3Endpoint: "minio:9000", S3AccessKeyID: "a", S3SecretAccessKey: "s"},
		"s3 without credential": {PostgresMode: "embedded", BlobBackend: "s3", S3Endpoint: "minio:9000", S3Bucket: "b"},
	} {
		if _, err := s.storageEnvValues(context.Background(), in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMaskDSNPassword(t *testing.T) {
	got := maskDSNPassword("postgres://owpengram:secret@127.0.0.1:5432/owpengram?sslmode=disable")
	if strings.Contains(got, "secret") || !strings.Contains(got, "owpengram") {
		t.Fatalf("masked DSN = %q", got)
	}
}

func TestCheckUploadLimitValues(t *testing.T) {
	stored := map[string]string{
		config.UploadMaxFileBytesDefaultKey: "268435456",
		config.UploadMaxFileBytesPremiumKey: "1073741824",
	}
	fromEnv := func(key string) string { return stored[key] }
	none := func(string) string { return "" }
	for _, tc := range []struct {
		name    string
		values  map[string]string
		stored  func(string) string
		wantErr string
	}{
		{"save without upload keys", map[string]string{"TELESRV_STORAGE_MAX_TOTAL_BYTES": "0"}, fromEnv, ""},
		{"both valid", map[string]string{config.UploadMaxFileBytesDefaultKey: "524288", config.UploadMaxFileBytesPremiumKey: "4194304000"}, fromEnv, ""},
		{"equal tiers", map[string]string{config.UploadMaxFileBytesDefaultKey: "2147483648", config.UploadMaxFileBytesPremiumKey: "2147483648"}, fromEnv, ""},
		{"premium below regular", map[string]string{config.UploadMaxFileBytesDefaultKey: "2147483648", config.UploadMaxFileBytesPremiumKey: "1073741824"}, fromEnv, "at least the max file size for regular"},
		{"regular raised over stored premium", map[string]string{config.UploadMaxFileBytesDefaultKey: "2147483648"}, fromEnv, "at least the max file size for regular"},
		{"premium lowered under server default regular", map[string]string{config.UploadMaxFileBytesPremiumKey: "1048576"}, none, "at least the max file size for regular"},
		{"below one part", map[string]string{config.UploadMaxFileBytesDefaultKey: "524287"}, fromEnv, "at least 512 KB"},
		{"zero premium", map[string]string{config.UploadMaxFileBytesPremiumKey: "0"}, fromEnv, "at least 512 KB"},
		{"over protocol ceiling", map[string]string{config.UploadMaxFileBytesPremiumKey: "4194304001"}, fromEnv, "must not exceed 4194304000"},
		{"empty", map[string]string{config.UploadMaxFileBytesDefaultKey: ""}, fromEnv, "enter the max file size"},
		{"not a number", map[string]string{config.UploadMaxFileBytesDefaultKey: "1GB"}, fromEnv, "whole number of bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkUploadLimitValues(tc.values, tc.stored)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

// newStorageEnvTestServer is a panel over a temp root holding the repo's real
// .env.example and the given .env.
func newStorageEnvTestServer(t *testing.T, env string) *server {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := os.ReadFile(filepath.Join(wd, "..", "..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), tmpl, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	m := procctl.NewManager(dir)
	m.Logf = func(string, ...any) {}
	return &server{cfg: uiConfig{RepoRoot: dir}, serverCtl: m}
}

func storageGroupValues(t *testing.T, s *server) map[string]string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleServerEnvAPI(rec, httptest.NewRequest(http.MethodGet, "/api/server/env", nil))
	var groups []procctl.EnvGroup
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil {
		t.Fatalf("decode groups: %v (%s)", err, rec.Body.String())
	}
	for _, g := range groups {
		if !strings.HasPrefix(g.Title, "Storage") {
			continue
		}
		out := map[string]string{}
		for _, f := range g.Fields {
			out[f.Key] = f.Value
		}
		return out
	}
	t.Fatal("no Storage & Media group")
	return nil
}

func postEnvUpdate(t *testing.T, s *server, values map[string]string) (int, string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"confirm": true, "values": values})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleUpdateServerEnvAPI(rec, httptest.NewRequest(http.MethodPost, "/api/actions/update-server-env", bytes.NewReader(body)))
	return rec.Code, rec.Body.String()
}

// The Storage tab reads and writes the two per-tier keys; an install that
// still has the retired key shows its value under them and loses the old
// line on the first save.
func TestStorageTabUploadLimitsReadAndWrite(t *testing.T) {
	s := newStorageEnvTestServer(t, "TELESRV_ADMIN_API_ADDR=127.0.0.1:2599\n"+config.DeprecatedUploadMaxFileBytesKey+"=536870912\n")

	got := storageGroupValues(t, s)
	if got[config.UploadMaxFileBytesDefaultKey] != "536870912" || got[config.UploadMaxFileBytesPremiumKey] != "1073741824" {
		t.Fatalf("Storage group shows %q/%q, want the migrated 536870912/1073741824", got[config.UploadMaxFileBytesDefaultKey], got[config.UploadMaxFileBytesPremiumKey])
	}
	if _, ok := got[config.DeprecatedUploadMaxFileBytesKey]; ok {
		t.Fatal("the retired key is still a Storage field")
	}

	envPath := filepath.Join(s.cfg.RepoRoot, ".env")
	before, _ := os.ReadFile(envPath)
	if code, body := postEnvUpdate(t, s, map[string]string{
		config.UploadMaxFileBytesDefaultKey: "2147483648",
		config.UploadMaxFileBytesPremiumKey: "1073741824",
	}); code != http.StatusUnprocessableEntity || !strings.Contains(body, "Premium") {
		t.Fatalf("Premium below regular: %d %s, want 422 naming Premium", code, body)
	}
	if after, _ := os.ReadFile(envPath); !bytes.Equal(before, after) {
		t.Fatal("a rejected save changed .env")
	}

	if code, body := postEnvUpdate(t, s, map[string]string{
		config.UploadMaxFileBytesDefaultKey: "1073741824",
		config.UploadMaxFileBytesPremiumKey: "2147483648",
	}); code != http.StatusOK || strings.Contains(body, `"failed"`) {
		t.Fatalf("valid save: %d %s", code, body)
	}
	data, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, config.DeprecatedUploadMaxFileBytesKey) {
		t.Fatalf(".env still has the retired key after a save:\n%s", text)
	}
	for _, line := range []string{config.UploadMaxFileBytesDefaultKey + "=1073741824\n", config.UploadMaxFileBytesPremiumKey + "=2147483648\n", "TELESRV_ADMIN_API_ADDR=127.0.0.1:2599\n"} {
		if !strings.Contains(text, line) {
			t.Fatalf(".env lacks %q after the save", line)
		}
	}
	got = storageGroupValues(t, s)
	if got[config.UploadMaxFileBytesDefaultKey] != "1073741824" || got[config.UploadMaxFileBytesPremiumKey] != "2147483648" {
		t.Fatalf("after save the Storage group shows %q/%q", got[config.UploadMaxFileBytesDefaultKey], got[config.UploadMaxFileBytesPremiumKey])
	}
}
