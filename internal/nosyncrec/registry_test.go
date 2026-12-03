// SPDX-License-Identifier: Apache-2.0

package nosyncrec

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/semconv"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"gopkg.in/yaml.v3"
)

// The registry and the code must agree on the instrument of each metric.
// The code sends monotonic sums, so the registry must say counter.
func TestRegistryInstrumentsMatchCode(t *testing.T) {
	data, err := os.ReadFile("../../model/registry/pitcrew.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var reg struct {
		Groups []struct {
			Type       string `yaml:"type"`
			MetricName string `yaml:"metric_name"`
			Instrument string `yaml:"instrument"`
			Brief      string `yaml:"brief"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal(data, &reg); err != nil {
		t.Fatal(err)
	}
	instrument := map[string]string{}
	for _, g := range reg.Groups {
		if g.Type == "metric" {
			instrument[g.MetricName] = g.Instrument
		}
		if strings.Contains(g.Brief, "garage doctor") {
			t.Errorf("brief names garage doctor, but the doctor is part of telemetry: %q", g.Brief)
		}
	}
	recs := []Record{{Comm: "x", Mode: "count", Calls: map[string]uint64{"fsync": 1}, Nanos: map[string]uint64{"fsync": 1}}}
	for _, m := range MetricsSince(recs, time.Unix(1, 0), time.Unix(2, 0)) {
		sum, ok := m.Data.(*metricspb.Metric_Sum)
		if !ok || !sum.Sum.IsMonotonic {
			t.Fatalf("%s is not a monotonic sum", m.Name)
		}
		if got := instrument[m.Name]; got != "counter" {
			t.Errorf("registry instrument of %s = %q, want counter", m.Name, got)
		}
	}
	for _, name := range []string{semconv.PitcrewNosyncCalls, semconv.PitcrewNosyncDuration} {
		if instrument[name] == "" {
			t.Errorf("metric %s not in the registry", name)
		}
	}
}
