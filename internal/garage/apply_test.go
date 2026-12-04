// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDocker records each docker call. It never runs docker.
type fakeDocker struct {
	mu    sync.Mutex // the prepull worker calls docker from many goroutines
	calls []string
	reply func(args []string) (string, error)
}

func (f *fakeDocker) Docker(_ context.Context, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(args, " | "))
	f.mu.Unlock()
	if len(args) > 2 && args[0] == "inspect" && args[2] == "{{.State.Running}}" {
		return "true\n", nil
	}
	if f.reply == nil {
		return "", nil
	}
	return f.reply(args)
}

func (f *fakeDocker) has(sub string) bool {
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func get(t *testing.T, n string) Preset {
	t.Helper()
	p, err := Get(n, "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func byName(res []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range res {
		m[r.Setting] = r
	}
	return m
}

func noSleep(time.Duration) {}

func TestPostgresReloadOnly(t *testing.T) {
	f := &fakeDocker{}
	res, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Sleep: noSleep})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"ALTER SYSTEM SET fsync = 'off'", "ALTER SYSTEM SET synchronous_commit = 'off'", "pg_reload_conf()", "pending_restart"} {
		if !f.has(w) {
			t.Fatalf("missing %q in %v", w, f.calls)
		}
	}
	if f.has("restart | -- | c1") {
		t.Fatal("restart without a request")
	}
	for _, r := range res {
		if r.Result != Applied {
			t.Fatalf("%v", r)
		}
	}
}

func pendingReply(args []string) (string, error) {
	if strings.Contains(strings.Join(args, " "), "pending_restart") {
		return "max_wal_senders\nwal_level\n", nil
	}
	return "", nil
}

func TestPostgresPendingRestartSkippedWithoutFlag(t *testing.T) {
	f := &fakeDocker{reply: pendingReply}
	res, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Sleep: noSleep})
	if err != nil {
		t.Fatal(err)
	}
	m := byName(res)
	if m["fsync"].Result != Applied || m["wal_level"].Result != Skipped || !strings.Contains(m["wal_level"].Reason, "--restart") {
		t.Fatalf("%v", res)
	}
	if f.has("restart | -- | c1") {
		t.Fatal("restarted without --restart")
	}
}

func TestPostgresRestartWaitsForReady(t *testing.T) {
	ready := 0
	f := &fakeDocker{}
	f.reply = func(args []string) (string, error) {
		j := strings.Join(args, " ")
		switch {
		case strings.Contains(j, "pending_restart"):
			return pendingReply(args)
		case strings.Contains(j, "pg_isready"):
			ready++
			if ready < 3 {
				return "", errors.New("no response")
			}
		}
		return "", nil
	}
	res, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Restart: true, Sleep: noSleep})
	if err != nil {
		t.Fatal(err)
	}
	if !f.has("restart | -- | c1") || ready != 3 {
		t.Fatalf("ready=%d calls=%v", ready, f.calls)
	}
	// The socket form can answer while the server is not ready for TCP.
	if !f.has("exec | -- | c1 | pg_isready | -U | postgres | -h | 127.0.0.1") {
		t.Fatalf("ready=%d calls=%v", ready, f.calls)
	}
	m := byName(res)
	if m["wal_level"].Result != Applied || m["wal_level"].Reason != "restart" || m["fsync"].Reason != "reload" {
		t.Fatalf("%v", res)
	}
}

func TestPostgresRestartRefusedOnTmpfs(t *testing.T) {
	f := &fakeDocker{}
	f.reply = func(args []string) (string, error) {
		j := strings.Join(args, " ")
		if strings.Contains(j, "inspect") {
			return "tmpfs /var/lib/postgresql/data\n", nil
		}
		return pendingReply(args)
	}
	res, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Restart: true, Sleep: noSleep})
	if err != nil {
		t.Fatal(err)
	}
	if f.has("restart | -- | c1") {
		t.Fatal("restart on tmpfs")
	}
	if r := byName(res)["wal_level"]; r.Result != Skipped || !strings.Contains(r.Reason, "tmpfs") {
		t.Fatalf("%v", r)
	}
}

