// SPDX-License-Identifier: Apache-2.0

package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/nosyncrec"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	"github.com/pitcrew-ci/pit/internal/telemetry"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

func s(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// fixtureBatches builds batches with all signal types, through a results file.
func fixtureBatches(t *testing.T) []otlpout.Batch {
	t.Helper()
	res := otlpout.NewResource(ci.Context{}, "test")
	path := filepath.Join(t.TempDir(), "results.otlp.jsonl")

	undercut := otlpout.Batch{Resource: res, Scope: "t", Logs: []*logspb.LogRecord{{
		EventName: semconv.PitcrewUndercutEvent, SeverityText: "INFO",
		Attributes: []*commonpb.KeyValue{
			s(semconv.PitcrewUndercutAction, "nosync"), s(semconv.PitcrewUndercutResult, "applied"),
			s(semconv.PitcrewUndercutReason, "mode skip"),
		},
	}}}
	probe, err := os.ReadFile("../telemetry/testdata/probe-noisy.json")
	if err != nil {
		t.Fatal(err)
	}
	tb, err := telemetry.Convert(probe, res)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := telemetry.ParseProbe(probe)
	doctor := otlpout.Batch{Resource: res, Scope: "t", Logs: telemetry.FindingLogs(telemetry.Doctor(m))}
	recs, _, err := nosyncrec.ParseDir("../nosyncrec/testdata")
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlpout.Batch{Resource: res, Scope: "t", Metrics: nosyncrec.Metrics(recs, time.Now())}

	for _, b := range []otlpout.Batch{undercut, tb, doctor, metrics} {
		if err := otlpout.Append(path, b); err != nil {
			t.Fatal(err)
		}
	}
	bs, _, err := otlpout.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bs
}

func TestMarkdownSections(t *testing.T) {
	md := Markdown(fixtureBatches(t))
	for _, h := range []string{"## Undercut", "## Sync calls", "## Doctor", "## Runner"} {
		if !strings.Contains(md, h) {
			t.Fatalf("missing %q in:\n%s", h, md)
		}
	}
	if !strings.Contains(md, "dpkg") || !strings.Contains(md, "Example CPU Model") {
		t.Fatalf("content missing:\n%s", md)
	}
}

func TestMarkdownEmpty(t *testing.T) {
	if got := strings.TrimSpace(Markdown(nil)); got != "No PitCrew results." {
		t.Fatal(got)
	}
}

func TestMarkdownOmitsEmptySections(t *testing.T) {
	bs := fixtureBatches(t)
	var only []otlpout.Batch
	for _, b := range bs {
		if len(b.Metrics) > 0 {
			only = append(only, b)
		}
	}
	md := Markdown(only)
	if strings.Contains(md, "## Doctor") || strings.Contains(md, "## Undercut") || !strings.Contains(md, "## Sync calls") {
		t.Fatal(md)
	}
}

func TestSimpleJSON(t *testing.T) {
	data, err := Simple(fixtureBatches(t))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Resource map[string]any `json:"resource"`
		Logs     []struct {
			Event      string         `json:"event"`
			Attributes map[string]any `json:"attributes"`
		} `json:"logs"`
		Metrics []struct {
			Name   string `json:"name"`
			Points []struct {
				Attributes map[string]any `json:"attributes"`
				Value      float64        `json:"value"`
			} `json:"points"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Resource["service.name"] != "pit" || len(doc.Logs) == 0 || len(doc.Metrics) != 2 {
		t.Fatalf("%s", data)
	}
	if doc.Metrics[0].Name != "pitcrew.nosync.calls" || len(doc.Metrics[0].Points) == 0 {
		t.Fatalf("%s", data)
	}
}

func TestRunnerIgnoresTelemetryError(t *testing.T) {
	res := otlpout.NewResource(ci.Context{}, "test")
	b := otlpout.Batch{Resource: res, Scope: "t", Logs: []*logspb.LogRecord{{
		EventName: semconv.PitcrewTelemetryError, SeverityText: "ERROR",
		Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "telemetry failed"}},
	}}}
	if md := Markdown([]otlpout.Batch{b}); strings.Contains(md, "## Runner") {
		t.Fatal(md)
	}
}

func TestMarkdownVerdict(t *testing.T) {
	res := otlpout.NewResource(ci.Context{}, "test")
	path := filepath.Join(t.TempDir(), "results.otlp.jsonl")
	for _, sec := range []float64{3.5, 1.25} {
		b := otlpout.Batch{Resource: res, Scope: "t", Logs: []*logspb.LogRecord{
			nosyncrec.VerdictLog(nosyncrec.Verdict{Calls: 2, MaxSavingSeconds: sec}, time.Now())}}
		if err := otlpout.Append(path, b); err != nil {
			t.Fatal(err)
		}
	}
	bs, _, err := otlpout.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	md := Markdown(bs)
	if !strings.Contains(md, "fsync skip saves at most 4.75 s.") {
		t.Fatalf("verdict missing in:\n%s", md)
	}
}

func TestMarkdownVerdictSumsTheAdviceOnce(t *testing.T) {
	res := otlpout.NewResource(ci.Context{}, "test")
	path := filepath.Join(t.TempDir(), "results.otlp.jsonl")
	for i := 0; i < 2; i++ { // two conversions of 0.6 s: the total is above 1 s
		b := otlpout.Batch{Resource: res, Scope: "t", Logs: []*logspb.LogRecord{
			nosyncrec.VerdictLog(nosyncrec.Verdict{MaxSavingSeconds: 0.6}, time.Now())}}
		if err := otlpout.Append(path, b); err != nil {
			t.Fatal(err)
		}
	}
	bs, _, _ := otlpout.ReadFile(path)
	md := Markdown(bs)
	if !strings.Contains(md, "at most 1.20 s.") || strings.Contains(md, "leave nosync off") {
		t.Fatalf("md:\n%s", md)
	}
}

func TestMarkdownNoVerdictWithoutCountData(t *testing.T) {
	if md := Markdown(fixtureBatches(t)); strings.Contains(md, "fsync skip saves") {
		t.Fatalf("unexpected verdict:\n%s", md)
	}
}

func runBatch(run string, ts uint64, action string) otlpout.Batch {
	attrs := []*commonpb.KeyValue{
		{Key: semconv.PitcrewUndercutAction, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: action}}},
		{Key: semconv.PitcrewUndercutResult, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "applied"}}},
	}
	if run != "" {
		attrs = append(attrs, &commonpb.KeyValue{Key: semconv.PitcrewUndercutRun, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: run}}})
	}
	return otlpout.Batch{Logs: []*logspb.LogRecord{{
		TimeUnixNano: ts, EventName: semconv.PitcrewUndercutEvent, Attributes: attrs,
		Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: action}},
	}}}
}

func TestMarkdownLatestUndercutRunOnly(t *testing.T) {
	bs := []otlpout.Batch{runBatch("100", 100, "nosync"), runBatch("200", 200, "tmpfs"), runBatch("200", 200, "hygiene")}
	md := Markdown(bs)
	if strings.Contains(md, "| nosync |") || !strings.Contains(md, "| tmpfs |") || !strings.Contains(md, "| hygiene |") {
		t.Fatal(md)
	}
}

func TestMarkdownKeepsRowsWithoutRunID(t *testing.T) {
	bs := []otlpout.Batch{runBatch("", 100, "nosync"), runBatch("", 200, "nosync")}
	if n := strings.Count(Markdown(bs), "| nosync |"); n != 2 {
		t.Fatalf("want 2 rows, got %d", n)
	}
}

func TestMarkdownCutoffDropsOlderSyncData(t *testing.T) {
	point := func(ts uint64, v int64) *metricspb.NumberDataPoint {
		return &metricspb.NumberDataPoint{TimeUnixNano: ts, Value: &metricspb.NumberDataPoint_AsInt{AsInt: v},
			Attributes: []*commonpb.KeyValue{s("process.executable.name", "git")}}
	}
	metric := func(ts uint64, v int64) otlpout.Batch {
		return otlpout.Batch{Metrics: []*metricspb.Metric{{Name: semconv.PitcrewNosyncCalls,
			Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{DataPoints: []*metricspb.NumberDataPoint{point(ts, v)}}}}}}
	}
	verdict := func(ts uint64, sec float64) otlpout.Batch {
		return otlpout.Batch{Logs: []*logspb.LogRecord{{TimeUnixNano: ts, EventName: semconv.PitcrewNosyncVerdict,
			Attributes: []*commonpb.KeyValue{{Key: semconv.PitcrewNosyncSavingMax, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: sec}}}}}}}
	}
	bs := []otlpout.Batch{metric(50, 100), verdict(60, 9), runBatch("200", 200, "nosync"), metric(250, 3), verdict(260, 2)}
	md := Markdown(bs)
	if !strings.Contains(md, "| git | 3 |") || !strings.Contains(md, "saves at most 2.00 s") {
		t.Fatal(md)
	}
}

func TestMarkdownRevertRunDoesNotHideApply(t *testing.T) {
	// A revert record has no run id, so the apply run stays the latest run.
	bs := []otlpout.Batch{runBatch("100", 100, "nosync"), runBatch("", 200, "revert")}
	md := Markdown(bs)
	if !strings.Contains(md, "| nosync |") || !strings.Contains(md, "| revert |") {
		t.Fatal(md)
	}
}

func TestMarkdownGarageSection(t *testing.T) {
	b := otlpout.Batch{Logs: []*logspb.LogRecord{{
		EventName: semconv.PitcrewGarageApply,
		Attributes: []*commonpb.KeyValue{
			{Key: semconv.PitcrewGarageService, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "postgres"}}},
			{Key: semconv.PitcrewGarageSetting, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "fsync"}}},
			{Key: semconv.PitcrewGarageResult, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "applied"}}},
		},
	}}}
	md := Markdown([]otlpout.Batch{b})
	if !strings.Contains(md, "## Garage") || !strings.Contains(md, "| postgres | fsync | applied |") {
		t.Fatal(md)
	}
}
