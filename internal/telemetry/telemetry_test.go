// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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

func TestRunWithoutShell(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	oldSh, oldLook := binSh, lookPath
	binSh = filepath.Join(t.TempDir(), "missing-sh")
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	defer func() { binSh, lookPath = oldSh, oldLook }()
	_, err := Run(context.Background(), ci.Context{}, "probe.sh", nil)
	if !errors.Is(err, ErrNoShell) || !strings.Contains(err.Error(), "POSIX sh") {
		t.Fatalf("got %v", err)
	}
}

func TestRunFallsBackToBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	oldSh, oldLook := binSh, lookPath
	binSh = filepath.Join(t.TempDir(), "missing-sh")
	lookPath = func(string) (string, error) { return bash, nil }
	defer func() { binSh, lookPath = oldSh, oldLook }()
	got, err := shell()
	if err != nil || got != bash {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestShellPrefersBinSh(t *testing.T) {
	oldSh, oldLook := binSh, lookPath
	f := filepath.Join(t.TempDir(), "sh")
	if err := os.WriteFile(f, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	binSh = f
	lookPath = func(string) (string, error) { return "/never/used/bash", nil }
	defer func() { binSh, lookPath = oldSh, oldLook }()
	if got, err := shell(); err != nil || got != f {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestRunFindsJSON(t *testing.T) {
	t.Setenv("PIT_DIR", t.TempDir())
	script := filepath.Join(t.TempDir(), "probe.sh")
	body := "#!/bin/sh\nout=\"$2\"\ncp " + filepath.Join("testdata", "probe-clean.json") + " \"$out/runner-probe-x.json\"\n"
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

const rawProbe = `{"schema":"pitcrew.runner-probe/v1","probe_version":1,
"meta":{"schema":"pitcrew.runner-probe/v1","label":"pit","platform":"local","runner_name":"hostbox-42"},
"os":{"hostname":"hostbox-42","pretty_name":"Ubuntu 24.04 LTS"},
"cpu":{"model":"Example CPU at /home/alice/cpu","nproc":4},
"runner":{"user":"alice","home":"/home/alice","work_dir":"/home/alice/work"},
"env":{"allowed_values":{"HOME":"/home/alice","USER":"alice"}},
"toolcache":{"dir":"/home/alice/hostedtoolcache"},
"probe":{"total_ms":1,"redactions":0}}`

func TestRunStoresOnlySanitizedProbe(t *testing.T) {
	results := t.TempDir()
	t.Setenv("PIT_DIR", results)
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(t.TempDir(), "summary.md"))
	t.Setenv("GITHUB_OUTPUT", filepath.Join(t.TempDir(), "output"))
	seen := filepath.Join(t.TempDir(), "seen.txt")
	t.Setenv("SEEN_FILE", seen)
	script := filepath.Join(t.TempDir(), "probe.sh")
	// The fake probe writes a JSON file and a Markdown file like the real
	// probe. It records the value of GITHUB_STEP_SUMMARY that it sees.
	body := "#!/bin/sh\nout=\"$2\"\ncat > \"$out/runner-probe-pit.json\" <<'EOT'\n" + rawProbe + "\nEOT\n" +
		"echo \"hostbox-42 alice /home/alice\" > \"$out/runner-probe-pit.md\"\n" +
		"echo \"summary=[$GITHUB_STEP_SUMMARY] output=[$GITHUB_OUTPUT]\" > \"$SEEN_FILE\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := Run(context.Background(), ci.Context{}, script, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, rerr := os.ReadFile(seen)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if strings.TrimSpace(string(got)) != "summary=[] output=[]" {
		t.Fatalf("the probe child sees %q", got)
	}
	if !strings.HasPrefix(p, results) {
		t.Fatalf("%q is outside the results folder", p)
	}
	// Every file below the results folder must be free of private values.
	n := 0
	err = filepath.WalkDir(results, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		n++
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, bad := range []string{"hostbox", "alice", "/home/", "hostedtoolcache"} {
			if strings.Contains(string(b)+path, bad) {
				t.Errorf("%q is in %s", bad, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("want 1 file in the results folder, got %d", n)
	}
	data, _ := os.ReadFile(p)
	for _, keep := range []string{"Ubuntu 24.04 LTS", "Example CPU", `"nproc":4`} {
		if !strings.Contains(string(data), keep) {
			t.Fatalf("%q was lost: %s", keep, data)
		}
	}
	if _, err := Convert(data, otlpout.NewResource(ci.Context{}, "test")); err != nil {
		t.Fatalf("the stored file does not convert: %v", err)
	}
}

func TestSanitizeIsIdempotent(t *testing.T) {
	m, _ := ParseProbe([]byte(privateProbe))
	once := Sanitize(m)
	twice := Sanitize(once)
	a, _ := json.Marshal(once)
	b, _ := json.Marshal(twice)
	if string(a) != string(b) {
		t.Fatalf("not idempotent:\n%s\n%s", a, b)
	}
}

func TestDoctorMacOS(t *testing.T) {
	cases := []struct {
		name, patch string
		check       string
		sev         string
	}{
		{"spotlight", `{"macos":{"spotlight_root":"enabled"}}`, "spotlight_on", "INFO"},
		{"pressure", `{"macos":{"memory_pressure_level":2}}`, "memory_pressure", "WARN"},
		{"pressure critical", `{"macos":{"memory_pressure_level":4}}`, "memory_pressure", "WARN"},
		{"rosetta", `{"macos":{"rosetta_translated":1}}`, "rosetta", "WARN"},
		{"sip", `{"macos":{"sip_status":"disabled"}}`, "sip_off", "INFO"},
		{"docker missing", `{"meta":{"os_kind":"macos"},"containers":{}}`, "no_docker", "INFO"},
		{"docker empty", `{"meta":{"os_kind":"macos"},"containers":{"docker_server":""}}`, "no_docker", "INFO"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := ParseProbe([]byte(c.patch))
			if err != nil {
				t.Fatal(err)
			}
			fs := Doctor(normalize(p))
			if len(fs) != 1 || fs[0].Check != c.check || fs[0].Severity != c.sev {
				t.Fatalf("%+v", fs)
			}
		})
	}
	// Good values give no finding.
	good := `{"meta":{"os_kind":"macos"},"containers":{"docker_server":"27.0"},"macos":{"spotlight_root":"disabled","memory_pressure_level":1,"rosetta_translated":0,"sip_status":"enabled"}}`
	p, _ := ParseProbe([]byte(good))
	if fs := Doctor(normalize(p)); len(fs) != 0 {
		t.Fatalf("good macOS probe: %+v", fs)
	}
	// A Linux probe gives none of the five checks.
	for _, name := range []string{"probe-clean.json", "probe-noisy.json"} {
		lp, _ := ParseProbe(fixture(t, name))
		for _, f := range Doctor(normalize(lp)) {
			switch f.Check {
			case "spotlight_on", "memory_pressure", "rosetta", "sip_off", "no_docker":
				t.Errorf("%s: %+v", name, f)
			}
		}
	}
	// The hint text names no cause.
	p, _ = ParseProbe([]byte(`{"macos":{"sip_status":"disabled"}}`))
	if fs := Doctor(normalize(p)); !strings.Contains(fs[0].Hint, "pit undercut exec") {
		t.Fatalf("%+v", fs)
	}
}