func TestPostgresRestartTimeoutFails(t *testing.T) {
	f := &fakeDocker{}
	f.reply = func(args []string) (string, error) {
		j := strings.Join(args, " ")
		if strings.Contains(j, "pg_isready") {
			return "", errors.New("no response")
		}
		return pendingReply(args)
	}
	_, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Restart: true, Wait: time.Millisecond, Sleep: func(time.Duration) { time.Sleep(2 * time.Millisecond) }})
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestPostgresAlterFailure(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "SET fsync") {
			return "", errors.New("docker exec: permission denied")
		}
		return "", nil
	}}
	res, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Sleep: noSleep})
	if err == nil || byName(res)["fsync"].Result != Failed {
		t.Fatalf("%v %v", res, err)
	}
}

func TestMySQLApply(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "innodb_doublewrite") {
			return "", errors.New("Variable 'innodb_doublewrite' is a read only variable")
		}
		return "", nil
	}}
	res, err := Apply(context.Background(), f, get(t, "mariadb"), ApplyOptions{Container: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	m := byName(res)
	if m["innodb_flush_log_at_trx_commit"].Result != Applied || m["innodb_doublewrite"].Result != Skipped || m["log_bin"].Result != Skipped {
		t.Fatalf("%v", res)
	}
	if !f.has("SET GLOBAL innodb_flush_log_at_trx_commit = 0") {
		t.Fatal(f.calls)
	}
}

func TestRedisApplyChecksReply(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) {
		if args[len(args)-2] == "appendonly" {
			return "ERR Unsupported CONFIG parameter\n", nil
		}
		return "OK\n", nil
	}}
	res, err := Apply(context.Background(), f, get(t, "redis"), ApplyOptions{Container: "c1"})
	if err == nil {
		t.Fatal("want an error")
	}
	m := byName(res)
	if m["save"].Result != Applied || m["appendonly"].Result != Failed {
		t.Fatalf("%v", res)
	}
	if !f.has("CONFIG | SET | save | ") {
		t.Fatal(f.calls)
	}
}

func TestApplyUnsupported(t *testing.T) {
	_, err := Apply(context.Background(), &fakeDocker{}, get(t, "mongodb"), ApplyOptions{Container: "c"})
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestFindContainerByLabel(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) { return "abc123\n", nil }}
	id, err := FindContainer(context.Background(), f, get(t, "postgres"))
	if err != nil || id != "abc123" || !f.has("label=pit.garage=postgres") {
		t.Fatalf("%q %v %v", id, err, f.calls)
	}
}

func TestFindContainerByImage(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "label=") {
			return "", nil
		}
		return "aaa postgres:17\nbbb redis:7\nccc mypostgres:1\n", nil
	}}
	id, err := FindContainer(context.Background(), f, get(t, "postgres"))
	if err != nil || id != "aaa" {
		t.Fatalf("%q %v", id, err)
	}
}

func TestFindContainerNoneOrMany(t *testing.T) {
	none := &fakeDocker{}
	if _, err := FindContainer(context.Background(), none, get(t, "postgres")); !errors.Is(err, ErrContainer) {
		t.Fatal(err)
	}
	many := &fakeDocker{reply: func([]string) (string, error) { return "a\nb\n", nil }}
	if _, err := FindContainer(context.Background(), many, get(t, "postgres")); !errors.Is(err, ErrContainer) {
		t.Fatal(err)
	}
}

func TestApplyDetectsContainer(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) {
		if args[0] == "ps" {
			return "xyz\n", nil
		}
		return "", nil
	}}
	if _, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Sleep: noSleep}); err != nil {
		t.Fatal(err)
	}
	if !f.has("exec | -- | xyz | psql") {
		t.Fatal(f.calls)
	}
}

