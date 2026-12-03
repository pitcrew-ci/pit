// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestAppendRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "results.otlp.jsonl")

	res := NewResource(ci.Context{Repository: "pitcrew-ci/pit"}, "0.1.0")
	b1 := Batch{
		Resource: res,
		Scope:    "pit.undercut",
		Logs: []*logspb.LogRecord{
			{
				TimeUnixNano: 1700000000000000000,
				SeverityText: "INFO",
				Body:         &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "applied nosync"}},
			},
		},
	}
	b2 := Batch{
		Resource: res,
		Scope:    "pit.telemetry",
		Metrics: []*metricspb.Metric{
			{
				Name: "pitcrew.nosync.calls",
				Unit: "{call}",
				Data: &metricspb.Metric_Sum{
					Sum: &metricspb.Sum{
						IsMonotonic: true,
						DataPoints: []*metricspb.NumberDataPoint{
							{Value: &metricspb.NumberDataPoint_AsInt{AsInt: 7}},
						},
					},
				},
			},
		},
	}
	b3 := Batch{
		Resource: res,
		Scope:    "pit.garage",
		Spans: []*tracepb.Span{
			{
				TraceId: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
				SpanId:  []byte{1, 2, 3, 4, 5, 6, 7, 8},
				Name:    "doctor",
			},
		},
	}

	if err := Append(path, b1); err != nil {
		t.Fatalf("Append(b1) error = %v", err)
	}
	if err := Append(path, b2); err != nil {
		t.Fatalf("Append(b2) error = %v", err)
	}
	if err := Append(path, b3); err != nil {
		t.Fatalf("Append(b3) error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %o, want 0600", info.Mode().Perm())
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(raw) error = %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("line count = %d, want 3", len(lines))
	}

	got, skipped, err := ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if skipped != 0 {
		t.Fatalf("skipped = %d, want 0", skipped)
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3", len(got))
	}

	if !proto.Equal(got[0].Resource, b1.Resource) || got[0].Scope != b1.Scope || len(got[0].Logs) != 1 || !proto.Equal(got[0].Logs[0], b1.Logs[0]) {
		t.Fatalf("batch 0 mismatch: got %+v", got[0])
	}
	if !proto.Equal(got[1].Resource, b2.Resource) || got[1].Scope != b2.Scope || len(got[1].Metrics) != 1 || !proto.Equal(got[1].Metrics[0], b2.Metrics[0]) {
		t.Fatalf("batch 1 mismatch: got %+v", got[1])
	}
	if !proto.Equal(got[2].Resource, b3.Resource) || got[2].Scope != b3.Scope || len(got[2].Spans) != 1 || !proto.Equal(got[2].Spans[0], b3.Spans[0]) {
		t.Fatalf("batch 2 mismatch: got %+v", got[2])
	}
}

func TestReadSkipsBadLines(t *testing.T) {
	got, skipped, err := ReadFile(filepath.Join("testdata", "with_bad_line.otlp.jsonl"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1", skipped)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2", len(got))
	}
}

func TestReadFileMax(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.otlp.jsonl")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", 100)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadFileMax(p, 50); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("err = %v", err)
	}
	if _, skipped, err := ReadFileMax(p, 200); err != nil || skipped != 1 {
		t.Fatalf("skipped %d, err %v", skipped, err)
	}
}
