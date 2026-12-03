// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func result(exit int) StepResult {
	s := time.Unix(100, 0)
	return StepResult{
		Name: "test", Program: "sh", Start: s, End: s.Add(10 * time.Second), ExitCode: exit,
		Interval: time.Second,
		Phases: []Phase{
			{"a", s, s.Add(4 * time.Second)},
			{"b", s.Add(4 * time.Second), s.Add(10 * time.Second)},
		},
		Samples: []Sample{
			{Time: s, CPU: CPU{User: 1.0}, Mem: Mem{Available: 100}, HasMem: true},
			{Time: s.Add(10 * time.Second), CPU: CPU{User: 3.5}, Mem: Mem{Available: 50}, HasMem: true},
		},
	}
}

func TestBatchSpans(t *testing.T) {
	b := Batch(ci.Context{}, "dev", result(3))
	if b.Scope != "pit.sectors" || len(b.Spans) != 3 {
		t.Fatalf("scope %q spans %d", b.Scope, len(b.Spans))
	}
	root := b.Spans[0]
	if len(root.ParentSpanId) != 0 || root.Name != "test" || root.Kind != tracepb.Span_SPAN_KIND_INTERNAL ||
		root.Status.Code != tracepb.Status_STATUS_CODE_ERROR || len(root.TraceId) != 16 || len(root.SpanId) != 8 {
		t.Fatalf("root %+v", root)
	}
	for _, p := range b.Spans[1:] {
		if !bytes.Equal(p.ParentSpanId, root.SpanId) || !bytes.Equal(p.TraceId, root.TraceId) {
			t.Fatalf("phase %+v", p)
		}
	}
	if Batch(ci.Context{}, "dev", result(0)).Spans[0].Status.Code == tracepb.Status_STATUS_CODE_ERROR {
		t.Fatal("exit 0 must not be ERROR")
	}
}

func findMetric(b otlpout.Batch, name string) *metricspb.Metric {
	for _, m := range b.Metrics {
		if m.Name == name {
			return m
		}
	}
	return nil
}

func TestBatchMetrics(t *testing.T) {
	b := Batch(ci.Context{}, "dev", result(0))
	m := findMetric(b, semconv.PitcrewSectorsCpuTime)
	if m == nil {
		t.Fatal("no cpu metric")
	}
	var user []float64
	for _, dp := range m.GetSum().DataPoints {
		for _, kv := range dp.Attributes {
			if kv.Key == semconv.PitcrewSectorsCpuMode && kv.Value.GetStringValue() == "user" {
				user = append(user, dp.GetAsDouble())
			}
		}
	}
	if len(user) != 2 || user[0] != 0 || user[1] != 2.5 {
		t.Fatalf("user %v", user)
	}
	if findMetric(b, semconv.PitcrewSectorsPsiStallTime) != nil {
		t.Fatal("PSI metric without PSI")
	}
	if findMetric(b, semconv.PitcrewSectorsMemoryAvailable) == nil {
		t.Fatal("no memory gauge")
	}
	r := result(0)
	r.Samples = nil
	if len(Batch(ci.Context{}, "dev", r).Metrics) != 0 {
		t.Fatal("metrics without samples")
	}
}

func TestBatchRoundTrip(t *testing.T) {
	r := result(0)
	r.Samples[0].PSI = map[string]PSI{"io": {Some: 1, Full: 0.5, HasFull: true}}
	r.Samples[1].PSI = map[string]PSI{"io": {Some: 2, Full: 1, HasFull: true}}
	b := Batch(ci.Context{}, "dev", r)
	p := filepath.Join(t.TempDir(), "r.jsonl")
	if err := otlpout.Append(p, b); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := otlpout.ReadFile(p)
	if err != nil || skipped != 0 {
		t.Fatal(err, skipped)
	}
	var spans []*tracepb.Span
	var metrics []*metricspb.Metric
	for _, g := range got {
		spans = append(spans, g.Spans...)
		metrics = append(metrics, g.Metrics...)
	}
	if len(spans) != len(b.Spans) || len(metrics) != len(b.Metrics) {
		t.Fatalf("spans %d/%d metrics %d/%d", len(spans), len(b.Spans), len(metrics), len(b.Metrics))
	}
	for i := range spans {
		if !proto.Equal(spans[i], b.Spans[i]) {
			t.Fatalf("span %d differs", i)
		}
	}
	for i := range metrics {
		if !proto.Equal(metrics[i], b.Metrics[i]) {
			t.Fatalf("metric %d differs: %v vs %v", i, metrics[i], b.Metrics[i])
		}
	}
}

func TestBatchNoDiskNoMem(t *testing.T) {
	r := result(0)
	for i := range r.Samples {
		r.Samples[i].Mem, r.Samples[i].HasMem = Mem{}, false
	}
	b := Batch(ci.Context{}, "dev", r)
	for _, n := range []string{semconv.PitcrewSectorsDiskIo, semconv.PitcrewSectorsDiskBusyTime, semconv.PitcrewSectorsMemoryAvailable, semconv.PitcrewSectorsMemoryDirty} {
		if findMetric(b, n) != nil {
			t.Fatalf("metric %s without data", n)
		}
	}
	if findMetric(b, semconv.PitcrewSectorsCpuTime) == nil {
		t.Fatal("cpu metric lost")
	}
}

func TestErrorBatch(t *testing.T) {
	r := result(127)
	b := ErrorBatch(ci.Context{}, "dev", r, "cannot start x")
	if len(b.Spans) != 0 || len(b.Metrics) != 0 || len(b.Logs) != 1 || b.Logs[0].EventName != semconv.PitcrewSectorsError {
		t.Fatalf("batch %+v", b)
	}
}