func TestApplyRefusesMissingOrStoppedContainer(t *testing.T) {
	r := runnerFunc(func(args ...string) (string, error) {
		if args[0] == "inspect" {
			return "", errors.New("docker inspect: No such container: nope")
		}
		return "", nil
	})
	if _, err := Apply(context.Background(), r, get(t, "postgres"), ApplyOptions{Container: "nope"}); !errors.Is(err, ErrContainer) {
		t.Fatal(err)
	}
	r = runnerFunc(func(args ...string) (string, error) {
		if args[0] == "inspect" {
			return "false\n", nil
		}
		t.Fatalf("unexpected call %v", args)
		return "", nil
	})
	if _, err := Apply(context.Background(), r, get(t, "postgres"), ApplyOptions{Container: "c"}); !errors.Is(err, ErrContainer) {
		t.Fatal(err)
	}
}

type runnerFunc func(args ...string) (string, error)

func (f runnerFunc) Docker(_ context.Context, args ...string) (string, error) { return f(args...) }

func TestMissingDockerGivesOneError(t *testing.T) {
	r := runnerFunc(func(args ...string) (string, error) { return "", ErrNoDocker })
	for _, o := range []ApplyOptions{{}, {Container: "c1"}} {
		_, err := Apply(context.Background(), r, get(t, "postgres"), o)
		if !errors.Is(err, ErrNoDocker) || errors.Is(err, ErrContainer) {
			t.Fatalf("%+v: %v", o, err)
		}
		if strings.Contains(err.Error(), "container not found") {
			t.Fatal(err)
		}
	}
}

func TestOSRunnerMissingDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (OSRunner{}).Docker(context.Background(), "ps"); !errors.Is(err, ErrNoDocker) {
		t.Fatal(err)
	}
}

func TestInspectOtherErrorIsNotContainerError(t *testing.T) {
	r := runnerFunc(func(args ...string) (string, error) {
		return "", errors.New("docker inspect: Cannot connect to the Docker daemon")
	})
	_, err := Apply(context.Background(), r, get(t, "postgres"), ApplyOptions{Container: "c1"})
	if err == nil || errors.Is(err, ErrContainer) {
		t.Fatal(err)
	}
}

func TestContainerNameThatLooksLikeFlag(t *testing.T) {
	for _, c := range []string{"-x", "--privileged"} {
		r := runnerFunc(func(args ...string) (string, error) { t.Fatalf("docker called: %v", args); return "", nil })
		if _, err := Apply(context.Background(), r, get(t, "postgres"), ApplyOptions{Container: c}); !errors.Is(err, ErrContainer) {
			t.Fatalf("%q: %v", c, err)
		}
	}
	if ValidContainer("") == nil || ValidContainer("ok_1") != nil {
		t.Fatal("ValidContainer")
	}
}

func TestDockerCallsPassDoubleDash(t *testing.T) {
	f := &fakeDocker{reply: pendingReply}
	if _, err := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Restart: true, Sleep: noSleep}); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if (strings.HasPrefix(c, "exec") || strings.HasPrefix(c, "restart") || strings.HasPrefix(c, "inspect")) && !strings.Contains(c, "| -- | c1") {
			t.Fatalf("no -- before the container: %s", c)
		}
	}
}

func TestRestartRefusedOnMountTmpfs(t *testing.T) {
	f := &fakeDocker{}
	f.reply = func(args []string) (string, error) {
		if args[0] == "inspect" {
			return "volume /x\ntmpfs /var/lib/postgresql\n", nil
		}
		return pendingReply(args)
	}
	res, _ := Apply(context.Background(), f, get(t, "postgres"), ApplyOptions{Container: "c1", Restart: true, Sleep: noSleep})
	if f.has("restart | -- | c1") || byName(res)["wal_level"].Result != Skipped {
		t.Fatalf("%v %v", res, f.calls)
	}
}

func TestImageMatchWithRegistryPrefix(t *testing.T) {
	f := &fakeDocker{reply: func(args []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "label=") {
			return "", nil
		}
		return "aaa docker.io/library/postgres:17\n", nil
	}}
	if id, err := FindContainer(context.Background(), f, get(t, "postgres")); err != nil || id != "aaa" {
		t.Fatal(id, err)
	}
}
