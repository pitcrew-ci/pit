// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"crypto/rand"
	"os"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// Scope is the instrumentation scope of the signals.
const Scope = "pit.garage"

func sKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func iKV(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

func randID(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// Record appends one span for the operation to the results file. It adds one
// log record when the server refused the strategy. A failed operation gets the
// status ERROR with the scrubbed text of opErr.
func Record(c ci.Context, version string, out Outcome, opErr error) error {
	start, end := out.Start, out.End
	if start.IsZero() {
		start = time.Now()
	}
	if end.IsZero() {
		end = time.Now()
	}
	attrs := []*commonpb.KeyValue{
		sKV("db.system.name", "postgresql"),
		sKV(semconv.PitcrewGaragePgOperation, out.Operation),
		iKV(semconv.PitcrewGaragePgDatabaseCount, int64(len(out.Databases))),
	}
	if out.Strategy != "" {
		attrs = append(attrs, sKV(semconv.PitcrewGaragePgStrategy, out.Strategy))
	}
	if out.Reflink != "" {
		attrs = append(attrs, sKV(semconv.PitcrewGaragePgReflink, out.Reflink))
	}
	if out.VersionNum != 0 {
		attrs = append(attrs, iKV(semconv.PitcrewGaragePgServerVersionNum, int64(out.VersionNum)))
	}
	status := &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	if opErr != nil {
		status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: ci.Scrub(opErr.Error(), os.Getenv)}
	}
	trace, span := randID(16), randID(8)
	b := otlpout.Batch{
		Resource: otlpout.NewResource(c, version),
		Scope:    Scope,
		Spans: []*tracepb.Span{{
			TraceId: trace, SpanId: span,
			Name:              "pit garage pg-template " + out.Operation,
			Kind:              tracepb.Span_SPAN_KIND_CLIENT,
			StartTimeUnixNano: uint64(start.UnixNano()), EndTimeUnixNano: uint64(end.UnixNano()),
			Status: status, Attributes: attrs,
		}},
	}
	if out.Fallback != "" {
		now := uint64(end.UnixNano())
		b.Logs = []*logspb.LogRecord{{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_WARN, SeverityText: "WARN",
			EventName: semconv.PitcrewGaragePgFallback,
			TraceId:   trace, SpanId: span,
			Body:       &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "the server refused strategy " + out.Fallback + "; pit used the legacy statement"}},
			Attributes: []*commonpb.KeyValue{sKV(semconv.PitcrewGaragePgStrategy, out.Fallback)},
		}}
	}
	return otlpout.Append(ci.ResultsFile(c, os.Getenv), b)
}
