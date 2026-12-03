// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

type spanSpec struct {
	name    string
	seconds float64
	failed  bool
	child   string // optional child span name
}

// batchFor builds one batch for a run that starts at start.
func batchFor(runID string, start time.Time, specs ...spanSpec) otlpout.Batch {
	c := ci.Context{Workflow: "ci", RunID: runID, Job: "build", Arch: "X64", OS: "Linux"}
	b := otlpout.Batch{Resource: otlpout.NewResource(c, "test"), Scope: "pit.sectors"}
	n := byte(0)
	for _, s := range specs {
		n++
		id := []byte{n, 0, 0, 0, 0, 0, 0, 1}
		sp := &tracepb.Span{
			TraceId:           []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			SpanId:            id,
			Name:              s.name,
			StartTimeUnixNano: uint64(start.UnixNano()),
			EndTimeUnixNano:   uint64(start.Add(time.Duration(s.seconds * float64(time.Second))).UnixNano()),
		}
		if s.failed {
			sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR}
		}
		b.Spans = append(b.Spans, sp)
		if s.child != "" {
			b.Spans = append(b.Spans, &tracepb.Span{
				TraceId:           sp.TraceId,
				SpanId:            []byte{n, 0, 0, 0, 0, 0, 0, 2},
				ParentSpanId:      id,
				Name:              s.child,
				StartTimeUnixNano: sp.StartTimeUnixNano,
				EndTimeUnixNano:   sp.EndTimeUnixNano - 1,
			})
		}
	}
	return b
}

// history makes samples: n baseline runs of base seconds (older), then one recent run.
func history(n int, base, recent float64) []Sample {
	var s []Sample
	for i := 0; i < n; i++ {
		start := t0.Add(time.Duration(i) * time.Hour)
		s = append(s, Collect([]otlpout.Batch{batchFor(fmt.Sprint("r", i), start, spanSpec{name: "test", seconds: base})}, "")...)
	}
	start := t0.Add(time.Duration(n) * time.Hour)
	s = append(s, Collect([]otlpout.Batch{batchFor("recent", start, spanSpec{name: "test", seconds: recent})}, "")...)
	return s
}

func one(t *testing.T, rows []Row) Row {
	t.Helper()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	return rows[0]
}

func TestPercentileNearestRank(t *testing.T) {
	seq := func(n int) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = float64(i + 1)
		}
		return v
	}
	cases := []struct {
		name string
		in   []float64
		p    float64
		want float64
	}{
		{"10 p50", seq(10), 50, 5},
		{"10 p95", seq(10), 95, 10},
		{"20 p95", seq(20), 95, 19},
		{"1 p50", []float64{3}, 50, 3},
		{"1 p95", []float64{3}, 95, 3},
	}
	for _, c := range cases {
		got, ok := Percentile(c.in, c.p)
		if !ok || got != c.want {
			t.Errorf("%s: got %v %v, want %v", c.name, got, ok, c.want)
		}
	}
	if _, ok := Percentile(nil, 50); ok {
		t.Error("empty list must give false")
	}
}

func TestCollectKeys(t *testing.T) {
	b := batchFor("42", t0, spanSpec{name: "test", seconds: 5, child: "build"})
	got := Collect([]otlpout.Batch{b}, "file")
	if len(got) != 2 {
		t.Fatalf("samples = %d, want 2", len(got))
	}
	want := Key{Pipeline: "ci", Task: "build", Step: "test", Arch: "amd64", OS: "linux"}
	if got[0].Key != want {
		t.Errorf("key = %+v, want %+v", got[0].Key, want)
	}
	if got[1].Key.Step != "test / build" {
		t.Errorf("child label = %q", got[1].Key.Step)
	}
	if got[0].RunID != "42" || math.Abs(got[0].Seconds-5) > 1e-9 {
		t.Errorf("sample = %+v", got[0])
	}
}

func TestCollectFallbackRunID(t *testing.T) {
	b := batchFor("", t0, spanSpec{name: "test", seconds: 1})
	got := Collect([]otlpout.Batch{b}, "a/results.otlp.jsonl")
	if len(got) != 1 || got[0].RunID != "a/results.otlp.jsonl" {
		t.Fatalf("got %+v", got)
	}
}

func TestCollectSkipsBadSpan(t *testing.T) {
	b := batchFor("1", t0, spanSpec{name: "zero", seconds: 0}, spanSpec{name: "ok", seconds: 2})
	b.Spans = append(b.Spans, nil)
	b.Spans[0].EndTimeUnixNano = b.Spans[0].StartTimeUnixNano - 5
	got := Collect([]otlpout.Batch{b}, "")
	if len(got) != 1 || got[0].Key.Step != "ok" {
		t.Fatalf("got %+v", got)
	}
}

func TestCollectFixtures(t *testing.T) {
	files, _ := filepath.Glob("testdata/run-*.otlp.jsonl")
	if len(files) == 0 {
		t.Skip("no fixtures")
	}
	var all []Sample
	for _, f := range files {
		bs, _, err := otlpout.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, Collect(bs, f)...)
	}
	if len(all) == 0 {
		t.Fatal("no samples from the fixtures")
	}
	rows := Compare(all, DefaultOptions())
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
}

