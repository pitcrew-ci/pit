// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var oldTime = time.Unix(1500000000, 0)

// tree makes files in a new temporary folder. Each file gets an old time.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func fakeLs(records ...string) LsFiles {
	return func(ctx context.Context, dir string) ([]byte, error) {
		var b strings.Builder
		for _, r := range records {
			b.WriteString(r)
			b.WriteByte(0)
		}
		return []byte(b.String()), nil
	}
}

func rec(id, path string) string { return "100644 " + id + " 0\t" + path }

func mtime(t *testing.T, p string) int64 {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.ModTime().Unix()
}

func standardTree(t *testing.T) string {
	t.Helper()
	dir := tree(t, map[string]string{
		"go.mod":        "module x\n",
		"pkg/data.txt":  "data",
		"untracked.txt": "u",
		".git/HEAD":     "ref",
		"sub/.git/HEAD": "ref",
	})
	if err := os.Symlink("go.mod", filepath.Join(dir, "link")); err != nil {
		t.Skip("symlink not supported:", err)
	}
	return dir
}

func TestBlobSeconds(t *testing.T) {
	for id, want := range map[string]int64{
		"0000001aaaaaaaaa": 1,
		"fffffff000":       268435455,
		"8ab686eafeb1f44702738c8b0f24f2567c36da6d": 0x8ab686e,
	} {
		got, err := BlobSeconds(id)
		if err != nil || got != want {
			t.Errorf("BlobSeconds(%q) = %d, %v; want %d", id, got, err, want)
		}
	}
	for _, id := range []string{"xyz", "12345", "", "zzzzzzzz"} {
		if _, err := BlobSeconds(id); err == nil {
			t.Errorf("BlobSeconds(%q): want error", id)
		}
	}
}

func TestParseLsFiles(t *testing.T) {
	out := "100644 0000002aaaa 0\ta b.txt\x00120000 0000003aaaa 0\tlink\x00100644 0000004aaaa 1\tu\x00100644 0000005aaaa 3\tu\x00"
	got, err := ParseLsFiles([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"a b.txt": 2, "link": 3, "u": 5}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%q = %d, want %d", k, got[k], v)
		}
	}
	if _, err := ParseLsFiles([]byte("100644 0000002aaaa 0 nopath\x00")); err == nil {
		t.Error("record without a tab: want error")
	}
}

func TestStableMtimeBlob(t *testing.T) {
	dir := standardTree(t)
	ls := fakeLs(rec("0000010aaa", "go.mod"), rec("0000020aaa", "pkg/data.txt"), rec("0000030aaa", "link"))
	st, err := StableMtime(context.Background(), dir, "blob", ls)
	if err != nil {
		t.Fatal(err)
	}
	b := StableMtimeBase
	checks := map[string]int64{
		"go.mod":        b + 0x10,
		"pkg/data.txt":  b + 0x20,
		"link":          b + 0x30,
		"pkg":           b,
		".":             b,
		"sub":           b,
		"untracked.txt": oldTime.Unix(),
		".git/HEAD":     oldTime.Unix(),
		"sub/.git/HEAD": oldTime.Unix(),
	}
	for p, want := range checks {
		if got := mtime(t, filepath.Join(dir, p)); got != want {
			t.Errorf("mtime(%s) = %d, want %d", p, got, want)
		}
	}
	if st.Files != 3 || st.Dirs != 3 || st.Errors != 0 {
		t.Errorf("stats = %+v", st)
	}
	if st.Elapsed <= 0 {
		t.Errorf("Elapsed = %v, want > 0", st.Elapsed)
	}
}

func TestStableMtimeNilLs(t *testing.T) {
	dir := tree(t, map[string]string{"a": "a"})
	if _, err := StableMtime(context.Background(), dir, "blob", nil); err == nil {
		t.Error("want error")
	}
}

func TestStableMtimeGitFileKeepsTime(t *testing.T) {
	dir := tree(t, map[string]string{"a": "a", "sub/.git": "gitdir: x"})
	if _, err := StableMtime(context.Background(), dir, "fixed", nil); err != nil {
		t.Fatal(err)
	}
	if got := mtime(t, filepath.Join(dir, "sub/.git")); got != oldTime.Unix() {
		t.Errorf(".git file changed: %d", got)
	}
}

