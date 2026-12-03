// SPDX-License-Identifier: Apache-2.0

package laps

import (
	"fmt"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// Batch makes one log record for each regression and improvement row.
// When there is no such row, the batch is empty and Append writes nothing.
func Batch(c ci.Context, version string, rows []Row, o Options) otlpout.Batch {
	b := otlpout.Batch{Resource: otlpout.NewResource(c, version), Scope: "pit.laps"}
	now := uint64(time.Now().UnixNano())
	for _, r := range rows {
		sev, text := logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "INFO"
		switch r.Verdict {
		case VerdictRegression:
			sev, text = logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "WARN"
		case VerdictImprovement:
		default:
			continue
		}
		b.Logs = append(b.Logs, &logspb.LogRecord{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: sev, SeverityText: text,
			EventName: semconv.PitcrewLapsVerdictEvent,
			Body:      strVal(fmt.Sprintf("%s: %s, recent %.2f s, ratio %.2f", r.Key.Step, r.Verdict, r.Recent, r.Ratio)),
			Attributes: []*commonpb.KeyValue{
				kvStr(semconv.PitcrewLapsStep, r.Key.Step),
				kvStr(semconv.PitcrewLapsVerdict, r.Verdict),
				kvStr(semconv.PitcrewLapsStat, o.Stat),
				kvInt(semconv.PitcrewLapsBaselineCount, int64(r.BaselineN)),
				kvDouble(semconv.PitcrewLapsBaselineP50, r.P50),
				kvDouble(semconv.PitcrewLapsBaselineP95, r.P95),
				kvInt(semconv.PitcrewLapsRecentCount, int64(r.RecentN)),
				kvDouble(semconv.PitcrewLapsRecentDuration, r.Recent),
				kvDouble(semconv.PitcrewLapsRatio, r.Ratio),
			},
		})
	}
	return b
}

func strVal(s string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
}

func kvStr(k, v string) *commonpb.KeyValue { return &commonpb.KeyValue{Key: k, Value: strVal(v)} }

func kvInt(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

func kvDouble(k string, v float64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v}}}
}
