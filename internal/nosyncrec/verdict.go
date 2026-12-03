// SPDX-License-Identifier: Apache-2.0

package nosyncrec

import (
	"fmt"
	"sort"
	"time"

	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// Verdict says what the skip mode saves at most.
type Verdict struct {
	Calls            uint64  // counted sync calls
	MaxSavingSeconds float64 // counted calls times the measured time of one call
}

// ComputeVerdict uses only the records of the count mode. Only in that mode
// the library calls the real function and measures the time of each call.
// For each call kind, it takes the mean time of one call and multiplies it
// by the number of calls. The result is an upper bound: skip mode removes the
// call, but the job can still wait on other work. It returns false when no
// record has the mode count.
func ComputeVerdict(recs []Record) (Verdict, bool) {
	calls := map[string]uint64{}
	nanos := map[string]uint64{}
	found := false
	for _, r := range recs {
		if r.Mode != "count" {
			continue
		}
		found = true
		for kind, n := range r.Calls {
			calls[kind] += n
			nanos[kind] += r.Nanos[kind]
		}
	}
	if !found {
		return Verdict{}, false
	}
	kinds := make([]string, 0, len(calls))
	for k := range calls {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	var v Verdict
	for _, k := range kinds {
		if calls[k] == 0 {
			continue
		}
		perCall := float64(nanos[k]) / 1e9 / float64(calls[k])
		v.Calls += calls[k]
		v.MaxSavingSeconds += float64(calls[k]) * perCall
	}
	return v, true
}

// VerdictText is the verdict line for the summary.
func VerdictText(seconds float64) string {
	s := fmt.Sprintf("fsync skip saves at most %.2f s.", seconds)
	if seconds < 1 {
		s += " Under 1 s: leave nosync off."
	}
	return s
}

// VerdictLog builds the log record of the verdict.
func VerdictLog(v Verdict, now time.Time) *logspb.LogRecord {
	ts := uint64(now.UnixNano())
	return &logspb.LogRecord{
		TimeUnixNano: ts, ObservedTimeUnixNano: ts,
		SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_INFO, SeverityText: "INFO",
		EventName: semconv.PitcrewNosyncVerdict,
		Body:      &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: VerdictText(v.MaxSavingSeconds)}},
		Attributes: []*commonpb.KeyValue{{
			Key:   semconv.PitcrewNosyncSavingMax,
			Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v.MaxSavingSeconds}},
		}},
	}
}
