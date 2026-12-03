// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLocalFolder(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile("testdata/run-1.otlp.jsonl")
	for _, p := range []string{"a.otlp.jsonl", "sub/b.otlp.jsonl", "sub/skip.txt"} {
		full := filepath.Join(dir, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o750)
		if err := os.WriteFile(full, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, warns := ReadLocal([]string{dir})
	if len(warns) != 0 || len(got) != 2 {
		t.Fatalf("files = %d, warnings = %v", len(got), warns)
	}
	for _, bs := range got {
		if len(bs) == 0 {
			t.Error("a file gave no batch")
		}
	}
}

func TestReadLocalBadFile(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile("testdata/run-1.otlp.jsonl")
	good := filepath.Join(dir, "good.otlp.jsonl")
	if err := os.WriteFile(good, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, warns := ReadLocal([]string{filepath.Join(dir, "missing.otlp.jsonl"), good})
	if len(warns) != 1 || !strings.Contains(warns[0], "missing.otlp.jsonl") {
		t.Fatalf("warnings = %v", warns)
	}
	if len(got) != 1 || len(got[good]) == 0 {
		t.Fatalf("got = %v", got)
	}
}

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractResults(t *testing.T) {
	z := makeZip(t, map[string][]byte{"results.otlp.jsonl": []byte("a\n"), "sub/x.otlp.jsonl": []byte("b\n"), "readme.txt": []byte("c")})
	got, err := ExtractResults(z, 1<<20)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d, err %v", len(got), err)
	}
}

func TestExtractResultsLimits(t *testing.T) {
	z := makeZip(t, map[string][]byte{"big.otlp.jsonl": bytes.Repeat([]byte("x"), 2<<20)})
	if _, err := ExtractResults(z, 1<<20); err == nil {
		t.Fatal("want an error for a large entry")
	}
	// The sum of many entries is limited too.
	z = makeZip(t, map[string][]byte{"a.otlp.jsonl": bytes.Repeat([]byte("x"), 600<<10), "b.otlp.jsonl": bytes.Repeat([]byte("x"), 600<<10)})
	if _, err := ExtractResults(z, 1<<20); err == nil {
		t.Fatal("want an error for a large sum")
	}
}

func TestExtractOddNames(t *testing.T) {
	dir := t.TempDir()
	cwd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(cwd) }()
	z := makeZip(t, map[string][]byte{"../../x.otlp.jsonl": []byte("evil\n")})
	got, err := ExtractResults(z, 1<<20)
	if err != nil || len(got) != 1 || string(got[0]) != "evil\n" {
		t.Fatalf("got %q, err %v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("files were written: %v", entries)
	}
}

func TestExtractTooManyEntries(t *testing.T) {
	files := map[string][]byte{}
	for i := 0; i <= MaxZipEntries; i++ {
		files[fmt.Sprintf("f%d.txt", i)] = nil
	}
	if _, err := ExtractResults(makeZip(t, files), 1<<20); err == nil {
		t.Fatal("want an error for many entries")
	}
}

func TestReadLocalLongLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.otlp.jsonl")
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), MaxLineBytes+10), 0o600); err != nil {
		t.Fatal(err)
	}
	got, warns := ReadLocal([]string{p})
	if len(got) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "longer than") {
		t.Fatalf("got %v, warnings %v", got, warns)
	}
}

func TestZipEntryCountBeforeParse(t *testing.T) {
	files := map[string][]byte{}
	for i := 0; i <= MaxZipEntries; i++ {
		files[fmt.Sprintf("f%d.txt", i)] = nil
	}
	z := makeZip(t, files)
	if n, ok := zipEntryCount(z); !ok || n != MaxZipEntries+1 {
		t.Fatalf("count = %d, %v", n, ok)
	}
	if _, ok := zipEntryCount([]byte("not a zip")); ok {
		t.Error("a bad file must give false")
	}
}
