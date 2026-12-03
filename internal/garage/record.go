// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"os"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

func kv(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

// Record appends the results of an apply run to the results file.
func Record(c ci.Context, service, version string, results []Result) error {
	if len(results) == 0 {
		return nil
	}
	now := uint64(time.Now().UnixNano())
	var logs []*logspb.LogRecord
	for _, r := range results {
		sev, text := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
		switch r.Result {
		case Failed:
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "ERROR"
		case Skipped:
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "WARN"
		}
		logs = append(logs, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: sev, SeverityText: text,
			EventName: semconv.PitcrewGarageApply,
			Body:      &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: service + " " + r.Setting + ": " + r.Result}},
			Attributes: []*commonpb.KeyValue{
				kv(semconv.PitcrewGarageService, service),
				kv(semconv.PitcrewGarageSetting, r.Setting),
				kv(semconv.PitcrewGarageResult, r.Result),
				kv(semconv.PitcrewGarageReason, r.Reason),
			},
		})
	}
	b := otlpout.Batch{Resource: otlpout.NewResource(c, version), Scope: "pit.garage", Logs: logs}
	return otlpout.Append(ci.ResultsFile(c, os.Getenv), b)
}
