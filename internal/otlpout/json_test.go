// SPDX-License-Identifier: Apache-2.0

package otlpout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func wireBatch() Batch {
	res := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{stringKV("k", "v")}}
	return Batch{
		Resource: res,
		Scope:    "s",
		Logs: []*logspb.LogRecord{{
			TimeUnixNano: 5, SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_WARN, SeverityText: "WARN",
			Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "hi"}},
		}},
		Spans: []*tracepb.Span{{
			TraceId: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			SpanId:  []byte{1, 2, 3, 4, 5, 6, 7, 8},
			Name:    "n", Kind: tracepb.Span_SPAN_KIND_INTERNAL,
			StartTimeUnixNano: 1, EndTimeUnixNano: 2,
		}},
	}
}

func decode(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func equalJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	g, w := decode(t, got), decode(t, []byte(want))
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Fatalf("got  %s\nwant %s", gb, wb)
	}
}

// The expected text is written by hand from the OTLP/JSON rules: integer
// enums, hex trace and span IDs, 64-bit integers as strings.
func TestWireFormat(t *testing.T) {
	lines, err := Lines(wireBatch())
	if err != nil || len(lines) != 2 {
		t.Fatalf("%v %d", err, len(lines))
	}
	equalJSON(t, lines[0], `{"resourceLogs":[{"resource":{"attributes":[{"key":"k","value":{"stringValue":"v"}}]},
"scopeLogs":[{"scope":{"name":"s"},"logRecords":[{"timeUnixNano":"5","severityNumber":13,"severityText":"WARN","body":{"stringValue":"hi"}}],
"schemaUrl":"https://opentelemetry.io/schemas/1.45.0"}],"schemaUrl":"https://opentelemetry.io/schemas/1.45.0"}]}`)
	equalJSON(t, lines[1], `{"resourceSpans":[{"resource":{"attributes":[{"key":"k","value":{"stringValue":"v"}}]},
"scopeSpans":[{"scope":{"name":"s"},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"n","kind":1,"startTimeUnixNano":"1","endTimeUnixNano":"2"}],
"schemaUrl":"https://opentelemetry.io/schemas/1.45.0"}],"schemaUrl":"https://opentelemetry.io/schemas/1.45.0"}]}`)
}

func TestWireRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	b := wireBatch()
	if err := Append(path, b); err != nil {
		t.Fatal(err)
	}
	got, bad, err := ReadFile(path)
	if err != nil || bad != 0 || len(got) != 2 {
		t.Fatalf("%v %d %d", err, bad, len(got))
	}
	if !proto.Equal(got[1].Spans[0], b.Spans[0]) || !proto.Equal(got[0].Logs[0], b.Logs[0]) {
		t.Fatal("round trip changed the data")
	}
}

func TestReadAcceptsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	line := `{"resourceLogs":[{"futureField":1,"scopeLogs":[{"logRecords":[{"body":{"stringValue":"x"},"other":2}]}]}]}` + "\n"
	os.WriteFile(path, []byte(line), 0o600)
	got, bad, _ := ReadFile(path)
	if bad != 0 || len(got) != 1 {
		t.Fatalf("bad=%d got=%d", bad, len(got))
	}
}

func TestAppendAfterPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	os.WriteFile(path, []byte(`{"resourceLogs":[{"res`), 0o600)
	if err := Append(path, wireBatch()); err != nil {
		t.Fatal(err)
	}
	got, bad, _ := ReadFile(path)
	if bad != 1 || len(got) != 2 {
		t.Fatalf("bad=%d got=%d", bad, len(got))
	}
}

var _ = ci.Context{}
