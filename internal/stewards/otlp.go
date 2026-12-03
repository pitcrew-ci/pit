// SPDX-License-Identifier: Apache-2.0

package stewards

import (
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// Scope is the OTLP instrumentation scope of the stewards records.
const Scope = "pit.stewards"

func sv(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func iv(k string, v int) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: int64(v)}}}
}

// Batch writes one log record for each finding. With no finding it writes one
// INFO record with the body "no findings".
func Batch(c ci.Context, version string, fs []Finding) otlpout.Batch {
	now := uint64(time.Now().UnixNano())
	b := otlpout.Batch{Resource: otlpout.NewResource(c, version), Scope: Scope}
	body := func(s string) *commonpb.AnyValue {
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
	}
	if len(fs) == 0 {
		b.Logs = []*logspb.LogRecord{{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
			Body: body("no findings"),
		}}
		return b
	}
	for _, f := range fs {
		sev, text := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
		switch f.Level {
		case LevelError:
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
		case LevelWarning:
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "WARN"
		}
		attrs := []*commonpb.KeyValue{
			sv(semconv.PitcrewStewardsRuleId, f.RuleID),
			sv(semconv.PitcrewStewardsRuleName, f.RuleName),
			sv(semconv.PitcrewStewardsLevel, f.Level),
			sv("code.file.path", f.Path),
			iv("code.line.number", f.Pos.Line),
		}
		if f.Job != "" {
			attrs = append(attrs, sv(semconv.PitcrewStewardsJob, f.Job))
		}
		b.Logs = append(b.Logs, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: sev, SeverityText: text,
			EventName:  semconv.PitcrewStewardsFinding,
			Body:       body(f.Message),
			Attributes: attrs,
		})
	}
	return b
}
