// SPDX-License-Identifier: Apache-2.0

// Package report builds the summary and the simple JSON export.
package report

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/pitcrew-ci/pit/internal/otlpout"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

type simpleLog struct {
	Event      string         `json:"event"`
	Attributes map[string]any `json:"attributes"`
}

type simplePoint struct {
	Attributes map[string]any `json:"attributes"`
	Value      any            `json:"value"`
}

type simpleMetric struct {
	Name   string        `json:"name"`
	Points []simplePoint `json:"points"`
}

func anyValue(v *commonpb.AnyValue) any {
	switch t := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return t.StringValue
	case *commonpb.AnyValue_IntValue:
		return t.IntValue
	case *commonpb.AnyValue_DoubleValue:
		return t.DoubleValue
	case *commonpb.AnyValue_BoolValue:
		return t.BoolValue
	case *commonpb.AnyValue_ArrayValue:
		var out []any
		for _, e := range t.ArrayValue.GetValues() {
			out = append(out, anyValue(e))
		}
		return out
	case *commonpb.AnyValue_KvlistValue:
		return attrMap(t.KvlistValue.GetValues())
	}
	return nil
}

func attrMap(kvs []*commonpb.KeyValue) map[string]any {
	m := map[string]any{}
	for _, kv := range kvs {
		m[kv.Key] = anyValue(kv.Value)
	}
	return m
}

func points(m *metricspb.Metric) []*metricspb.NumberDataPoint {
	switch d := m.GetData().(type) {
	case *metricspb.Metric_Sum:
		return d.Sum.GetDataPoints()
	case *metricspb.Metric_Gauge:
		return d.Gauge.GetDataPoints()
	}
	return nil
}

func pointValue(p *metricspb.NumberDataPoint) any {
	if _, ok := p.GetValue().(*metricspb.NumberDataPoint_AsInt); ok {
		return p.GetAsInt()
	}
	return p.GetAsDouble()
}

// Simple converts batches to a plain JSON document that needs no OTLP knowledge.
func Simple(bs []otlpout.Batch) ([]byte, error) {
	doc := struct {
		Resource map[string]any `json:"resource"`
		Logs     []simpleLog    `json:"logs"`
		Metrics  []simpleMetric `json:"metrics"`
	}{Resource: map[string]any{}, Logs: []simpleLog{}, Metrics: []simpleMetric{}}

	for _, b := range bs {
		for k, v := range attrMap(b.Resource.GetAttributes()) {
			doc.Resource[k] = v
		}
		for _, l := range b.Logs {
			attrs := attrMap(l.Attributes)
			if _, ok := l.Body.GetValue().(*commonpb.AnyValue_StringValue); ok {
				attrs["body"] = l.Body.GetStringValue()
			}
			doc.Logs = append(doc.Logs, simpleLog{Event: l.EventName, Attributes: attrs})
		}
		for _, m := range b.Metrics {
			sm := simpleMetric{Name: m.Name, Points: []simplePoint{}}
			for _, p := range points(m) {
				sm.Points = append(sm.Points, simplePoint{Attributes: attrMap(p.Attributes), Value: pointValue(p)})
			}
			doc.Metrics = append(doc.Metrics, sm)
		}
	}
	sort.SliceStable(doc.Metrics, func(i, j int) bool { return doc.Metrics[i].Name < doc.Metrics[j].Name })
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return append(out, '\n'), nil
}
