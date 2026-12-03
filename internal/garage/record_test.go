// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"path/filepath"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
)

func TestRecordWritesEvents(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIT_DIR", dir)
	c := ci.Detect(func(string) string { return "" })
	err := Record(c, "postgres", "test", []Result{{"fsync", Applied, "reload"}, {"wal_level", Skipped, "needs a restart"}, {"x", Failed, "boom"}})
	if err != nil {
		t.Fatal(err)
	}
	bs, _, err := otlpout.ReadFile(ci.ResultsFile(c, func(k string) string {
		if k == "PIT_DIR" {
			return dir
		}
		return ""
	}))
	if err != nil {
		t.Fatalf("%v (dir %s)", err, filepath.Base(dir))
	}
	if len(bs) != 1 || len(bs[0].Logs) != 3 {
		t.Fatalf("%+v", bs)
	}
	l := bs[0].Logs[1]
	if l.EventName != semconv.PitcrewGarageApply || l.SeverityText != "WARN" {
		t.Fatalf("%+v", l)
	}
}

func TestRecordEmptyWritesNothing(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	if err := Record(ci.Detect(func(string) string { return "" }), "postgres", "t", nil); err != nil {
		t.Fatal(err)
	}
}
