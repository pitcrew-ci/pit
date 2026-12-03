// SPDX-License-Identifier: Apache-2.0

package nosyncrec

import (
	"fmt"
	"time"

	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// Verdict says what the skip mode saves at most.
type Verdict struct {
	Calls            uint64  // counted sync calls, without open_sync
	MaxSavingSeconds float64 // the measured time of the counted calls
	// OpenSyncCalls is the number of files opened with O_SYNC or O_DSYNC.
	// libnosync does not time their writes, so the saving of skip is unknown
	// for them, and MaxSavingSeconds is not an upper bound when it is above 0.
	OpenSyncCalls uint64
}

// ComputeVerdict uses only the records of the count mode. Only in that mode
// the library calls the real function and measures the time of each call.
// The time of the counted calls is the number of calls times the mean time of
// one call, which is the sum of the measured times. It returns false when no
// record has the mode count.
//
// The result is an upper bound only for the call kinds that libnosync times.
// It does not time the writes of a file that is open with O_SYNC or O_DSYNC.
// The count of those files is in OpenSyncCalls.
func ComputeVerdict(recs []Record) (Verdict, bool) {
	var v Verdict
	var nanos uint64
	found := false
	for _, r := range recs {
		if r.Mode != "count" {
			continue
		}
		found = true
		for kind, n := range r.Calls {
			if kind == "open_sync" {
				v.OpenSyncCalls += n
				continue
			}
			v.Calls += n
			nanos += r.Nanos[kind]
		}
	}
	if !found {
		return Verdict{}, false
	}
	v.MaxSavingSeconds = float64(nanos) / 1e9
	return v, true
}

// VerdictLine is the verdict. The event body has this text.
func VerdictLine(seconds float64) string {
	return fmt.Sprintf("fsync skip saves at most %.2f s.", seconds)
}

// VerdictText is the verdict line and the advice for the summary.
// With files that use O_SYNC or O_DSYNC, the limit is unknown and pit gives no advice.
func VerdictText(seconds float64, openSync uint64) string {
	s := VerdictLine(seconds)
	switch {
	case openSync > 0:
		s += fmt.Sprintf(" The limit is unknown: %d files were opened with O_SYNC or O_DSYNC, and pit does not measure their write time.", openSync)
	case seconds < 1:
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
		Body:      &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: VerdictLine(v.MaxSavingSeconds)}},
		Attributes: []*commonpb.KeyValue{
			{Key: semconv.PitcrewNosyncSavingMax, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v.MaxSavingSeconds}}},
			{Key: semconv.PitcrewNosyncOpenSyncFiles, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: int64(v.OpenSyncCalls)}}},
		},
	}
}
