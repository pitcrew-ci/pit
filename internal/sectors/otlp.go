// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"crypto/rand"
	"sort"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/semconv"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// Scope is the instrumentation scope of the signals.
const Scope = "pit.sectors"

// StepResult is the outcome of one step.
type StepResult struct {
	Name, Program string
	Start, End    time.Time
	ExitCode      int
	Samples       []Sample
	Phases        []Phase
	Interval      time.Duration
}

func sKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}
func iKV(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}
func dKV(k string, v float64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v}}}
}

func randID(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func nano(t time.Time) uint64 { return uint64(t.UnixNano()) }

// Batch builds the spans and metrics of a step.
func Batch(c ci.Context, version string, r StepResult) otlpout.Batch {
	trace, root := randID(16), randID(8)
	status := &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK}
	if r.ExitCode != 0 {
		status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR}
	}
	spans := []*tracepb.Span{{
		TraceId: trace, SpanId: root, Name: r.Name,
		Kind:              tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: nano(r.Start), EndTimeUnixNano: nano(r.End),
		Status: status,
		Attributes: []*commonpb.KeyValue{
			sKV(semconv.PitcrewSectorsStep, r.Name),
			iKV(semconv.PitcrewSectorsExitCode, int64(r.ExitCode)),
			iKV(semconv.PitcrewSectorsSampleCount, int64(len(r.Samples))),
			dKV(semconv.PitcrewSectorsSampleInterval, r.Interval.Seconds()),
			sKV("process.executable.name", r.Program),
		},
	}}
	for _, p := range r.Phases {
		spans = append(spans, &tracepb.Span{
			TraceId: trace, SpanId: randID(8), ParentSpanId: root, Name: p.Name,
			Kind:              tracepb.Span_SPAN_KIND_INTERNAL,
			StartTimeUnixNano: nano(p.Start), EndTimeUnixNano: nano(p.End),
			Attributes: []*commonpb.KeyValue{sKV(semconv.PitcrewSectorsPhase, p.Name)},
		})
	}
	return otlpout.Batch{
		Resource: otlpout.NewResource(c, version),
		Scope:    Scope,
		Spans:    spans,
		Metrics:  metrics(r),
	}
}

type seriesDef struct {
	attrs []*commonpb.KeyValue
	// get returns the value of a sample. ok is false when the sample has none.
	get func(Sample) (float64, bool)
}

