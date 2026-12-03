// SPDX-License-Identifier: Apache-2.0

// Package telemetry runs the runner probe and converts its output to OTLP.
package telemetry

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// ProbeSchema is the only probe schema that pit reads.
const ProbeSchema = "pitcrew.runner-probe/v1"

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// ParseProbe decodes probe JSON. Numbers keep their exact form.
func ParseProbe(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func toAny(v any) *commonpb.AnyValue {
	switch t := v.(type) {
	case nil:
		return &commonpb.AnyValue{}
	case bool:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: t}}
	case string:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: t}}
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: i}}
		}
		f, _ := t.Float64()
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: f}}
	case float64:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: t}}
	case []any:
		arr := &commonpb.ArrayValue{}
		for _, e := range t {
			arr.Values = append(arr.Values, toAny(e))
		}
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: arr}}
	case map[string]any:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: toKvlist(t)}}
	}
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: fmt.Sprint(v)}}
}

func toKvlist(m map[string]any) *commonpb.KeyValueList {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	l := &commonpb.KeyValueList{}
	for _, k := range keys {
		l.Values = append(l.Values, &commonpb.KeyValue{Key: k, Value: toAny(m[k])})
	}
	return l
}

func getStr(m map[string]any, section, key string) string {
	s, _ := dig(m, section, key).(string)
	return s
}

// Convert turns probe JSON into one batch: one snapshot log record and one span.
// It adds the probe attributes to a copy of res.
func Convert(probeJSON []byte, res *resourcepb.Resource) (otlpout.Batch, error) {
	probe, err := ParseProbe(probeJSON)
	if err != nil {
		return otlpout.Batch{}, fmt.Errorf("probe JSON: %w", err)
	}
	schema, _ := probe["schema"].(string)
	if schema != ProbeSchema {
		return otlpout.Batch{}, fmt.Errorf("unknown probe schema %q (want %s)", schema, ProbeSchema)
	}

	probe = Sanitize(probe)

	out := &resourcepb.Resource{}
	if res != nil {
		out.Attributes = append(out.Attributes, res.Attributes...)
	}
	for _, kv := range [][2]string{
		{"host.cpu.model.name", getStr(probe, "cpu", "model")},
		{"host.cpu.vendor.id", getStr(probe, "cpu", "vendor")},
		{"os.description", getStr(probe, "os", "pretty_name")},
		{semconv.PitcrewProbeSchema, schema},
	} {
		if kv[1] != "" {
			out.Attributes = append(out.Attributes, str(kv[0], kv[1]))
		}
	}

	start, end := probeTimes(probe)
	now := uint64(time.Now().UnixNano())
	if start == 0 {
		start, end = now, now
	}
	log := &logspb.LogRecord{
		TimeUnixNano: start, ObservedTimeUnixNano: now,
		SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
		EventName: semconv.PitcrewTelemetrySnapshot,
		Body:      &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: toKvlist(probe)}},
	}
	span := &tracepb.Span{
		TraceId: randBytes(16), SpanId: randBytes(8),
		Name: "pit telemetry", Kind: tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: start, EndTimeUnixNano: end,
	}
	return otlpout.Batch{Resource: out, Scope: "pit.telemetry", Logs: []*logspb.LogRecord{log}, Spans: []*tracepb.Span{span}}, nil
}

func probeTimes(probe map[string]any) (start, end uint64) {
	var ms int64
	if n, ok := dig(probe, "meta", "start_ms").(json.Number); ok {
		ms, _ = n.Int64()
	}
	if ms == 0 {
		if s := getStr(probe, "meta", "start_utc"); s != "" {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				ms = t.UnixMilli()
			}
		}
	}
	if ms <= 0 {
		return 0, 0
	}
	var total int64
	if n, ok := dig(probe, "probe", "total_ms").(json.Number); ok {
		total, _ = n.Int64()
	}
	start = uint64(ms) * 1_000_000
	return start, start + uint64(total)*1_000_000
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(errors.New("no random bytes"))
	}
	return b
}

// FindingLogs converts findings to log records.
func FindingLogs(fs []Finding) []*logspb.LogRecord {
	now := uint64(time.Now().UnixNano())
	var out []*logspb.LogRecord
	for _, f := range fs {
		sev := logspb.SeverityNumber_SEVERITY_NUMBER_INFO
		if f.Severity == "WARN" {
			sev = logspb.SeverityNumber_SEVERITY_NUMBER_WARN
		}
		body := f.Message
		if f.Hint != "" {
			body += " Hint: " + f.Hint
		}
		out = append(out, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: sev, SeverityText: f.Severity,
			EventName:  semconv.PitcrewDoctorFinding,
			Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: body}},
			Attributes: []*commonpb.KeyValue{str(semconv.PitcrewDoctorCheck, f.Check)},
		})
	}
	return out
}
