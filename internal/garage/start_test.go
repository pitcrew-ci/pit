// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

const testID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

var testDigest = "sha256:" + strings.Repeat("a", 64)

func startOpts(image string) StartOptions { return StartOptions{Image: image, Name: "db"} }

func TestStartArgsMatchThePreset(t *testing.T) {
	for _, tag := range []string{"17", "19"} {
		got, err := StartArgs(startOpts("postgres:" + tag))
		if err != nil {
			t.Fatal(err)
		}
		p, _ := Get("postgres", tag)
		want, err := FormatWith(p, "docker-args", FormatOptions{Health: true})
		if err != nil {
			t.Fatal(err)
		}
		q := make([]string, len(got))
		for i, w := range got {
			q[i] = quote(w)
		}
		if s := strings.Join(q, " ") + "\n"; s != "run -d --name db -p 5432:5432 --label pit.garage=postgres "+want {
			t.Errorf("tag %s: got %s want %s", tag, s, want)
		}
	}
}

func TestStartArgsOptions(t *testing.T) {
	o := startOpts("postgres:17@" + testDigest)
	o.HostPort, o.DBUser, o.Password, o.NoStartInterval = 6000, "app", "it's $x", true
	got, err := StartArgs(o)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(got, "\n")
	for _, want := range []string{"6000:5432", "postgres:17@" + testDigest, "POSTGRES_USER=app", "POSTGRES_PASSWORD=it's $x", "pg_isready -U app -h 127.0.0.1", "/var/lib/postgresql/data"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(s, "--health-start-interval") {
		t.Errorf("a start interval is in %q", got)
	}
}

func TestStartArgsRefuse(t *testing.T) {
	bad := map[string]StartOptions{
		"mysql":      startOpts("mysql:9.7"),
		"registry":   startOpts("ghcr.io/x/postgres:17"),
		"empty":      startOpts(""),
		"empty tag":  startOpts("postgres:"),
		"flag tag":   startOpts("postgres:-x"),
		"digest":     startOpts("postgres:17@sha256:12"),
		"no tag":     startOpts("postgres@" + testDigest),
		"flag name":  {Image: "postgres", Name: "-rm"},
		"path name":  {Image: "postgres", Name: "../x"},
		"port":       {Image: "postgres", Name: "db", HostPort: 70000},
		"user":       {Image: "postgres", Name: "db", DBUser: "a b"},
		"line break": {Image: "postgres", Name: "db", Password: "a\nb"},
	}
	for n, o := range bad {
		if got, err := StartArgs(o); err == nil {
			t.Errorf("%s: got %v, want an error", n, got)
		}
	}
	if _, err := StartArgs(startOpts("mysql:9.7")); err == nil || !strings.Contains(err.Error(), StartRecipe) {
		t.Errorf("mysql: err = %v, want the recipe", err)
	}
}

// startWith runs Start with a worker that runs in the same process.
func startWith(t *testing.T, dir string, r Runner) {
	t.Helper()
	err := Start(dir, "db", []string{"run", "-e", "POSTGRES_PASSWORD=secret", "x"}, func(d, n string) (int, error) {
		if r == nil {
			return 7, nil // the worker has not run yet
		}
		return 7, StartWorker(context.Background(), r, d, n)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func dockerFake(inspect ...string) *fakeDocker {
	i := 0
	return &fakeDocker{reply: func(a []string) (string, error) {
		switch a[0] {
		case "run":
			return testID + "\n", nil
		case "inspect":
			s := inspect[min(i, len(inspect)-1)]
			i++
			return s + "\n", nil
		}
		return "", nil
	}}
}

func wait(r Runner, dir string, timeout time.Duration, pids ...int) error {
	return StartWait(context.Background(), r, dir, "db", timeout, aliveSet(pids...), func(time.Duration) {})
}

func TestStartWaitHealthy(t *testing.T) {
	dir := t.TempDir()
	f := dockerFake("running starting", "running starting", "running healthy")
	startWith(t, dir, f)
	if err := wait(f, dir, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 4 || !f.has(testID) {
		t.Fatalf("calls %q", f.calls)
	}
	for _, n := range names(t, dir) { // no file keeps the password
		if strings.Contains(readFile(t, dir+"/"+n), "secret") {
			t.Errorf("%s holds the password", n)
		}
	}
	if err := wait(f, dir, time.Minute); err != nil { // a second wait is fine
		t.Fatal(err)
	}
}

func TestStartWaitFails(t *testing.T) {
	for n, want := range map[string]string{
		"exited unhealthy": "state exited", "running unhealthy": "health unhealthy",
	} {
		dir := t.TempDir()
		f := dockerFake(n)
		startWith(t, dir, f)
		if err := wait(f, dir, time.Minute); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", n, err)
		}
	}
	dir := t.TempDir()
	f := dockerFake("running starting")
	startWith(t, dir, f)
	if err := wait(f, dir, time.Millisecond); err == nil || !strings.Contains(err.Error(), "not healthy in 1ms: state running, health starting") {
		t.Errorf("timeout: err = %v", err)
	}
	if err := wait(f, t.TempDir(), time.Minute); !errors.Is(err, ErrNoStart) {
		t.Errorf("no start: err = %v", err)
	}
}

func TestStartWaitWorker(t *testing.T) {
	dir := t.TempDir()
	startWith(t, dir, nil)
	if err := wait(dockerFake(""), dir, time.Millisecond, 7); err == nil || !strings.Contains(err.Error(), "did not end") {
		t.Errorf("live worker: err = %v", err)
	}
	if err := wait(dockerFake(""), dir, time.Minute); err == nil || !strings.Contains(err.Error(), "stopped early") {
		t.Errorf("dead worker: err = %v", err)
	}
}

func TestStartDockerRunFails(t *testing.T) {
	dir := t.TempDir()
	f := &fakeDocker{reply: func(a []string) (string, error) {
		if a[0] == "run" { // the container exists, but the port is in use
			return testID + "\n", errors.New("docker run: port is already allocated")
		}
		return "", nil
	}}
	startWith(t, dir, f)
	if err := wait(f, dir, time.Minute); err == nil || !strings.Contains(err.Error(), "port is already allocated") {
		t.Errorf("err = %v", err)
	}
	if !f.has("rm | -f | -v | " + testID) {
		t.Errorf("the created container stays: %q", f.calls)
	}
}

func TestStartTwice(t *testing.T) {
	dir := t.TempDir()
	f := dockerFake("running healthy")
	startWith(t, dir, f)
	if err := Start(dir, "db", nil, func(string, string) (int, error) { return 1, nil }); err == nil {
		t.Fatal("a second start with the same name must fail")
	}
	StopStarted(context.Background(), f, dir, "")
	startWith(t, dir, f) // after a stop the name is free
	if err := wait(f, dir, time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestStartSpawnFails(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("boom")
	if err := Start(dir, "db", []string{"x"}, func(string, string) (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n := names(t, dir); len(n) != 0 {
		t.Fatalf("files %v", n)
	}
}

func TestStopStarted(t *testing.T) {
	dir := t.TempDir()
	f := dockerFake("running healthy")
	startWith(t, dir, f)
	if res := StopStarted(context.Background(), f, dir, "other"); len(res) != 0 {
		t.Fatalf("other name: %v", res)
	}
	if res := StopStarted(context.Background(), f, dir, ""); len(res) != 1 || res[0].Result != Applied {
		t.Fatalf("res %v", res)
	}
	if !f.has("rm | -f | -v | " + testID) {
		t.Fatalf("calls %q", f.calls)
	}
	if res := StopStarted(context.Background(), f, dir, ""); len(res) != 0 {
		t.Fatalf("second stop: %v", res)
	}
	if err := wait(f, dir, time.Minute); !errors.Is(err, ErrNoStart) {
		t.Fatalf("wait after stop: %v", err)
	}
}

// The stop comes during the image pull: the worker removes the container.
func TestStopDuringThePull(t *testing.T) {
	dir := t.TempDir()
	startWith(t, dir, nil)
	f := dockerFake("running healthy")
	if res := StopStarted(context.Background(), f, dir, ""); len(res) != 1 || res[0].Result != Applied || len(f.calls) != 0 {
		t.Fatalf("res %v, calls %q", res, f.calls)
	}
	if err := StartWorker(context.Background(), f, dir, "db"); err != nil {
		t.Fatal(err)
	}
	if !f.has("rm | -f | -v | " + testID) {
		t.Fatalf("calls %q", f.calls)
	}
}

// TestIntegrationStart runs a real container. It runs only when
// PIT_GARAGE_DOCKER_TEST=1.
func TestIntegrationStart(t *testing.T) {
	if os.Getenv("PIT_GARAGE_DOCKER_TEST") != "1" {
		t.Skip("set PIT_GARAGE_DOCKER_TEST=1 to run the docker test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir := t.TempDir()
	o := StartOptions{Image: "postgres:17", Name: "pit-start-it", HostPort: 55432, DBUser: "app", Password: "it's $x"}
	args, err := StartArgs(o)
	if err != nil {
		t.Fatal(err)
	}
	r := OSRunner{}
	done := make(chan error, 1)
	if err := Start(dir, o.Name, args, func(d, n string) (int, error) {
		go func() { done <- StartWorker(ctx, r, d, n) }()
		return 7, nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StopStarted(context.Background(), r, dir, "") })
	if err := StartWait(ctx, r, dir, o.Name, 3*time.Minute, aliveSet(7), time.Sleep); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	out, err := psql(ctx, r, ApplyOptions{Container: o.Name, DBUser: "app"}, "SHOW fsync")
	if err != nil || strings.TrimSpace(out) != "off" {
		t.Fatalf("fsync = %q, %v", out, err)
	}
	if res := StopStarted(ctx, r, dir, ""); len(res) != 1 || res[0].Result != Applied {
		t.Fatalf("stop: %v", res)
	}
	if out, _ := r.Docker(ctx, "ps", "-aq", "--filter", "name="+o.Name); strings.TrimSpace(out) != "" {
		t.Fatalf("the container stays: %q", out)
	}
}
