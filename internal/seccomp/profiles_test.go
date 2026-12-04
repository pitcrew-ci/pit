// SPDX-License-Identifier: Apache-2.0

package seccomp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestTableMatchesFiles(t *testing.T) {
	used := map[string]bool{}
	for _, e := range table {
		data, err := profileFS.ReadFile("profiles/" + e.File)
		if err != nil {
			t.Fatalf("entry %s: %v", e.Version, err)
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != e.SHA256 {
			t.Errorf("entry %s: file %s has SHA-256 %s, table has %s", e.Version, e.File, got, e.SHA256)
		}
		if !strings.HasPrefix(e.SHA256, strings.TrimSuffix(e.File, ".json")) {
			t.Errorf("entry %s: file name %s does not match SHA-256", e.Version, e.File)
		}
		used[e.File] = true
	}
	files := ProfileFiles()
	if len(files) == 0 {
		t.Fatal("no embedded files")
	}
	for _, f := range files {
		if !used[f] {
			t.Errorf("file %s has no table entry", f)
		}
	}
	if len(used) != len(files) {
		t.Errorf("table names %d files, %d are embedded", len(used), len(files))
	}
}

func TestDefaultProfile(t *testing.T) {
	for _, c := range []struct {
		in, line string
		ok       bool
	}{
		{"28.0.4", "28.0", true},
		{"28.0.4+azure-1", "28.0", true},
		{"27.5.1-0ubuntu3", "27.5", true},
		{"99.0.0", "", false},
		{"24.0.9", "", false},
		{"", "", false},
		{"28", "", false},
	} {
		data, line, ok := DefaultProfile(c.in)
		if line != c.line || ok != c.ok {
			t.Errorf("DefaultProfile(%q) = line %q, ok %v; want %q, %v", c.in, line, ok, c.line, c.ok)
			continue
		}
		if ok && !json.Valid(data) {
			t.Errorf("DefaultProfile(%q): data is not valid JSON", c.in)
		}
	}
}

func TestDefaultProfileRejectsNoise(t *testing.T) {
	for _, c := range []struct {
		in string
		ok bool
	}{
		{"WARNING: x\n28.0.4", false},
		{"Cannot connect to the Docker daemon", false},
		{" 28.0.4", true},
		{"28.0.4\n", true},
		{"v28.0.4", false},
		{"28.0.x", false},
	} {
		if _, _, ok := DefaultProfile(c.in); ok != c.ok {
			t.Errorf("DefaultProfile(%q) ok = %v; want %v", c.in, ok, c.ok)
		}
	}
}

func TestDefaultProfileExactEntryWins(t *testing.T) {
	data, line, ok := DefaultProfile("25.0.0")
	if !ok || line != "25.0" {
		t.Fatalf("DefaultProfile(25.0.0) = %q, %v", line, ok)
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for _, e := range table {
		if e.Version == "25.0.0" && e.SHA256 != got {
			t.Errorf("exact entry 25.0.0 has SHA-256 %s, got %s", e.SHA256, got)
		}
	}
}

func TestDefaultProfileKnownSum(t *testing.T) {
	data, _, ok := DefaultProfile("28.0.4")
	if !ok {
		t.Fatal("no profile for 28.0.4")
	}
	sum := sha256.Sum256(data)
	const want = "9c1025c88ccaa517b648da571961838744ea2137f176bfe6a48b21294cae9c76"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("SHA-256 = %s; want %s", got, want)
	}
}

func TestRunnerDockerLine(t *testing.T) {
	v := os.Getenv("PIT_DOCKER_VERSION")
	if v == "" {
		t.Skip("PIT_DOCKER_VERSION is not set")
	}
	if _, _, ok := DefaultProfile(v); !ok {
		t.Errorf("no embedded profile for Docker %q", v)
	}
}
