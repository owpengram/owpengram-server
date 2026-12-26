package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	minio "github.com/minio/minio-go/v7"
)

// fakeS3 is a tiny S3 endpoint for S3FS.GetRange: HEAD/GET of objects in one
// bucket, with or without Range support. It counts requests by method.
type fakeS3 struct {
	mu          sync.Mutex
	objects     map[string][]byte
	ignoreRange bool
	heads, gets int
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if len(parts) < 2 || parts[1] == "" {
		// Bucket-level calls (BucketExists): the bucket is there.
		w.WriteHeader(http.StatusOK)
		return
	}
	f.mu.Lock()
	data, ok := f.objects[parts[1]]
	if r.Method == http.MethodHead {
		f.heads++
	} else {
		f.gets++
	}
	ignoreRange := f.ignoreRange
	f.mu.Unlock()
	if !ok {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		if r.Method != http.MethodHead {
			fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
		}
		return
	}
	w.Header().Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
	w.Header().Set("ETag", `"etag"`)
	total := int64(len(data))
	rng := r.Header.Get("Range")
	if r.Method == http.MethodHead || rng == "" || ignoreRange {
		w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			w.Write(data)
		}
		return
	}
	var start, end int64 = 0, -1
	spec := strings.TrimPrefix(rng, "bytes=")
	a, b, _ := strings.Cut(spec, "-")
	start, _ = strconv.ParseInt(a, 10, 64)
	if b != "" {
		end, _ = strconv.ParseInt(b, 10, 64)
	}
	if start >= total {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>InvalidRange</Code><Message>bad range</Message></Error>`)
		return
	}
	if end < 0 || end >= total {
		end = total - 1
	}
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.WriteHeader(http.StatusPartialContent)
	w.Write(data[start : end+1])
}

func newFakeS3FS(t *testing.T, fake *fakeS3) *S3FS {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	s3, err := NewS3FS(context.Background(), strings.TrimPrefix(srv.URL, "http://"), "key", "secret", "bucket", "us-east-1", false, true)
	if err != nil {
		t.Fatalf("NewS3FS: %v", err)
	}
	fake.mu.Lock()
	fake.heads, fake.gets = 0, 0
	fake.mu.Unlock()
	return s3
}

func TestS3GetRangeIsOneRequest(t *testing.T) {
	ctx := context.Background()
	data := []byte("0123456789")
	for _, ignoreRange := range []bool{false, true} {
		t.Run(fmt.Sprintf("ignoreRange=%v", ignoreRange), func(t *testing.T) {
			fake := &fakeS3{objects: map[string][]byte{"obj": data, "empty": {}}, ignoreRange: ignoreRange}
			s3 := newFakeS3FS(t, fake)
			cases := []struct {
				offset, limit int64
				want          string
				requests      int // HEAD + GET
			}{
				{0, 4, "0123", 1},
				{3, 4, "3456", 1},
				{8, 100, "89", 1},
				{0, 0, "0123456789", 1},
				{6, 0, "6789", 1},
				{0, blobBytesCacheMaxEntryBytes + 1, "0123456789", 1},
				// Past the end: 416, then a stat for the total.
				{10, 5, "", 2},
				{-3, 2, "01", 1},
			}
			if ignoreRange {
				// A store ignoring Range never answers 416.
				cases[6].requests = 1
			}
			for _, tc := range cases {
				fake.mu.Lock()
				fake.heads, fake.gets = 0, 0
				fake.mu.Unlock()
				got, total, err := s3.GetRange(ctx, "obj", tc.offset, tc.limit)
				if err != nil {
					t.Fatalf("GetRange(%d,%d): %v", tc.offset, tc.limit, err)
				}
				if string(got) != tc.want || total != int64(len(data)) {
					t.Fatalf("GetRange(%d,%d) = %q, %d; want %q, %d", tc.offset, tc.limit, got, total, tc.want, len(data))
				}
				fake.mu.Lock()
				requests, heads := fake.heads+fake.gets, fake.heads
				fake.mu.Unlock()
				if requests != tc.requests {
					t.Fatalf("GetRange(%d,%d) made %d requests (%d HEAD), want %d", tc.offset, tc.limit, requests, heads, tc.requests)
				}
			}
			// Empty object.
			got, total, err := s3.GetRange(ctx, "empty", 0, 10)
			if err != nil || len(got) != 0 || total != 0 {
				t.Fatalf("empty object = %q, %d, %v", got, total, err)
			}
			// Missing object is an error.
			var resp minio.ErrorResponse
			if _, _, err := s3.GetRange(ctx, "missing", 0, 10); !errors.As(err, &resp) || resp.Code != "NoSuchKey" {
				t.Fatalf("missing object err = %v, want a not-found error", err)
			}
		})
	}
}

func TestContentRangeTotal(t *testing.T) {
	for in, want := range map[string]int64{"bytes 0-9/10": 10, "bytes 5-5/1234": 1234, "bytes 0-0/ 7": 7} {
		if got, ok := contentRangeTotal(in); !ok || got != want {
			t.Fatalf("contentRangeTotal(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"bytes 0-9/*", "bytes 0-9", "", "bytes 0-9/-1"} {
		if _, ok := contentRangeTotal(in); ok {
			t.Fatalf("contentRangeTotal(%q) ok, want false", in)
		}
	}
}
