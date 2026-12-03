// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

var lapsT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// lapsEnv clears the variables that change the behavior of pit laps.
func lapsEnv(t *testing.T) string {
	t.Helper()
	for _, k := range []string{"GITHUB_ACTIONS", "GITHUB_STEP_SUMMARY", "GITHUB_TOKEN", "GH_TOKEN", "GITHUB_REPOSITORY",
		"GITHUB_API_URL", "GITHUB_RUN_ID", "GITHUB_JOB", "GITHUB_WORKFLOW", "RUNNER_TEMP", "RUNNER_TOOL_CACHE"} {
		t.Setenv(k, "")
	}
	pit := t.TempDir()
	t.Setenv("PIT_DIR", pit)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	return pit
}

func lapsBatch(runID string, start time.Time, step string, seconds float64, failed bool) otlpout.Batch {
	c := ci.Context{Workflow: "ci", RunID: runID, Job: "build", Arch: "X64", OS: "Linux"}
	sp := &tracepb.Span{
		TraceId: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, SpanId: []byte{1, 2, 3, 4, 5, 6, 7, 8},
		Name: step, StartTimeUnixNano: uint64(start.UnixNano()),
		EndTimeUnixNano: uint64(start.Add(time.Duration(seconds * float64(time.Second))).UnixNano()),
	}
	if failed {
		sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR}
	}
	return otlpout.Batch{Resource: otlpout.NewResource(c, "test"), Scope: "pit.sectors", Spans: []*tracepb.Span{sp}}
}

// writeHistory writes n baseline files of base seconds and one recent file. It returns the folder.
func writeHistory(t *testing.T, n int, base, recent float64) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, fmt.Sprintf("run-%02d.otlp.jsonl", i))
		must(t, otlpout.Append(p, lapsBatch(fmt.Sprint("r", i), lapsT0.Add(time.Duration(i)*time.Hour), "test", base, false)))
	}
	p := filepath.Join(dir, "run-99.otlp.jsonl")
	must(t, otlpout.Append(p, lapsBatch("new", lapsT0.Add(time.Duration(n+1)*time.Hour), "test", recent, false)))
	return dir
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// runLapsCmd runs pit laps and returns stdout, stderr and the exit code.
func runLapsCmd(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	root := NewRoot("test")
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"laps"}, args...))
	err := root.Execute()
	code := 0
	if err != nil {
		code = ExitCode(err)
		fmt.Fprintln(&errb, err) // main prints the error like this
	}
	return out.String(), errb.String(), code
}