// TestMakeFixtures writes the fixture files. Run it with PIT_MAKE_FIXTURES=1.
func TestMakeFixtures(t *testing.T) {
	if os.Getenv("PIT_MAKE_FIXTURES") == "" {
		t.Skip("set PIT_MAKE_FIXTURES=1 to write the fixtures")
	}
	for i := 0; i < 3; i++ {
		path := filepath.Join("testdata", fmt.Sprintf("run-%d.otlp.jsonl", i+1))
		_ = os.Remove(path)
		b := batchFor(fmt.Sprint(100+i), t0.Add(time.Duration(i)*time.Hour),
			spanSpec{name: "test", seconds: 10 + float64(i), child: "build"})
		if err := otlpout.Append(path, b); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompareRegression(t *testing.T) {
	r := one(t, Compare(history(10, 10, 13), DefaultOptions()))
	if r.Verdict != VerdictRegression || math.Abs(r.Ratio-1.3) > 1e-9 || r.P50 != 10 || r.BaselineN != 10 || r.RecentN != 1 {
		t.Fatalf("row = %+v", r)
	}
}

func TestCompareOK(t *testing.T) {
	if r := one(t, Compare(history(10, 10, 11), DefaultOptions())); r.Verdict != VerdictOK {
		t.Fatalf("verdict = %s", r.Verdict)
	}
}

func TestCompareMinDelta(t *testing.T) {
	if r := one(t, Compare(history(10, 0.1, 0.2), DefaultOptions())); r.Verdict != VerdictOK {
		t.Fatalf("verdict = %s", r.Verdict)
	}
}

func TestCompareFewRuns(t *testing.T) {
	if r := one(t, Compare(history(3, 10, 100), DefaultOptions())); r.Verdict != VerdictFewRuns {
		t.Fatalf("verdict = %s", r.Verdict)
	}
}

func TestCompareImprovement(t *testing.T) {
	if r := one(t, Compare(history(10, 10, 7), DefaultOptions())); r.Verdict != VerdictImprovement {
		t.Fatalf("verdict = %s", r.Verdict)
	}
}

func TestCompareNoRecent(t *testing.T) {
	s := history(10, 10, 10)
	// The recent run has another step only.
	s[len(s)-1].Key.Step = "other"
	rows := Compare(s, DefaultOptions())
	var test *Row
	for i := range rows {
		if rows[i].Key.Step == "test" {
			test = &rows[i]
		}
	}
	if test == nil || test.Verdict != VerdictNoRecent {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestCompareSkipsFailed(t *testing.T) {
	s := history(10, 10, 10)
	s = append(s, Collect([]otlpout.Batch{batchFor("fail", t0.Add(100*time.Hour), spanSpec{name: "test", seconds: 1, failed: true})}, "")...)
	r := one(t, Compare(s, DefaultOptions()))
	if r.Recent != 10 || r.Verdict != VerdictOK {
		t.Fatalf("without the flag: %+v", r)
	}
	o := DefaultOptions()
	o.IncludeFailed = true
	r = one(t, Compare(s, o))
	if r.Recent != 1 {
		t.Fatalf("with the flag: %+v", r)
	}
}

func TestCompareMatrixMedian(t *testing.T) {
	var s []Sample
	for i, v := range []float64{8, 10, 30} {
		s = append(s, Sample{Key: Key{Step: "x"}, RunID: "r", Start: t0.Add(time.Duration(i) * time.Second), Seconds: v})
	}
	r := one(t, Compare(s, DefaultOptions()))
	if r.Recent != 10 || r.RecentN != 1 {
		t.Fatalf("row = %+v", r)
	}
}

func TestCompareRunOrder(t *testing.T) {
	var s []Sample
	// Given in a mixed order. The run "new" starts last.
	for _, c := range []struct {
		id string
		h  int
		v  float64
	}{{"b", 2, 10}, {"new", 9, 50}, {"a", 1, 10}, {"c", 3, 10}, {"d", 4, 10}, {"e", 5, 10}, {"f", 6, 10}} {
		s = append(s, Sample{Key: Key{Step: "x"}, RunID: c.id, Start: t0.Add(time.Duration(c.h) * time.Hour), Seconds: c.v})
	}
	r := one(t, Compare(s, DefaultOptions()))
	if r.Recent != 50 || r.BaselineN != 6 || r.Verdict != VerdictRegression {
		t.Fatalf("row = %+v", r)
	}
}

func TestCompareMaxRuns(t *testing.T) {
	o := DefaultOptions()
	r := one(t, Compare(history(40, 10, 10), o))
	if r.BaselineN != 30 {
		t.Fatalf("BaselineN = %d, want 30", r.BaselineN)
	}
}

func TestCompareSort(t *testing.T) {
	var s []Sample
	add := func(step string, base, recent float64) {
		for i := 0; i < 6; i++ {
			s = append(s, Sample{Key: Key{Step: step}, RunID: fmt.Sprint(step, i), Start: t0.Add(time.Duration(i) * time.Hour), Seconds: base})
		}
		s = append(s, Sample{Key: Key{Step: step}, RunID: "recent", Start: t0.Add(24 * time.Hour), Seconds: recent})
	}
	add("big", 100, 100)
	add("mid", 50, 50)
	add("small-reg", 5, 9)
	add("a-tie", 20, 20)
	add("b-tie", 20, 20)
	rows := Compare(s, DefaultOptions())
	var got []string
	for _, r := range rows {
		got = append(got, r.Key.Step)
	}
	want := []string{"small-reg", "big", "mid", "a-tie", "b-tie"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestCompareP95Stat(t *testing.T) {
	o := DefaultOptions()
	o.Stat = "p95"
	r := one(t, Compare(history(10, 10, 13), o))
	if r.Verdict != VerdictRegression {
		t.Fatalf("row = %+v", r)
	}
}
