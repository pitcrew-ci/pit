// SPDX-License-Identifier: Apache-2.0

package nosyncrec

import (
	"sort"
	"time"

	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

type key struct{ comm, kind, mode string }

// Metrics converts records to two cumulative sums: the number of calls and
// the time in the calls (in seconds). It adds the values of all processes
// with the same program, call kind and mode.
func Metrics(recs []Record, now time.Time) []*metricspb.Metric {
	calls := map[key]uint64{}
	nanos := map[key]uint64{}
	for _, r := range recs {
		for kind, n := range r.Calls {
			k := key{r.Comm, kind, r.Mode}
			calls[k] += n
			nanos[k] += r.Nanos[kind]
		}
	}
	if len(calls) == 0 {
		return nil
	}
	keys := make([]key, 0, len(calls))
	for k := range calls {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.comm != b.comm {
			return a.comm < b.comm
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		return a.mode < b.mode
	})

	ts := uint64(now.UnixNano())
	var cp []*metricspb.NumberDataPoint
	var dp []*metricspb.NumberDataPoint
	for _, k := range keys {
		attrs := []*commonpb.KeyValue{
			str("process.executable.name", k.comm),
			str(semconv.PitcrewNosyncKind, k.kind),
			str(semconv.PitcrewNosyncMode, k.mode),
		}
		cp = append(cp, &metricspb.NumberDataPoint{
			Attributes: attrs, TimeUnixNano: ts,
			Value: &metricspb.NumberDataPoint_AsInt{AsInt: int64(calls[k])},
		})
		dp = append(dp, &metricspb.NumberDataPoint{
			Attributes: attrs, TimeUnixNano: ts,
			Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: float64(nanos[k]) / 1e9},
		})
	}
	return []*metricspb.Metric{
		{
			Name: semconv.PitcrewNosyncCalls, Unit: "{call}",
			Description: "Number of sync calls that libnosync handled.",
			Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				DataPoints: cp, IsMonotonic: true,
				AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE,
			}},
		},
		{
			Name: semconv.PitcrewNosyncDuration, Unit: "s",
			Description: "Time that the sync calls took.",
			Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
				DataPoints: dp, IsMonotonic: true,
				AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE,
			}},
		},
	}
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}