func TestStableMtimeUnreadableDirCountedOnce(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a non-root unix user")
	}
	dir := tree(t, map[string]string{"a": "a", "locked/b": "b"})
	locked := filepath.Join(dir, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	st, err := StableMtime(context.Background(), dir, "fixed", nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Errors != 1 || st.Dirs != 1 || st.Files != 1 {
		t.Errorf("stats = %+v", st)
	}
}

func TestStableMtimeBlobChangedFileGetsNewTime(t *testing.T) {
	dir := tree(t, map[string]string{"a.txt": "aaaa"})
	p := filepath.Join(dir, "a.txt")
	if _, err := StableMtime(context.Background(), dir, "blob", fakeLs(rec("0000001aaa", "a.txt"))); err != nil {
		t.Fatal(err)
	}
	first := mtime(t, p)
	if err := os.WriteFile(p, []byte("bbbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := StableMtime(context.Background(), dir, "blob", fakeLs(rec("0000002aaa", "a.txt"))); err != nil {
		t.Fatal(err)
	}
	if second := mtime(t, p); second == first {
		t.Errorf("same size, other blob id: time did not change (%d)", second)
	}
}

func TestStableMtimeFixed(t *testing.T) {
	dir := standardTree(t)
	ls := func(ctx context.Context, d string) ([]byte, error) {
		t.Error("ls must not run in fixed mode")
		return nil, nil
	}
	st, err := StableMtime(context.Background(), dir, "fixed", ls)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"go.mod", "pkg/data.txt", "untracked.txt", "link", "pkg", "sub", "."} {
		if got := mtime(t, filepath.Join(dir, p)); got != StableMtimeBase {
			t.Errorf("mtime(%s) = %d", p, got)
		}
	}
	if got := mtime(t, filepath.Join(dir, ".git/HEAD")); got != oldTime.Unix() {
		t.Errorf(".git/HEAD changed: %d", got)
	}
	if st.Files != 4 || st.Dirs != 3 {
		t.Errorf("stats = %+v", st)
	}
}

func TestStableMtimeEmpty(t *testing.T) {
	onlyGit := tree(t, map[string]string{".git/HEAD": "x"})
	for _, dir := range []string{t.TempDir(), onlyGit, filepath.Join(t.TempDir(), "missing")} {
		_, err := StableMtime(context.Background(), dir, "fixed", nil)
		if !errors.Is(err, ErrEmptyDir) {
			t.Errorf("%s: err = %v", dir, err)
		}
	}
}

func TestStableMtimeNotGit(t *testing.T) {
	dir := tree(t, map[string]string{"a.txt": "a", "d/b.txt": "b"})
	failing := func(ctx context.Context, d string) ([]byte, error) {
		return nil, errors.New("fatal: detected dubious ownership in repository")
	}
	before := map[string]int64{}
	for _, p := range []string{"a.txt", "d/b.txt", "d", "."} {
		before[p] = mtime(t, filepath.Join(dir, p))
	}
	_, err := StableMtime(context.Background(), dir, "blob", failing)
	if !errors.Is(err, ErrNotGit) || !strings.Contains(err.Error(), "dubious ownership") {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{"a.txt", "d/b.txt", "d", "."} {
		if got := mtime(t, filepath.Join(dir, p)); got != before[p] {
			t.Errorf("%s changed", p)
		}
	}
	_, err = StableMtime(context.Background(), dir, "blob", fakeLs())
	if !errors.Is(err, ErrNotGit) || !strings.Contains(err.Error(), "no tracked file") {
		t.Errorf("empty map: err = %v", err)
	}
}

func TestStableMtimeCountsErrors(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a non-root unix user")
	}
	dir := tree(t, map[string]string{"go.mod": "m", "pkg/data.txt": "d", "other.txt": "o"})
	old := setMtimeFn
	t.Cleanup(func() { setMtimeFn = old })
	setMtimeFn = func(path string, sec int64) error {
		if filepath.Base(path) == "data.txt" {
			return errors.New("injected failure")
		}
		return old(path, sec)
	}
	ls := fakeLs(rec("0000010aaa", "go.mod"), rec("0000020aaa", "pkg/data.txt"), rec("0000030aaa", "other.txt"))
	st, err := StableMtime(context.Background(), dir, "blob", ls)
	if err != nil {
		t.Fatal(err)
	}
	if st.Errors != 1 || st.Files != 2 || st.FirstError == "" {
		t.Errorf("stats = %+v", st)
	}
}

func TestStableMtimeBadMode(t *testing.T) {
	dir := tree(t, map[string]string{"a": "a"})
	if _, err := StableMtime(context.Background(), dir, "commit", fakeLs()); err == nil {
		t.Error("want error")
	}
}

func TestGitLsFilesRealRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := tree(t, map[string]string{"a.txt": "alpha", "sub/b.txt": "beta"})
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir,
			"-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q")
	run("add", "a.txt")
	run("commit", "-q", "-m", "x")
	if _, err := StableMtime(context.Background(), dir, "blob", GitLsFiles); err != nil {
		t.Fatal(err)
	}
	if out := run("status", "--porcelain", "--", "a.txt"); out != "" {
		t.Errorf("git status prints %q", out)
	}
	if got := mtime(t, filepath.Join(dir, "a.txt")); got == oldTime.Unix() {
		t.Error("a.txt keeps its old time")
	}
	// A sub-folder: the paths are relative to that folder.
	run("add", "sub/b.txt")
	sub := filepath.Join(dir, "sub")
	if err := os.Chtimes(filepath.Join(sub, "b.txt"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	st, err := StableMtime(context.Background(), sub, "blob", GitLsFiles)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 1 || mtime(t, filepath.Join(sub, "b.txt")) == oldTime.Unix() {
		t.Errorf("sub folder: stats = %+v", st)
	}
}

func TestStableMtimeDirIsLink(t *testing.T) {
	dir := standardTree(t)
	lnk := filepath.Join(t.TempDir(), "lnk")
	if err := os.Symlink(dir, lnk); err != nil {
		t.Skip("symlink not supported:", err)
	}
	ls := fakeLs(rec("0000010aaa", "go.mod"), rec("0000020aaa", "pkg/data.txt"))
	st, err := StableMtime(context.Background(), lnk, "blob", ls)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 2 {
		t.Errorf("stats = %+v, want 2 files", st)
	}
	if got := mtime(t, filepath.Join(dir, "go.mod")); got != StableMtimeBase+0x10 {
		t.Errorf("mtime(go.mod) = %d", got)
	}
}
