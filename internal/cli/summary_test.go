// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

func setupResults(t *testing.T) (ci.Context, func(string) string, string) {
	t.Helper()
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "PIT_DIR" {
			return dir
		}
		return ""
	}
	nd := filepath.Join(dir, "nosync")
	if err := os.MkdirAll(nd, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"dpkg-1.rec", "dpkg-2.rec"} {
		b, err := os.ReadFile(filepath.Join("..", "nosyncrec", "testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(nd, n), b, 0o600)
	}
	return ci.Context{}, getenv, dir
}

func TestSummaryConvertsOnce(t *testing.T) {
	c, getenv, dir := setupResults(t)
	var out bytes.Buffer
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "## Sync calls") {
		t.Fatal(out.String())
	}
	count := func() int {
		bs, _, _ := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
		n := 0
		for _, b := range bs {
			n += len(b.Metrics)
		}
		return n
	}
	first := count()
	out.Reset()
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if first != 2 || count() != first {
		t.Fatalf("metrics after one call %d, after two %d", first, count())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "nosync", "*.rec")); len(left) != 0 {
		t.Fatalf("rec files left: %v", left)
	}
	if !strings.Contains(out.String(), "## Sync calls") {
		t.Fatal("second summary lost the data")
	}
}

func TestSummaryToFileInActions(t *testing.T) {
	c, getenv, _ := setupResults(t)
	c.InActions = true
	c.SummaryFile = filepath.Join(t.TempDir(), "summary.md")
	var out bytes.Buffer
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(c.SummaryFile)
	if out.Len() != 0 || !strings.Contains(string(data), "## Sync calls") {
		t.Fatal("summary not in file")
	}
}

func TestExportEndpoint(t *testing.T) {
	c, getenv, _ := setupResults(t)
	if err := runSummary(c, "test", getenv, io.Discard); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var paths []string
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()
	env := func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_HEADERS" {
			return "Authorization=Bearer x"
		}
		return getenv(k)
	}
	err := runExport(context.Background(), c, env, exportOpts{endpoint: srv.URL, protocol: "http/json"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != "/v1/metrics" || auth != "Bearer x" {
		t.Fatalf("%v %q", paths, auth)
	}
	// A server error is an export error.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	if err := runExport(context.Background(), c, env, exportOpts{endpoint: bad.URL}, io.Discard); err == nil {
		t.Fatal("want error")
	}
}

func TestExportFormats(t *testing.T) {
	c, getenv, _ := setupResults(t)
	runSummary(c, "test", getenv, io.Discard)
	var out bytes.Buffer
	if err := runExport(context.Background(), c, getenv, exportOpts{format: "json"}, &out); err != nil || !strings.Contains(out.String(), `"metrics"`) {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := runExport(context.Background(), c, getenv, exportOpts{format: "otlp-json"}, &out); err != nil || !strings.Contains(out.String(), "resourceMetrics") {
		t.Fatal(err, out.String())
	}
}

func TestNosyncDeltasDoNotOverlap(t *testing.T) {
	c, getenv, dir := setupResults(t)
	if err := convertNosync(c, "test", getenv); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join("..", "nosyncrec", "testdata", "sqlite3-1.rec"))
	os.WriteFile(filepath.Join(dir, "nosync", "sqlite3-1.rec"), b, 0o600)
	if err := convertNosync(c, "test", getenv); err != nil {
		t.Fatal(err)
	}
	bs, _, _ := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	var starts, ends []uint64
	for _, b := range bs {
		for _, m := range b.Metrics {
			if m.Name != "pitcrew.nosync.calls" {
				continue
			}
			if m.GetSum().AggregationTemporality.String() != "AGGREGATION_TEMPORALITY_DELTA" {
				t.Fatal("not delta")
			}
			p := m.GetSum().DataPoints[0]
			starts = append(starts, p.StartTimeUnixNano)
			ends = append(ends, p.TimeUnixNano)
		}
	}
	if len(starts) != 2 {
		t.Fatalf("want 2 batches, got %d", len(starts))
	}
	if starts[0] >= ends[0] || starts[1] < ends[0] || starts[1] >= ends[1] {
		t.Fatalf("intervals overlap or are empty: %v %v", starts, ends)
	}
}

