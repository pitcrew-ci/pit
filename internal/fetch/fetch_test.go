// SPDX-License-Identifier: Apache-2.0

package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// pin pins the checksum of payload for the tool and restores the table at the end.
func pin(t *testing.T, tool Tool, payload []byte) {
	t.Helper()
	t.Cleanup(SetPinnedForTest(map[string]string{Key(tool): sha256Hex(payload)}))
}

// fileServer serves one file and counts the requests for it.
func fileServer(t *testing.T, name string, payload []byte, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHA256SUMS") {
			t.Errorf("pit must not download SHA256SUMS: %s", r.URL.Path)
		}
		if r.URL.Path == "/"+name {
			hits.Add(1)
			_, _ = w.Write(payload)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	return srv
}

func TestGetOKAndCacheHit(t *testing.T) {
	payload := []byte("fake binary content")
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}
	pin(t, tool, payload)
	var hits atomic.Int32
	srv := fileServer(t, tool.File, payload, &hits)
	cacheDir := t.TempDir()

	got, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cacheDir, "libnosync", LibnosyncTag, "libnosync.so"); got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}
	// A cache hit needs no network, also when the server is gone.
	srv.Close()
	t.Setenv("PIT_RELEASE_BASE", "http://127.0.0.1:1")
	if got2, err := Get(context.Background(), tool, cacheDir); err != nil || got2 != got {
		t.Fatalf("offline cache hit: %q, %v", got2, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits after cache hit = %d", hits.Load())
	}
}

func TestChecksumMismatch(t *testing.T) {
	tool := Tool{Repo: "runner-probe", Tag: ProbeTag, File: "probe.sh"}
	pin(t, tool, []byte("expected content"))
	var hits atomic.Int32
	fileServer(t, tool.File, []byte("real content"), &hits)
	cacheDir := t.TempDir()

	if _, err := Get(context.Background(), tool, cacheDir); !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want ErrChecksum", err)
	}
	entries, _ := os.ReadDir(filepath.Join(cacheDir, tool.Repo, tool.Tag))
	if len(entries) != 0 {
		t.Fatalf("%d files left after a mismatch", len(entries))
	}
}

func TestFileNotPinned(t *testing.T) {
	t.Cleanup(SetPinnedForTest(map[string]string{}))
	var hits atomic.Int32
	fileServer(t, "probe.sh", []byte("x"), &hits)
	_, err := Get(context.Background(), Tool{Repo: "runner-probe", Tag: ProbeTag, File: "probe.sh"}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "no pinned checksum") {
		t.Fatalf("err = %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("pit must not download a file with no pinned checksum")
	}
}

// A changed cache file is found each time, also on a machine with a shared cache.
func TestChangedCacheFileIsRepaired(t *testing.T) {
	payload := []byte("good binary bytes")
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}
	pin(t, tool, payload)
	var hits atomic.Int32
	fileServer(t, tool.File, payload, &hits)
	cacheDir := t.TempDir()
	path, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("evil"), 0o755); err != nil {
		t.Fatal(err)
	}
	// An attacker who also writes a SHA256SUMS in the cache folder gains nothing.
	evilSums := sha256Hex([]byte("evil")) + "  libnosync.so\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "SHA256SUMS"), []byte(evilSums), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(got)
	if string(data) != string(payload) || hits.Load() != 2 {
		t.Fatalf("content %q, hits %d", data, hits.Load())
	}
}

func TestCorruptCacheWithoutNetworkFails(t *testing.T) {
	payload := []byte("good binary bytes")
	tool := Tool{Repo: "libnosync", Tag: LibnosyncTag, File: "libnosync.so"}
	pin(t, tool, payload)
	var hits atomic.Int32
	fileServer(t, tool.File, payload, &hits)
	cacheDir := t.TempDir()
	path, err := Get(context.Background(), tool, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIT_RELEASE_BASE", "http://127.0.0.1:1")
	if _, err := Get(context.Background(), tool, cacheDir); err == nil {
		t.Fatal("want an error: corrupt cache and no network")
	}
}

func TestPinnedTableCoversThePins(t *testing.T) {
	// Every pinned file must have a sha256 of 64 hex digits.
	for k, v := range pinnedSums {
		if _, err := hex.DecodeString(v); err != nil || len(v) != 64 {
			t.Errorf("%s: bad checksum %q", k, v)
		}
	}
	if _, ok := pinnedSum(Tool{Repo: "runner-probe", Tag: ProbeTag, File: "probe.sh"}); !ok {
		t.Errorf("probe.sh of %s is not pinned: run scripts/gen-sums.sh", ProbeTag)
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
	tool := Tool{Repo: "probe", Tag: ProbeTag, File: "tool.bin"}
	pin(t, tool, payload)

	var fileAttempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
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