func TestLapsUsage(t *testing.T) {
	lapsEnv(t)
	dir := writeHistory(t, 6, 10, 10)
	cases := map[string][]string{
		"no source":        {},
		"threshold 0":      {"--from", dir, "--threshold", "0"},
		"stat p99":         {"--from", dir, "--stat", "p99"},
		"runs 500":         {"--from", dir, "--runs", "500"},
		"recent 11":        {"--from", dir, "--recent", "11"},
		"github no repo":   {"--github"},
		"github no token":  {"--github", "--repo", "o/r"},
		"event bad":        {"--from", dir, "--event", "fork"},
		"format xml":       {"--from", dir, "--format", "xml"},
		"bad repo":         {"--github", "--repo", "../x"},
		"bad step pattern": {"--from", dir, "--step", "["},
		"unknown flag":     {"--from", dir, "--nope"},
		"positional":       {"--from", dir, "extra"},
	}
	for name, args := range cases {
		if _, _, code := runLapsCmd(t, args...); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
	t.Setenv("GITHUB_REPOSITORY", "o/r")
	if _, _, code := runLapsCmd(t, "--github"); code != 2 {
		t.Errorf("token check: exit %d", code)
	}
}

func TestLapsTokenError(t *testing.T) {
	lapsEnv(t)
	root := NewRoot("test")
	root.SetArgs([]string{"laps", "--github", "--repo", "o/r"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") || !strings.Contains(err.Error(), "GH_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestLapsExitCodes(t *testing.T) {
	lapsEnv(t)
	reg := writeHistory(t, 10, 10, 13)
	stdout, stderr, code := runLapsCmd(t, "--from", reg)
	if code != 0 || !strings.Contains(stdout, "regression") {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
	if !strings.Contains(stderr, "pit laps: 1 steps, 10 baseline runs, 1 regressions") {
		t.Errorf("stderr = %q", stderr)
	}
	if _, _, code := runLapsCmd(t, "--from", reg, "--fail-on-regression"); code != 1 {
		t.Errorf("regression with the flag: exit %d, want 1", code)
	}
	ok := writeHistory(t, 10, 10, 10.5)
	if _, _, code := runLapsCmd(t, "--from", ok, "--fail-on-regression"); code != 0 {
		t.Errorf("no regression with the flag: exit %d, want 0", code)
	}
}

func TestLapsNoInput(t *testing.T) {
	lapsEnv(t)
	_, stderr, code := runLapsCmd(t, "--from", filepath.Join(t.TempDir(), "missing"))
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr, "cannot read") {
		t.Errorf("stderr = %q", stderr)
	}
	// An empty folder gives no batch too.
	if _, _, code := runLapsCmd(t, "--from", t.TempDir()); code != 1 {
		t.Errorf("empty folder: exit %d", code)
	}
}

func TestLapsFromFolder(t *testing.T) {
	lapsEnv(t)
	stdout, _, code := runLapsCmd(t, "--from", writeHistory(t, 6, 10, 10))
	if code != 0 || !strings.Contains(stdout, "| Step | Job | Runs | p50 s | p95 s | Recent s | Change | Verdict |") {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
}

func TestLapsSummaryFile(t *testing.T) {
	lapsEnv(t)
	summary := filepath.Join(t.TempDir(), "summary.md")
	must(t, os.WriteFile(summary, []byte("before\n"), 0o600))
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	stdout, _, code := runLapsCmd(t, "--from", writeHistory(t, 6, 10, 10))
	data, _ := os.ReadFile(summary)
	if code != 0 || stdout != "" || !strings.HasPrefix(string(data), "before\n## Laps") {
		t.Fatalf("exit %d, stdout %q, summary %q", code, stdout, data)
	}
}

func TestLapsJSONOut(t *testing.T) {
	lapsEnv(t)
	out := filepath.Join(t.TempDir(), "laps.json")
	stdout, _, code := runLapsCmd(t, "--from", writeHistory(t, 6, 10, 13), "--format", "json", "--out", out)
	if code != 0 || stdout != "" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	data, _ := os.ReadFile(out)
	var v struct {
		Rows []struct {
			Verdict string `json:"verdict"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(data, &v); err != nil || len(v.Rows) != 1 || v.Rows[0].Verdict != "regression" {
		t.Fatalf("err %v, data %s", err, data)
	}
	// JSON goes to stdout without --out, also in Actions.
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(t.TempDir(), "s.md"))
	stdout, _, _ = runLapsCmd(t, "--from", writeHistory(t, 6, 10, 13), "--format", "json")
	if !strings.HasPrefix(stdout, "{") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestLapsStepFilter(t *testing.T) {
	lapsEnv(t)
	dir := writeHistory(t, 6, 10, 10)
	must(t, otlpout.Append(filepath.Join(dir, "run-99.otlp.jsonl"), lapsBatch("new", lapsT0.Add(8*time.Hour), "lint", 3, false)))
	stdout, _, _ := runLapsCmd(t, "--from", dir, "--step", "te*")
	if !strings.Contains(stdout, "| test |") || strings.Contains(stdout, "| lint |") {
		t.Fatalf("stdout:\n%s", stdout)
	}
}

func TestLapsCurrent(t *testing.T) {
	pit := lapsEnv(t)
	hist := writeHistory(t, 8, 10, 10)
	// Remove the recent file of the helper. The current job is the recent run.
	must(t, os.Remove(filepath.Join(hist, "run-99.otlp.jsonl")))
	must(t, otlpout.Append(filepath.Join(pit, "results.otlp.jsonl"), lapsBatch("cur", lapsT0.Add(100*time.Hour), "test", 20, false)))
	stdout, _, code := runLapsCmd(t, "--from", hist, "--current", "--no-record")
	if code != 0 || !strings.Contains(stdout, "| 8 | 10.0 | 10.0 | 20.0 | +100% | regression |") {
		t.Fatalf("exit %d\n%s", code, stdout)
	}
}

func lapsZip(t *testing.T, b otlpout.Batch) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "r.otlp.jsonl")
	must(t, otlpout.Append(p, b))
	data, _ := os.ReadFile(p)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("results.otlp.jsonl")
	_, _ = w.Write(data)
	must(t, zw.Close())
	return buf.Bytes()
}

type fakeAPI struct {
	srv       *httptest.Server
	downloads atomic.Int32
	auth      atomic.Value
	query     atomic.Value
}

// newFakeAPI serves runs 1..nRuns (newest first). Run expiredRun has an expired artifact.
// Run failedRun has the conclusion failure. Each run has a results artifact and a coverage artifact.
func newFakeAPI(t *testing.T, nRuns, expiredRun, failedRun int) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/actions/runs", func(w http.ResponseWriter, r *http.Request) {
		f.auth.Store(r.Header.Get("Authorization"))
		f.query.Store(r.URL.RawQuery)
		var items []string
		for i := 1; i <= nRuns; i++ {
			c := "success"
			if i == failedRun {
				c = "failure"
			}
			items = append(items, fmt.Sprintf(`{"id":%d,"head_branch":"main","conclusion":%q,"created_at":"2026-12-01T10:00:00Z"}`, i, c))
		}
		_, _ = fmt.Fprintf(w, `{"workflow_runs":[%s]}`, strings.Join(items, ","))
	})
	mux.HandleFunc("/repos/o/r", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"default_branch":"trunk"}`))
	})
	mux.HandleFunc("/repos/o/r/actions/runs/", func(w http.ResponseWriter, r *http.Request) {
		var id int
		_, _ = fmt.Sscanf(r.URL.Path, "/repos/o/r/actions/runs/%d/artifacts", &id)
		_, _ = fmt.Fprintf(w, `{"artifacts":[{"id":%d,"name":"pitcrew-results-build","size_in_bytes":100,"expired":%t},{"id":%d,"name":"coverage","size_in_bytes":5,"expired":false}]}`,
			id*10, id == expiredRun, id*10+1)
	})
	mux.HandleFunc("/repos/o/r/actions/artifacts/", func(w http.ResponseWriter, r *http.Request) {
		var id int
		_, _ = fmt.Sscanf(r.URL.Path, "/repos/o/r/actions/artifacts/%d/zip", &id)
		f.downloads.Add(1)
		if id%10 == 1 {
			t.Errorf("the coverage artifact %d was downloaded", id)
		}
		run := id / 10
		secs := 10.0
		_, _ = w.Write(lapsZip(t, lapsBatch(fmt.Sprint("gh", run), lapsT0.Add(time.Duration(nRuns-run)*time.Hour), "test", secs, false)))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	old := lapsAPIBase
	lapsAPIBase = f.srv.URL
	t.Cleanup(func() { lapsAPIBase = old })
	return f
}

func TestLapsGitHub(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok-1")
	f := newFakeAPI(t, 3, 2, 0)
	stdout, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r", "--runs", "5", "--min-runs", "1")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	if got := strings.Count(stderr, "has expired"); got != 1 {
		t.Errorf("expired warnings = %d\n%s", got, stderr)
	}
	if f.downloads.Load() != 2 {
		t.Errorf("downloads = %d, want 2", f.downloads.Load())
	}
	if !strings.Contains(stderr, "1 baseline runs") || !strings.Contains(stdout, "| test |") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	if f.auth.Load() != "Bearer tok-1" {
		t.Errorf("auth = %v", f.auth.Load())
	}
}

func TestLapsArtifactPrefix(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	f := newFakeAPI(t, 2, 0, 0)
	if _, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r"); code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	if f.downloads.Load() != 2 { // The fake API fails the test when it gets a coverage download.
		t.Errorf("downloads = %d", f.downloads.Load())
	}
}

func TestLapsSkipsFailedRuns(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	f := newFakeAPI(t, 3, 0, 3)
	if _, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r"); code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	if f.downloads.Load() != 2 {
		t.Errorf("downloads = %d, want 2", f.downloads.Load())
	}
	f.downloads.Store(0)
	if _, _, code := runLapsCmd(t, "--github", "--repo", "o/r", "--include-failed"); code != 0 || f.downloads.Load() != 1 {
		// Two results are in the cache from the first call. Only the failed run is new.
		t.Errorf("with the flag: exit %d, downloads %d, want 1", code, f.downloads.Load())
	}
}

func TestLapsRecordsVerdict(t *testing.T) {
	pit := lapsEnv(t)
	if _, _, code := runLapsCmd(t, "--from", writeHistory(t, 10, 10, 13)); code != 0 {
		t.Fatal("exit not 0")
	}
	bs, _, err := otlpout.ReadFile(filepath.Join(pit, "results.otlp.jsonl"))
	must(t, err)
	n := 0
	for _, b := range bs {
		for _, l := range b.Logs {
			if l.EventName == "pitcrew.laps.verdict" {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("verdict records = %d, want 1", n)
	}
	// With --no-record nothing is added.
	pit = lapsEnv(t)
	runLapsCmd(t, "--from", writeHistory(t, 10, 10, 13), "--no-record")
	if _, err := os.Stat(filepath.Join(pit, "results.otlp.jsonl")); err == nil {
		t.Error("the results file exists after --no-record")
	}
}

func TestLapsTokenNotPrinted(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "super-secret-token")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"message":%q}`, r.Header.Get("Authorization"))
		fmt.Fprint(w, r.Header.Get("Authorization"))
	}))
	defer srv.Close()
	lapsAPIBase = srv.URL
	defer func() { lapsAPIBase = "" }()
	stdout, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if strings.Contains(stdout+stderr, "super-secret-token") {
		t.Errorf("token printed:\n%s\n%s", stdout, stderr)
	}
}

func TestLapsBranchDefault(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	f := newFakeAPI(t, 2, 0, 0)
	_, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r", "--fail-on-regression")
	if code != 0 || !strings.Contains(stderr, "using the default branch trunk") || !strings.Contains(f.query.Load().(string), "branch=trunk") {
		t.Fatalf("exit %d, query %v\n%s", code, f.query.Load(), stderr)
	}
	_, stderr, _ = runLapsCmd(t, "--github", "--repo", "o/r")
	if !strings.Contains(stderr, "no --branch") || strings.Contains(f.query.Load().(string), "branch=") {
		t.Errorf("without the flag: query %v\n%s", f.query.Load(), stderr)
	}
	_, stderr, _ = runLapsCmd(t, "--github", "--repo", "o/r", "--branch", "main")
	if strings.Contains(stderr, "no --branch") || !strings.Contains(f.query.Load().(string), "branch=main") {
		t.Errorf("with --branch: query %v\n%s", f.query.Load(), stderr)
	}
}

func TestLapsPrefixHint(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	f := newFakeAPI(t, 2, 0, 0)
	_, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r", "--branch", "main", "--artifact-prefix", "custom-")
	if code != 1 || !strings.Contains(stderr, `"custom-"`) || !strings.Contains(stderr, "--artifact-prefix") || f.downloads.Load() != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
}

func TestLapsLongLineSkipped(t *testing.T) {
	lapsEnv(t)
	dir := writeHistory(t, 6, 10, 10)
	big := filepath.Join(dir, "big.otlp.jsonl")
	must(t, os.WriteFile(big, bytes.Repeat([]byte("x"), 2<<20), 0o600))
	stdout, stderr, code := runLapsCmd(t, "--from", dir)
	if code != 0 || !strings.Contains(stderr, "big.otlp.jsonl") || !strings.Contains(stdout, "| test |") {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

func TestLapsEventFilter(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	f := newFakeAPI(t, 2, 0, 0)
	runLapsCmd(t, "--github", "--repo", "o/r", "--branch", "main")
	if q := f.query.Load().(string); !strings.Contains(q, "event=push") {
		t.Errorf("default query = %s", q)
	}
	runLapsCmd(t, "--github", "--repo", "o/r", "--branch", "main", "--event", "schedule")
	if q := f.query.Load().(string); !strings.Contains(q, "event=schedule") {
		t.Errorf("query = %s", q)
	}
	runLapsCmd(t, "--github", "--repo", "o/r", "--branch", "main", "--event", "any")
	if q := f.query.Load().(string); strings.Contains(q, "event=") {
		t.Errorf("query = %s", q)
	}
}

func TestLapsPrefixHintAllSkipped(t *testing.T) {
	lapsEnv(t)
	t.Setenv("GITHUB_TOKEN", "tok")
	newFakeAPI(t, 1, 0, 1) // the only run has the conclusion failure
	_, stderr, code := runLapsCmd(t, "--github", "--repo", "o/r", "--branch", "main")
	if code != 1 || strings.Contains(stderr, "--artifact-prefix") {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
}
