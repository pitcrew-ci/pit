// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestGetOK(t *testing.T) {
	payload := []byte("fake binary content")
	sums := fmt.Sprintf("%s  libnosync-linux-amd64.so\n", sha256Hex(payload))

	var fileHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/libnosync-linux-amd64.so":
			fileHits.Add(1)
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync-linux-amd64.so"}

	got, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	wantPath := filepath.Join(cacheDir, "libnosync", LibnosyncTag, "libnosync-linux-amd64.so")
	if got != wantPath {
		t.Fatalf("path = %q, want %q", got, wantPath)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("content = %q, want %q", string(data), string(payload))
	}
	if fileHits.Load() != 1 {
		t.Fatalf("file download hits = %d, want 1", fileHits.Load())
	}

	// Second call should hit the cache and not download the file again.
	got2, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatalf("second Get() error = %v", err)
	}
	if got2 != wantPath {
		t.Fatalf("second path = %q, want %q", got2, wantPath)
	}
	if fileHits.Load() != 1 {
		t.Fatalf("file download hits after cache hit = %d, want 1", fileHits.Load())
	}
}

func TestChecksumMismatch(t *testing.T) {
	payload := []byte("real content")
	wrongSum := sha256Hex([]byte("other content"))
	sums := fmt.Sprintf("%s  probe-linux-amd64\n", wrongSum)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/probe-linux-amd64":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "probe", Tag: ProbeTag, File: "probe-linux-amd64"}

	_, err := Get(context.Background(), tool, cacheDir)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("Get() error = %v, want ErrChecksum", err)
	}

	destDir := filepath.Join(cacheDir, "probe", ProbeTag)
	entries, readErr := os.ReadDir(destDir)
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatalf("ReadDir() error = %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no files left in %s, found %d", destDir, len(entries))
	}
}

func TestFileNotInSums(t *testing.T) {
	sums := fmt.Sprintf("%s  other-file\n", sha256Hex([]byte("x")))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "probe", Tag: ProbeTag, File: "missing-file"}

	_, err := Get(context.Background(), tool, cacheDir)
	if err == nil {
		t.Fatalf("expected error when file is missing from SHA256SUMS")
	}
}

func TestCacheHitRechecks(t *testing.T) {
	payload := []byte("good binary bytes")
	sums := fmt.Sprintf("%s  libnosync.so\n", sha256Hex(payload))

	var fileHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/libnosync.so":
			fileHits.Add(1)
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}

	path, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatalf("first Get() error = %v", err)
	}
	if fileHits.Load() != 1 {
		t.Fatalf("first hits = %d, want 1", fileHits.Load())
	}

	// Tamper with the cached file on disk.
	if err := os.WriteFile(path, []byte("corrupted"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	path2, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatalf("second Get() error = %v", err)
	}
	if path2 != path {
		t.Fatalf("path2 = %q, want %q", path2, path)
	}
	if fileHits.Load() != 2 {
		t.Fatalf("hits after tamper = %d, want 2", fileHits.Load())
	}
	data, err := os.ReadFile(path2)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("restored content = %q, want %q", string(data), string(payload))
	}
}

