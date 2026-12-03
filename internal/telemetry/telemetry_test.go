// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func attr(kvs []*commonpb.KeyValue, k string) string {
	for _, kv := range kvs {
		if kv.Key == k {
			return kv.Value.GetStringValue()
		}
	}
	return ""
}

func TestConvertResource(t *testing.T) {
	res := otlpout.NewResource(ci.Context{}, "test")
	b, err := Convert(fixture(t, "probe-clean.json"), res)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"host.cpu.model.name":  "Example CPU Model",
		"host.cpu.vendor.id":   "ExampleVendor",
		"os.description":       "Ubuntu 24.04 LTS",
		"pitcrew.probe.schema": "pitcrew.runner-probe/v1",
		"service.name":         "pit",
	} {
		if got := attr(b.Resource.Attributes, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if len(b.Spans) != 1 || b.Spans[0].Name != "pit telemetry" {
		t.Fatal("span missing")
	}
	if d := b.Spans[0].EndTimeUnixNano - b.Spans[0].StartTimeUnixNano; d != 9_000_000_000 {
		t.Fatalf("span length %d", d)
	}
}

func TestConvertBodyIsKvlist(t *testing.T) {
	b, err := Convert(fixture(t, "probe-clean.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	l := b.Logs[0]
	if l.EventName != "pitcrew.telemetry.snapshot" || l.Body.GetKvlistValue() == nil {
		t.Fatal("body is not a kvlist snapshot")
	}
}

func TestConvertUnknownSchema(t *testing.T) {
	if _, err := Convert(fixture(t, "probe-badschema.json"), nil); err == nil {
		t.Fatal("want error")
	}
}

func TestDoctorChecks(t *testing.T) {
	cases := []struct {
		name, patch string
		check       string
		sev         string
	}{
		{"thp", `{"memory":{"thp":"always"}}`, "thp_always", "WARN"},
		{"apt", `{"packages":{"apt_timers_active":["apt-daily.timer"]}}`, "apt_timers", "INFO"},
		{"log", `{"containers":{"docker_log_driver":"json-file"}}`, "docker_json_log", "INFO"},
		{"ndots", `{"network":{"resolv_ndots":5}}`, "dns_ndots", "WARN"},
		{"cpu", `{"cgroup":{"cpu_max":"200000 100000"}}`, "cpu_quota", "INFO"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := ParseProbe([]byte(c.patch))
			if err != nil {
				t.Fatal(err)
			}
			// ParseProbe gives json.Number; Doctor also takes float64 maps.
			fs := Doctor(normalize(p))
			if len(fs) != 1 || fs[0].Check != c.check || fs[0].Severity != c.sev {
				t.Fatalf("%+v", fs)
			}
		})
	}
	clean, _ := ParseProbe(fixture(t, "probe-clean.json"))
	if fs := Doctor(normalize(clean)); len(fs) != 0 {
		t.Fatalf("clean probe: %+v", fs)
	}
	noisy, _ := ParseProbe(fixture(t, "probe-noisy.json"))
	if fs := Doctor(normalize(noisy)); len(fs) != 5 {
		t.Fatalf("noisy probe: %+v", fs)
	}
}

func TestRunFindsJSON(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	script := filepath.Join(t.TempDir(), "probe.sh")
	body := "#!/bin/bash\nout=\"$2\"\ncp " + filepath.Join("testdata", "probe-clean.json") + " \"$out/runner-probe-x.json\"\n"
	abs, _ := filepath.Abs(filepath.Join("testdata", "probe-clean.json"))
	body = strings.Replace(body, filepath.Join("testdata", "probe-clean.json"), abs, 1)
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := Run(context.Background(), ci.Context{}, script, nil)
	if err != nil || !strings.HasSuffix(p, "runner-probe-x.json") {
		t.Fatalf("%q %v", p, err)
	}
}
