// SPDX-License-Identifier: Apache-2.0

package nosyncrec

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func copyTo(t *testing.T, dst string, names ...string) {
	t.Helper()
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, n), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseDir(t *testing.T) {
	dir := t.TempDir()
	copyTo(t, dir, "dpkg-1.rec", "dpkg-2.rec", "sqlite3-1.rec")
	recs, skipped, err := ParseDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 || skipped != 0 {
		t.Fatalf("got %d records, %d skipped", len(recs), skipped)
	}
}

func TestBadRecordSkipped(t *testing.T) {
	dir := t.TempDir()
	copyTo(t, dir, "dpkg-1.rec", "bad.rec")
	recs, skipped, err := ParseDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || skipped != 1 {
		t.Fatalf("got %d records, %d skipped", len(recs), skipped)
	}
}

func TestMetricsSum(t *testing.T) {
	dir := t.TempDir()
	copyTo(t, dir, "dpkg-1.rec", "dpkg-2.rec")
	recs, _, _ := ParseDir(dir)
	ms := Metrics(recs, time.Unix(100, 0))
	if len(ms) != 2 {
		t.Fatalf("got %d metrics", len(ms))
	}
	var found bool
	for _, p := range ms[0].GetSum().DataPoints {
		for _, a := range p.Attributes {
			if a.Key == "pitcrew.nosync.kind" && a.Value.GetStringValue() == "fsync" {
				found = true
				if p.GetAsInt() != 7 {
					t.Fatalf("calls = %d, want 7", p.GetAsInt())
				}
			}
		}
	}
	if !found {
		t.Fatal("no fsync point")
	}
	for _, p := range ms[1].GetSum().DataPoints {
		for _, a := range p.Attributes {
			if a.Value.GetStringValue() == "fsync" && p.GetAsDouble() != 1.5 {
				t.Fatalf("duration = %v, want 1.5", p.GetAsDouble())
			}
		}
	}
	if !ms[0].GetSum().IsMonotonic {
		t.Fatal("not monotonic")
	}
}