func execArgs(t *testing.T, args ...string) error {
	t.Helper()
	root := NewRoot("test")
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

func TestExportEndpointForms(t *testing.T) {
	c, getenv, dir := setupResults(t)
	runSummary(c, "test", getenv, io.Discard)
	t.Setenv("PIT_DIR", dir)
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	for i, args := range [][]string{
		{"export", "--endpoint=" + srv.URL},
		{"export", "--endpoint", srv.URL},
		{"export", "--endpoint"},
	} {
		if err := execArgs(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if hits != i+1 {
			t.Fatalf("%v: hits=%d", args, hits)
		}
	}
	if ExitCode(execArgs(t, "export", "stray")) != 2 {
		t.Fatal("a stray argument must exit 2")
	}
}

func TestUsageExitCodes(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {"undercut", "extra"}, {"summary", "x"}, {"garage", "preset"}} {
		if code := ExitCode(execArgs(t, args...)); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

func TestTelemetryFailureIsRecorded(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIT_DIR", dir)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	t.Setenv("PIT_RELEASE_BASE", srv.URL)
	if err := execArgs(t, "telemetry"); err != nil {
		t.Fatalf("must exit 0: %v", err)
	}
	bs, _, err := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	if err != nil || len(bs) != 1 || bs[0].Logs[0].SeverityText != "ERROR" {
		t.Fatalf("no ERROR record: %v %v", err, bs)
	}
	if ExitCode(execArgs(t, "telemetry", "--strict")) != 1 {
		t.Fatal("--strict must exit 1")
	}
}

func TestSummaryVerdictInCountMode(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "PIT_DIR" {
			return dir
		}
		return ""
	}
	nd := filepath.Join(dir, "nosync")
	if err := os.MkdirAll(nd, 0o750); err != nil {
		t.Fatal(err)
	}
	rec := "nosync-record 1\npid 100\nmode count\ncomm dpkg\nfsync 0000000004 0000002000000000\n"
	if err := os.WriteFile(filepath.Join(nd, "dpkg-1.rec"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runSummary(ci.Context{}, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "fsync skip saves at most 2.00 s.") {
		t.Fatalf("verdict missing:\n%s", out.String())
	}
	bs, _, _ := otlpout.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	var found bool
	for _, b := range bs {
		for _, l := range b.Logs {
			if l.EventName == "pitcrew.nosync.verdict" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("verdict log record not in the results file")
	}
	// A second summary keeps the line and adds no new record.
	out.Reset()
	if err := runSummary(ci.Context{}, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "at most 2.00 s.") {
		t.Fatalf("second summary lost the verdict:\n%s", out.String())
	}
}

func TestSummaryNoVerdictInSkipMode(t *testing.T) {
	c, getenv, _ := setupResults(t)
	var out bytes.Buffer
	if err := runSummary(c, "test", getenv, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "fsync skip saves") {
		t.Fatalf("verdict in skip mode:\n%s", out.String())
	}
}

func TestGarageUsageExitCodes(t *testing.T) {
	for _, args := range [][]string{
		{"garage", "apply"},
		{"garage", "apply", "nope"},
		{"garage", "apply", "mongodb"},
		{"garage", "preset", "postgres", "--format", "nope"},
		{"garage", "preset", "postgres", "--format", "services", "--tmpfs-size", "1x"},
	} {
		if code := ExitCode(execArgs(t, args...)); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
	if err := execArgs(t, "garage", "preset", "postgres", "--format", "services"); err != nil {
		t.Fatalf("services format: %v", err)
	}
}

func TestGarageApplyContainerFlagExit2(t *testing.T) {
	for _, c := range []string{"-x", "--privileged", ""} {
		if code := ExitCode(execArgs(t, "garage", "apply", "postgres", "--container", c)); code != 2 {
			t.Fatalf("%q: exit %d", c, code)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if code := ExitCode(execArgs(t, "garage", "apply", "postgres")); code != 1 {
		t.Fatalf("no docker: exit %d", code)
	}
	if code := ExitCode(execArgs(t, "garage", "apply", "postgres", "--container", "c1")); code != 1 {
		t.Fatalf("no docker, container: exit %d", code)
	}
	if code := ExitCode(execArgs(t, "garage", "preset", "postgres", "--version", "17 --privileged")); code != 2 {
		t.Fatalf("bad version: exit %d", code)
	}
}

func TestGaragePresetWarnsOnIgnoredFlags(t *testing.T) {
	root := NewRoot("test")
	var errb bytes.Buffer
	root.SetArgs([]string{"garage", "preset", "postgres", "--tmpfs-size", "2g"})
	root.SetOut(io.Discard)
	root.SetErr(&errb)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errb.String(), "--tmpfs-size has no effect in the docker-args format") {
		t.Fatal(errb.String())
	}
}

func garagePreset(t *testing.T, args ...string) (string, string) {
	t.Helper()
	root := NewRoot("test")
	var out, errb bytes.Buffer
	root.SetArgs(append([]string{"garage", "preset"}, args...))
	root.SetOut(&out)
	root.SetErr(&errb)
	if err := root.Execute(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out.String(), errb.String()
}

func TestGaragePresetHealthFlags(t *testing.T) {
	out, errs := garagePreset(t, "postgres", "--health", "--db-user", "app")
	if !strings.Contains(out, "--health-cmd ") || !strings.Contains(out, "-e POSTGRES_USER=app") || strings.Contains(errs, "no effect") {
		t.Fatalf("out %q err %q", out, errs)
	}
	out, errs = garagePreset(t, "postgres", "--format", "compose", "--health", "--db-user", "app")
	if !strings.Contains(out, "healthcheck:") || !strings.Contains(out, "-U app") ||
		!strings.Contains(errs, "--health has no effect in the compose format") || strings.Contains(errs, "--db-user has no effect") {
		t.Fatalf("out %q err %q", out, errs)
	}
	_, errs = garagePreset(t, "postgres", "--format", "args", "--db-user", "app")
	if !strings.Contains(errs, "--db-user has no effect in the args format") {
		t.Fatal(errs)
	}
	_, errs = garagePreset(t, "redis", "--format", "compose", "--db-user", "app")
	if !strings.Contains(errs, "--db-user has no effect for redis") {
		t.Fatal(errs)
	}
}

func TestGaragePresetPassword(t *testing.T) {
	for _, f := range []string{"docker-args", "compose", "env", "services"} {
		def, _ := garagePreset(t, "postgres", "--format", f)
		if !strings.Contains(def, "postgres") {
			t.Fatalf("%s default: %q", f, def)
		}
		out, errs := garagePreset(t, "postgres", "--format", f, "--password", "gorm")
		if !strings.Contains(out, "POSTGRES_PASSWORD=gorm") && !strings.Contains(out, "POSTGRES_PASSWORD: gorm") {
			t.Fatalf("%s: %q", f, out)
		}
		if strings.Contains(out, "POSTGRES_PASSWORD=postgres") || strings.Contains(out, "POSTGRES_PASSWORD: postgres") || strings.Contains(errs, "no effect") {
			t.Fatalf("%s: %q %q", f, out, errs)
		}
	}
	_, errs := garagePreset(t, "postgres", "--format", "args", "--password", "gorm")
	if !strings.Contains(errs, "--password has no effect in the args format") {
		t.Fatal(errs)
	}
}

func TestGaragePresetPasswordErrors(t *testing.T) {
	for _, args := range [][]string{
		{"mysql", "--password", "x"},
		{"redis", "--format", "args", "--password", "x"},
		{"postgres", "--password", ""},
		{"postgres", "--password", "a\nb"},
	} {
		root := NewRoot("test")
		root.SetArgs(append([]string{"garage", "preset"}, args...))
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		if err := root.Execute(); err == nil {
			t.Fatalf("%v: want an error", args)
		}
	}
}

func TestGaragePresetNoStartInterval(t *testing.T) {
	out, errs := garagePreset(t, "postgres", "--format", "services", "--no-start-interval")
	if strings.Contains(out, "start-interval") || errs != "" && strings.Contains(errs, "no effect") {
		t.Fatalf("out %q err %q", out, errs)
	}
	out, _ = garagePreset(t, "postgres", "--format", "compose")
	if !strings.Contains(out, "start_interval: 200ms") {
		t.Fatal(out)
	}
	_, errs = garagePreset(t, "postgres", "--no-start-interval")
	if !strings.Contains(errs, "--no-start-interval has no effect without --health") {
		t.Fatal(errs)
	}
	_, errs = garagePreset(t, "postgres", "--format", "conf", "--no-start-interval")
	if !strings.Contains(errs, "--no-start-interval has no effect in the conf format") {
		t.Fatal(errs)
	}
}