func TestCacheDir(t *testing.T) {
	envMap := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "Actions RUNNER_TOOL_CACHE",
			env: map[string]string{
				"GITHUB_ACTIONS":    "true",
				"RUNNER_TOOL_CACHE": "/toolcache",
				"XDG_CACHE_HOME":    "/xdg/cache",
				"HOME":              "/x/home",
			},
			want: filepath.Join("/toolcache", "pitcrew"),
		},
		{
			name: "XDG_CACHE_HOME outside Actions",
			env: map[string]string{
				"RUNNER_TOOL_CACHE": "/toolcache",
				"XDG_CACHE_HOME":    "/xdg/cache",
				"HOME":              "/x/home",
			},
			want: filepath.Join("/xdg/cache", "pitcrew"),
		},
		{
			name: "HOME fallback",
			env: map[string]string{
				"HOME": "/x/home",
			},
			want: filepath.Join("/x/home", ".cache", "pitcrew"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CacheDir(envMap(tc.env)); got != tc.want {
				t.Fatalf("CacheDir() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRetryOnNetworkError(t *testing.T) {
	payload := []byte("retried payload")
	sums := fmt.Sprintf("%s  tool.bin\n", sha256Hex(payload))

	var fileAttempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/tool.bin":
			if fileAttempts.Add(1) == 1 {
				if hj, ok := w.(http.Hijacker); ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
			}
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "probe", Tag: ProbeTag, File: "tool.bin"}

	path, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if fileAttempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2", fileAttempts.Load())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("content = %q, want %q", string(data), string(payload))
	}
}

// releaseServer serves one file and its SHA256SUMS, and counts the requests.
func releaseServer(t *testing.T, payload []byte, sumsHits, fileHits *atomic.Int32) *httptest.Server {
	t.Helper()
	sums := fmt.Sprintf("%s  libnosync.so\n", sha256Hex(payload))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			sumsHits.Add(1)
			_, _ = w.Write([]byte(sums))
		case "/libnosync.so":
			fileHits.Add(1)
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCacheHitNeedsNoNetwork(t *testing.T) {
	payload := []byte("good binary bytes")
	var sumsHits, fileHits atomic.Int32
	srv := releaseServer(t, payload, &sumsHits, &fileHits)
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}

	path, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if sumsHits.Load() != 1 || fileHits.Load() != 1 {
		t.Fatalf("first run: sums %d, file %d", sumsHits.Load(), fileHits.Load())
	}

	// The second run must not contact the server at all, also when it is down.
	srv.Close()
	t.Setenv("PIT_RELEASE_BASE", "http://127.0.0.1:1")
	path2, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatalf("offline cache hit failed: %v", err)
	}
	if path2 != path || sumsHits.Load() != 1 || fileHits.Load() != 1 {
		t.Fatalf("path %q, sums %d, file %d", path2, sumsHits.Load(), fileHits.Load())
	}
}

func TestCacheWithoutStoredSumsFetchesSums(t *testing.T) {
	// A cache from v0.1.0 holds the file but not SHA256SUMS.
	payload := []byte("good binary bytes")
	var sumsHits, fileHits atomic.Int32
	srv := releaseServer(t, payload, &sumsHits, &fileHits)
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}
	dir := filepath.Join(cacheDir, tool.Repo, tool.Tag)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tool.File), payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(context.Background(), tool, cacheDir); err != nil {
		t.Fatal(err)
	}
	if sumsHits.Load() != 1 || fileHits.Load() != 0 {
		t.Fatalf("sums %d, file %d; want 1 and 0", sumsHits.Load(), fileHits.Load())
	}
	// Now the sums are stored: the next run is offline.
	t.Setenv("PIT_RELEASE_BASE", "http://127.0.0.1:1")
	if _, err := Get(context.Background(), tool, cacheDir); err != nil {
		t.Fatalf("offline hit after upgrade failed: %v", err)
	}
}

func TestStoredSumsDoNotHideACorruptFile(t *testing.T) {
	payload := []byte("good binary bytes")
	var sumsHits, fileHits atomic.Int32
	srv := releaseServer(t, payload, &sumsHits, &fileHits)
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}
	path, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Corrupt file and no network: pit must fail, not return the bad file.
	t.Setenv("PIT_RELEASE_BASE", "http://127.0.0.1:1")
	if _, err := Get(context.Background(), tool, cacheDir); err == nil {
		t.Fatal("want an error for a corrupt cached file without network")
	}
	// With the network back, pit repairs the file.
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	path, err = Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != string(payload) {
		t.Fatalf("content = %q", data)
	}
}

func TestBadSumsAreNotStored(t *testing.T) {
	payload := []byte("good binary bytes")
	wrong := fmt.Sprintf("%s  libnosync.so\n", sha256Hex([]byte("other")))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/SHA256SUMS" {
			_, _ = w.Write([]byte(wrong))
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	cacheDir := t.TempDir()
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}
	if _, err := Get(context.Background(), tool, cacheDir); !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want ErrChecksum", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, tool.Repo, tool.Tag, sumsName)); err == nil {
		t.Fatal("SHA256SUMS stored after a mismatch")
	}
}
