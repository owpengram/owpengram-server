package config

import "testing"

// The MinIO default endpoint belongs to an s3 backend only: a localfs server
// with no endpoint configured must not get one, or cmd/telesrv dials a MinIO
// that does not exist on every start.
func TestLoadS3EndpointDefaultOnlyForS3Backend(t *testing.T) {
	for _, tc := range []struct {
		name, backend, endpoint, wantBackend, wantEndpoint string
	}{
		{"localfs without endpoint", "localfs", "", "localfs", ""},
		{"nothing configured", "", "", "localfs", ""},
		{"s3 without endpoint gets MinIO default", "s3", "", "s3", "127.0.0.1:9000"},
		{"localfs keeps an explicit legacy endpoint", "localfs", "s3.example.test:9000", "localfs", "s3.example.test:9000"},
		{"endpoint alone still selects s3", "", "s3.example.test:9000", "s3", "s3.example.test:9000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disableDefaultConfigFile(t)
			t.Setenv("TELESRV_EDITION", "")
			t.Setenv("TELESRV_BLOB_BACKEND", tc.backend)
			t.Setenv("TELESRV_S3_ENDPOINT", tc.endpoint)
			t.Setenv("TELESRV_BLOB_STAGING_DIR", t.TempDir())

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.BlobBackendKind != tc.wantBackend || cfg.S3Endpoint != tc.wantEndpoint {
				t.Fatalf("backend=%q endpoint=%q, want %q %q", cfg.BlobBackendKind, cfg.S3Endpoint, tc.wantBackend, tc.wantEndpoint)
			}
		})
	}
}
