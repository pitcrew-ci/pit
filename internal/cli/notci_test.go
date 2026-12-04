// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/fetch"
	"github.com/pitcrew-ci/pit/internal/undercut"
)

// notCI sets a user environment: no GitHub Actions, HOME in a temp folder.
func notCI(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, k := range []string{"GITHUB_ACTIONS", "RUNNER_TEMP", "PIT_DIR", "NOSYNC_DIR", "XDG_STATE_HOME", "RUNNER_OS"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	return home
}

func copyRec(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	b := []byte("nosync-record 1\npid 7\nmode count\ncomm git\nfsync 0000000017 0000000065000000\n")
	if err := os.WriteFile(filepath.Join(dir, "git-7.rec"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func summaryOut(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	if err := runSummary(ci.Detect(os.Getenv), "test", os.Getenv, &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// Bug 1: summary must read the folder that NOSYNC_DIR names.
func TestSummaryReadsNosyncDirEnv(t *testing.T) {
	notCI(t)
	custom := filepath.Join(t.TempDir(), "recs")
	copyRec(t, custom)
	t.Setenv("NOSYNC_DIR", custom)
	md := summaryOut(t)
	if !strings.Contains(md, "## Sync calls") || !strings.Contains(md, "fsync skip saves") {
		t.Fatalf("no sync table:\n%s", md)
	}
}

// Bug 1: without NOSYNC_DIR, summary reads the default folder of undercut.
func TestSummaryReadsDefaultFolderOfUndercut(t *testing.T) {
	home := notCI(t)
	copyRec(t, filepath.Join(home, ".local", "state", "pitcrew", "nosync"))
	if md := summaryOut(t); !strings.Contains(md, "## Sync calls") {
		t.Fatalf("no sync table:\n%s", md)
	}
}

// Bug 1: a "~" in XDG_STATE_HOME is not expanded by a shell inside quotes.
// The path must not stay relative, because each process has its own folder.
func TestTildeInXDGStateHome(t *testing.T) {
	home := notCI(t)
	t.Setenv("XDG_STATE_HOME", "~/.local/state")
	if got, want := ci.StateDir(os.Getenv), filepath.Join(home, ".local", "state", "pitcrew"); got != want {
		t.Fatalf("StateDir = %q, want %q", got, want)
	}
	if got := ci.ResultsDir(ci.Detect(os.Getenv), os.Getenv); !filepath.IsAbs(got) {
		t.Fatalf("ResultsDir is not absolute: %q", got)
	}
	t.Setenv("XDG_STATE_HOME", "relative/state")
	if got := ci.StateDir(os.Getenv); !filepath.IsAbs(got) {
		t.Fatalf("StateDir is not absolute: %q", got)
	}
}

// fakeRelease serves a fake libnosync, so undercut needs no network.
func fakeRelease(t *testing.T) {
	t.Helper()
	body := []byte("fake library")
	sum := sha256.Sum256(body)
	pins := map[string]string{}
	for _, libc := range []string{"glibc", "musl"} {
		for _, m := range []string{"x86_64", "aarch64"} {
			pins[fetch.Key(fetch.Tool{Repo: "libnosync", Tag: fetch.LibnosyncTag, File: fmt.Sprintf("libnosync-%s-%s.so", libc, m)})] = hex.EncodeToString(sum[:])
		}
	}
	t.Cleanup(fetch.SetPinnedForTest(pins))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	t.Cleanup(srv.Close)
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
}

func runUndercut(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	// The Linux rules, also on a macOS host.
	o := undercut.Options{Profile: "fast", Nosync: "count", Version: "test", OS: "linux"}
	if _, err := undercut.Run(context.Background(), ci.Detect(os.Getenv), o, undercut.OSExec{}, "/", &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// Bug 2: outside Actions, the Undercut table shows only the latest run.
func TestSummaryShowsOnlyLatestUndercutRun(t *testing.T) {
	notCI(t)
	fakeRelease(t)
	for i := 0; i < 3; i++ {
		runUndercut(t)
	}
	md := summaryOut(t)
	if n := strings.Count(md, "| nosync |"); n != 1 {
		t.Fatalf("want 1 nosync row, got %d:\n%s", n, md)
	}
}

// Bug 1: the folder in the export line is absolute, also with a tilde in XDG_STATE_HOME,
// and it is the folder that summary reads.
func TestExportedNosyncDirIsReadBySummary(t *testing.T) {
	home := notCI(t)
	fakeRelease(t)
	t.Setenv("XDG_STATE_HOME", "~/.local/state")
	out := runUndercut(t)
	want := "export NOSYNC_DIR='" + filepath.Join(home, ".local", "state", "pitcrew", "nosync") + "'"
	if !strings.Contains(out, want) {
		t.Fatalf("want %s in:\n%s", want, out)
	}
	copyRec(t, filepath.Join(home, ".local", "state", "pitcrew", "nosync"))
	t.Chdir(t.TempDir()) // another folder, as a go test child has
	if md := summaryOut(t); !strings.Contains(md, "## Sync calls") {
		t.Fatalf("no sync table:\n%s", md)
	}
}

// A revert call must not hide the apply rows.
func TestRevertKeepsApplyRows(t *testing.T) {
	notCI(t)
	fakeRelease(t)
	runUndercut(t)
	if _, err := undercut.Revert(context.Background(), ci.Detect(os.Getenv), "test", undercut.OSExec{}, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	md := summaryOut(t)
	if !strings.Contains(md, "| nosync |") {
		t.Fatalf("apply row is gone:\n%s", md)
	}
}

// Records of an earlier call, not converted, must not reach the new data.
func TestTwoUndercutCallsOneSummary(t *testing.T) {
	home := notCI(t)
	fakeRelease(t)
	runUndercut(t)
	dir := filepath.Join(home, ".local", "state", "pitcrew", "nosync")
	old := []byte("nosync-record 1\npid 5\nmode count\ncomm old\nfsync 0000000001 0000000001000000\n")
	os.WriteFile(filepath.Join(dir, "5-111.rec"), old, 0o600)
	os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o600)
	runUndercut(t)
	os.WriteFile(filepath.Join(dir, "6-222.rec"), []byte(strings.Replace(string(old), "comm old", "comm new", 1)), 0o600)
	md := summaryOut(t)
	if strings.Contains(md, "| old |") || !strings.Contains(md, "| new |") {
		t.Fatalf("wrong sync data:\n%s", md)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatal("pit removed a file that it did not create")
	}
}