func metrics(r StepResult) []*metricspb.Metric {
	if len(r.Samples) == 0 {
		return nil
	}
	step := sKV(semconv.PitcrewSectorsStep, r.Name)
	var out []*metricspb.Metric

	counter := func(name, unit string, asInt bool, defs []seriesDef) {
		var dps []*metricspb.NumberDataPoint
		for _, d := range defs {
			var base float64
			haveBase := false
			for _, s := range r.Samples {
				v, ok := d.get(s)
				if !ok {
					continue
				}
				if !haveBase {
					base, haveBase = v, true
				}
				delta := v - base
				if delta < 0 {
					delta = 0
				}
				dp := &metricspb.NumberDataPoint{
					Attributes:        append([]*commonpb.KeyValue{step}, d.attrs...),
					StartTimeUnixNano: nano(r.Start), TimeUnixNano: nano(s.Time),
				}
				if asInt {
					dp.Value = &metricspb.NumberDataPoint_AsInt{AsInt: int64(delta)}
				} else {
					dp.Value = &metricspb.NumberDataPoint_AsDouble{AsDouble: delta}
				}
				dps = append(dps, dp)
			}
		}
		if len(dps) == 0 {
			return
		}
		out = append(out, &metricspb.Metric{Name: name, Unit: unit, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			DataPoints: dps, IsMonotonic: true,
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE,
		}}})
	}
	gauge := func(name string, f func(Sample) float64) {
		var dps []*metricspb.NumberDataPoint
		for _, s := range r.Samples {
			if !s.HasMem {
				continue
			}
			dps = append(dps, &metricspb.NumberDataPoint{
				Attributes: []*commonpb.KeyValue{step}, TimeUnixNano: nano(s.Time),
				Value: &metricspb.NumberDataPoint_AsInt{AsInt: int64(f(s))},
			})
		}
		if len(dps) == 0 {
			return
		}
		out = append(out, &metricspb.Metric{Name: name, Unit: "By", Data: &metricspb.Metric_Gauge{
			Gauge: &metricspb.Gauge{DataPoints: dps}}})
	}

	always := func(f func(Sample) float64) func(Sample) (float64, bool) {
		return func(s Sample) (float64, bool) { return f(s), true }
	}
	disk := func(f func(Disk) float64) func(Sample) (float64, bool) {
		return func(s Sample) (float64, bool) { return f(s.Disk), s.HasDisk }
	}
	cpuModes := []struct {
		mode string
		f    func(CPU) float64
	}{
		{"user", func(c CPU) float64 { return c.User }},
		{"system", func(c CPU) float64 { return c.System }},
		{"iowait", func(c CPU) float64 { return c.IOWait }},
		{"idle", func(c CPU) float64 { return c.Idle }},
		{"steal", func(c CPU) float64 { return c.Steal }},
	}
	var cpuDefs []seriesDef
	for _, m := range cpuModes {
		m := m
		cpuDefs = append(cpuDefs, seriesDef{
			attrs: []*commonpb.KeyValue{sKV(semconv.PitcrewSectorsCpuMode, m.mode)},
			get:   always(func(s Sample) float64 { return m.f(s.CPU) }),
		})
	}
	counter(semconv.PitcrewSectorsCpuTime, "s", false, cpuDefs)

	var psiDefs []seriesDef
	for _, res := range []string{"cpu", "memory", "io"} {
		res := res
		for _, kind := range []string{"some", "full"} {
			kind := kind
			psiDefs = append(psiDefs, seriesDef{
				attrs: []*commonpb.KeyValue{sKV(semconv.PitcrewSectorsResource, res), sKV(semconv.PitcrewSectorsPsiKind, kind)},
				get: func(s Sample) (float64, bool) {
					p, ok := s.PSI[res]
					if !ok || (kind == "full" && !p.HasFull) {
						return 0, false
					}
					if kind == "full" {
						return p.Full, true
					}
					return p.Some, true
				},
			})
		}
	}
	counter(semconv.PitcrewSectorsPsiStallTime, "s", false, psiDefs)

	counter(semconv.PitcrewSectorsDiskIo, "By", true, []seriesDef{
		{attrs: []*commonpb.KeyValue{sKV(semconv.PitcrewSectorsDiskDirection, "read")}, get: disk(func(d Disk) float64 { return float64(d.ReadBytes) })},
		{attrs: []*commonpb.KeyValue{sKV(semconv.PitcrewSectorsDiskDirection, "write")}, get: disk(func(d Disk) float64 { return float64(d.WriteBytes) })},
	})
	counter(semconv.PitcrewSectorsDiskBusyTime, "s", false, []seriesDef{
		{get: disk(func(d Disk) float64 { return d.BusySeconds })},
	})
	gauge(semconv.PitcrewSectorsMemoryAvailable, func(s Sample) float64 { return float64(s.Mem.Available) })
	gauge(semconv.PitcrewSectorsMemoryDirty, func(s Sample) float64 { return float64(s.Mem.Dirty) })
	gauge(semconv.PitcrewSectorsMemoryWriteback, func(s Sample) float64 { return float64(s.Mem.Writeback) })

	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ErrorBatch builds the signals for a command that did not start. It has one
// error event and no span.
func ErrorBatch(c ci.Context, version string, r StepResult, reason string) otlpout.Batch {
	now := nano(r.End)
	return otlpout.Batch{
		Resource: otlpout.NewResource(c, version),
		Scope:    Scope,
		Logs: []*logspb.LogRecord{{
			TimeUnixNano: now, ObservedTimeUnixNano: now,
			SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, SeverityText: "ERROR",
			EventName: semconv.PitcrewSectorsError,
			Body:      &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: reason}},
			Attributes: []*commonpb.KeyValue{
				sKV(semconv.PitcrewSectorsStep, r.Name),
				iKV(semconv.PitcrewSectorsExitCode, int64(r.ExitCode)),
				sKV("process.executable.name", r.Program),
			},
		}},
	}
}
