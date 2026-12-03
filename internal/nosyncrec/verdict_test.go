// SPDX-License-Identifier: Apache-2.0

package nosyncrec

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/semconv"
)

func TestVerdictCountMode(t *testing.T) {
	recs := []Record{
		{Comm: "dpkg", Mode: "count", Calls: map[string]uint64{"fsync": 4, "fdatasync": 2}, Nanos: map[string]uint64{"fsync": 2_000_000_000, "fdatasync": 500_000_000}},
		{Comm: "dpkg", Mode: "count", Calls: map[string]uint64{"fsync": 6}, Nanos: map[string]uint64{"fsync": 4_000_000_000}},
	}
	v, ok := ComputeVerdict(recs)
	if !ok {
		t.Fatal("no verdict")
	}
	if v.Calls != 12 {
		t.Errorf("calls = %d, want 12", v.Calls)
	}
	// fsync: 6 s in 10 calls; fdatasync: 0.5 s in 2 calls.
	if math.Abs(v.MaxSavingSeconds-6.5) > 1e-9 {
		t.Errorf("saving = %v, want 6.5", v.MaxSavingSeconds)
	}
}

func TestVerdictIgnoresSkipMode(t *testing.T) {
	recs := []Record{{Comm: "dpkg", Mode: "skip", Calls: map[string]uint64{"fsync": 4}, Nanos: map[string]uint64{"fsync": 100}}}
	if _, ok := ComputeVerdict(recs); ok {
		t.Fatal("skip mode records must give no verdict")
	}
	if _, ok := ComputeVerdict(nil); ok {
		t.Fatal("no records must give no verdict")
	}
}

func TestVerdictZeroCalls(t *testing.T) {
	recs := []Record{{Mode: "count", Calls: map[string]uint64{"fsync": 0}, Nanos: map[string]uint64{"fsync": 0}}}
	v, ok := ComputeVerdict(recs)
	if !ok || v.MaxSavingSeconds != 0 || v.Calls != 0 {
		t.Fatalf("v = %+v, ok = %v", v, ok)
	}
}

func TestVerdictText(t *testing.T) {
	if got := VerdictText(12.345, 0); got != "fsync skip saves at most 12.35 s." {
		t.Errorf("got %q", got)
	}
	got := VerdictText(0.4, 0)
	if !strings.HasPrefix(got, "fsync skip saves at most 0.40 s.") || !strings.Contains(got, "leave nosync off") {
		t.Errorf("got %q", got)
	}
}

func TestVerdictLog(t *testing.T) {
	l := VerdictLog(Verdict{Calls: 3, MaxSavingSeconds: 2.5}, time.Unix(100, 0))
	if l.EventName != semconv.PitcrewNosyncVerdict {
		t.Errorf("event = %q", l.EventName)
	}
	var got float64
	for _, kv := range l.Attributes {
		if kv.Key == semconv.PitcrewNosyncSavingMax {
			got = kv.Value.GetDoubleValue()
		}
	}
	if got != 2.5 {
		t.Errorf("attribute = %v", got)
	}
	if l.Body.GetStringValue() != VerdictLine(2.5) {
		t.Errorf("body = %q", l.Body.GetStringValue())
	}
}

func TestVerdictOpenSync(t *testing.T) {
	recs := []Record{{Mode: "count", Calls: map[string]uint64{"fsync": 1, "open_sync": 3}, Nanos: map[string]uint64{"fsync": 100_000_000, "open_sync": 0}}}
	v, ok := ComputeVerdict(recs)
	if !ok || v.OpenSyncCalls != 3 || v.Calls != 1 {
		t.Fatalf("v = %+v", v)
	}
	text := VerdictText(v.MaxSavingSeconds, v.OpenSyncCalls)
	if strings.Contains(text, "leave nosync off") {
		t.Errorf("advice with O_SYNC files: %q", text)
	}
	if !strings.Contains(text, "limit is unknown") || !strings.Contains(text, "3 files") {
		t.Errorf("text = %q", text)
	}
	// The event body never holds the advice: it is the same for each conversion.
	if body := VerdictLog(Verdict{MaxSavingSeconds: 0.2}, time.Unix(1, 0)).Body.GetStringValue(); strings.Contains(body, "leave") {
		t.Errorf("body = %q", body)
	}
}
