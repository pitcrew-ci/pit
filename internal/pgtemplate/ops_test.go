// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var bg = context.Background()

func opt(strategy, hint string) Options {
	return Options{DSN: "postgres://u:pw@127.0.0.1:5432/postgres", Template: "tpl", Strategy: strategy, ReflinkHint: hint}
}

func TestCreateMigrate(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	var gotLine string
	var gotEnv []string
	o.RunCmd = func(_ context.Context, line string, env []string) error { gotLine, gotEnv = line, env; return nil }
	out, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "migrate up", Fingerprint: "ab12"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`CREATE DATABASE "tpl"`,
		`COMMENT ON DATABASE "tpl" IS 'pit-building:'`,
		`ALTER DATABASE "tpl" IS_TEMPLATE true ALLOW_CONNECTIONS false`,
		`COMMENT ON DATABASE "tpl" IS 'pit-template:ab12'`,
	}
	if !reflect.DeepEqual(f.execs, want) {
		t.Errorf("got %q", f.execs)
	}
	if gotLine != "migrate up" || !contains(gotEnv, "PGDATABASE=tpl") || !contains(gotEnv, "DATABASE_URL=postgres://u:pw@127.0.0.1:5432/tpl") {
		t.Errorf("line %q env %q", gotLine, gotEnv)
	}
	if out.Strategy != "wal_log" || out.VersionNum != 170002 || !f.closed {
		t.Errorf("%+v", out)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestCreateMigrateFails(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	o.RunCmd = func(context.Context, string, []string) error { return errors.New("boom") }
	_, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x"})
	if err == nil {
		t.Fatal("want error")
	}
	if last := f.execs[len(f.execs)-1]; last != `DROP DATABASE "tpl" WITH (FORCE)` {
		t.Errorf("last SQL %q", last)
	}
	if _, ok := f.comments["tpl"]; ok {
		t.Error("half-made template stays")
	}
}

func TestCreateSkipsCurrent(t *testing.T) {
	f := newFake("170002")
	f.comments["tpl"] = "pit-template:ab12"
	o, _ := f.ops()
	out, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x", Fingerprint: "ab12"})
	if err != nil || !out.Skipped || len(f.execs) != 0 {
		t.Errorf("%v %+v %q", err, out, f.execs)
	}
	// an empty fingerprint never skips
	f.comments["tpl"] = "pit-template:"
	out, err = o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x"})
	if err != nil || out.Skipped {
		t.Errorf("%v %+v", err, out)
	}
}

func TestCreateReplacesOld(t *testing.T) {
	f := newFake("170002")
	f.comments["tpl"] = "pit-template:old"
	o, _ := f.ops()
	if _, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x", Fingerprint: "ee01"}); err != nil {
		t.Fatal(err)
	}
	want := []string{`ALTER DATABASE "tpl" IS_TEMPLATE false`, `DROP DATABASE "tpl" WITH (FORCE)`, `CREATE DATABASE "tpl"`}
	if !reflect.DeepEqual(f.execs[:3], want) {
		t.Errorf("got %q", f.execs)
	}
}

func TestCreateRefusesForeignDatabase(t *testing.T) {
	f := newFake("170002")
	f.comments["tpl"] = ""
	o, _ := f.ops()
	if _, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x"}); err == nil || len(f.execs) != 0 {
		t.Errorf("%v %q", err, f.execs)
	}
}

func TestCreateSourceForce(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	if _, err := o.Create(bg, opt("auto", "no"), CreateInput{Source: "app", Force: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.execs[0], "SELECT pg_terminate_backend") || f.execs[1] != `CREATE DATABASE "tpl" TEMPLATE "app" STRATEGY = WAL_LOG` {
		t.Errorf("got %q", f.execs)
	}
	f2 := newFake("170002")
	o2, _ := f2.ops()
	if _, err := o2.Create(bg, opt("auto", "no"), CreateInput{Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if count(f2.execs, "SELECT pg_terminate_backend") != 0 {
		t.Error("no force: no terminate")
	}
}

func TestCreateNeedsOneInput(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	for _, in := range []CreateInput{{}, {Source: "a", Migrate: "b"}, {Migrate: "x", Fingerprint: "ZZ'"}} {
		_, err := o.Create(bg, opt("auto", "no"), in)
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if len(f.execs) != 0 || len(f.queries) != 0 {
		t.Error("no SQL must run")
	}
}

func TestCloneSQL(t *testing.T) {
	f := newFake("180001")
	f.comments["tpl"] = "pit-template:x"
	o, _ := f.ops()
	out, err := o.Clone(bg, opt("clone", "yes"), CloneInput{Names: []string{"c1"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`SET file_copy_method = clone`,
		`CREATE DATABASE "c1" TEMPLATE "tpl" STRATEGY = FILE_COPY`,
		`COMMENT ON DATABASE "c1" IS 'pit-clone:tpl'`,
	}
	if !reflect.DeepEqual(f.execs, want) || out.Strategy != "clone" || out.Reflink != "yes" {
		t.Errorf("%q %+v", f.execs, out)
	}
}

func TestCloneReflinkFromDataDir(t *testing.T) {
	f := newFake("180001")
	o, _ := f.ops()
	o.Reflink = func(p string) string {
		if p != "/data" {
			t.Errorf("path %q", p)
		}
		return "yes"
	}
	out, err := o.Clone(bg, opt("auto", "auto"), CloneInput{Names: []string{"c1"}})
	if err != nil || out.Reflink != "yes" || out.Strategy != "wal_log" {
		t.Errorf("%v %+v", err, out)
	}
	// a remote host: reflink is unknown, so wal_log
	f2 := newFake("180001")
	o2, _ := f2.ops()
	o2.Reflink = func(string) string { t.Error("must not check"); return "yes" }
	op := opt("auto", "auto")
	op.DSN = "postgres://u:pw@db.example.com/postgres"
	out, err = o2.Clone(bg, op, CloneInput{Names: []string{"c1"}})
	if err != nil || out.Strategy != "wal_log" || out.Reflink != "unknown" || out.Reason == "" {
		t.Errorf("%v %+v", err, out)
	}
}

func TestCloneFallback(t *testing.T) {
	f := newFake("170002")
	f.failNext("CREATE DATABASE", sqlErr{"22023"})
	o, _ := f.ops()
	out, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}})
	if err != nil {
		t.Fatal(err)
	}
	creates := []string{}
	for _, s := range f.execs {
		if strings.HasPrefix(s, "CREATE") {
			creates = append(creates, s)
		}
	}
	if len(creates) != 2 || strings.Contains(creates[1], "STRATEGY") || out.Fallback != "wal_log" {
		t.Errorf("%q %+v", creates, out)
	}
	// a second refusal is an error
	f2 := newFake("170002")
	f2.failNext("CREATE DATABASE", sqlErr{"22023"}, sqlErr{"22023"})
	o2, _ := f2.ops()
	if _, err := o2.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}}); err == nil {
		t.Error("want error")
	}
}

func TestCloneRetryInUse(t *testing.T) {
	f := newFake("170002")
	f.failNext("CREATE DATABASE", sqlErr{"55006"}, sqlErr{"55006"})
	o, sleeps := f.ops()
	if _, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}}); err != nil {
		t.Fatal(err)
	}
	if n := count(f.execs, "CREATE DATABASE"); n != 3 || len(*sleeps) != 2 || (*sleeps)[0] != 200*time.Millisecond {
		t.Errorf("creates %d sleeps %v", n, *sleeps)
	}
	f2 := newFake("170002")
	f2.failNext("CREATE DATABASE", sqlErr{"55006"}, sqlErr{"55006"}, sqlErr{"55006"}, sqlErr{"55006"}, sqlErr{"55006"}, sqlErr{"55006"})
	o2, _ := f2.ops()
	if _, err := o2.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}}); err == nil || count(f2.execs, "CREATE DATABASE") != 5 {
		t.Errorf("%v %d", err, count(f2.execs, "CREATE DATABASE"))
	}
}

func TestCloneIfExists(t *testing.T) {
	mk := func() (*fakeDB, Ops) {
		f := newFake("170002")
		f.comments["c1"] = "pit-clone:tpl"
		o, _ := f.ops()
		return f, o
	}
	f, o := mk()
	if _, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}, IfExists: "error"}); err == nil || len(f.execs) != 0 {
		t.Errorf("error mode: %v %q", err, f.execs)
	}
	f, o = mk()
	out, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}, IfExists: "reuse"})
	if err != nil || len(f.execs) != 0 || len(out.Databases) != 1 {
		t.Errorf("reuse: %v %q %+v", err, f.execs, out)
	}
	f, o = mk()
	if _, err = o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}, IfExists: "replace"}); err != nil || f.execs[0] != `DROP DATABASE "c1" WITH (FORCE)` || count(f.execs, "CREATE DATABASE") != 1 {
		t.Errorf("replace: %v %q", err, f.execs)
	}
	f, o = mk()
	f.comments["c1"] = "other"
	if _, err = o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}, IfExists: "replace"}); err == nil || len(f.execs) != 0 {
		t.Errorf("foreign: %v %q", err, f.execs)
	}
}

func TestCloneBadNameRunsNoSQL(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	_, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{`a";DROP DATABASE x;--`}})
	var ue *UsageError
	if !errors.As(err, &ue) || len(f.execs) != 0 || len(f.queries) != 0 {
		t.Errorf("%v", err)
	}
}

func TestDropClonesOnly(t *testing.T) {
	f := newFake("170002")
	f.comments["tpl"] = "pit-template:x"
	f.comments["c1"] = "pit-clone:tpl"
	f.comments["c2"] = "pit-clone:tpl"
	o, _ := f.ops()
	out, err := o.Drop(bg, opt("auto", "no"), true)
	if err != nil || len(out.Databases) != 2 {
		t.Fatalf("%v %+v", err, out)
	}
	if _, ok := f.comments["tpl"]; !ok {
		t.Error("the template must stay")
	}
	out, err = o.Drop(bg, opt("auto", "no"), false)
	if err != nil || !reflect.DeepEqual(out.Databases, []string{"tpl"}) {
		t.Fatalf("%v %+v", err, out)
	}
	if f.execs[len(f.execs)-2] != `ALTER DATABASE "tpl" IS_TEMPLATE false` {
		t.Errorf("%q", f.execs)
	}
}

func TestDropIgnoresForeign(t *testing.T) {
	f := newFake("170002")
	f.comments["tpl"] = "something else"
	f.comments["c1"] = "pit-clone:other"
	f.comments["mine"] = ""
	o, _ := f.ops()
	out, err := o.Drop(bg, opt("auto", "no"), false)
	if err != nil || len(out.Databases) != 0 || len(f.execs) != 0 {
		t.Errorf("%v %+v %q", err, out, f.execs)
	}
}

func TestAutoFollowsFsync(t *testing.T) {
	f := newFake("170002")
	f.fsync = "off"
	o, _ := f.ops()
	out, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}})
	if err != nil || out.Strategy != "file_copy" || out.Reason != "fsync is off" {
		t.Errorf("%v %+v", err, out)
	}
	if !contains(f.execs, `CREATE DATABASE "c1" TEMPLATE "tpl" STRATEGY = FILE_COPY`) {
		t.Errorf("%q", f.execs)
	}
}

func TestCreateRecoversHalfMade(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	o.RunCmd = func(context.Context, string, []string) error { return errors.New("boom") }
	f.failNext("DROP DATABASE", errors.New("drop failed"))
	_, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x", Fingerprint: "ab"})
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "cleanup failed") {
		t.Fatalf("both errors must show: %v", err)
	}
	if f.comments["tpl"] != "pit-building:" {
		t.Fatalf("the half-made template needs the building marker: %q", f.comments["tpl"])
	}
	// The same fingerprint must not skip a half-made template.
	o.RunCmd = func(context.Context, string, []string) error { return nil }
	out, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x", Fingerprint: "ab"})
	if err != nil || out.Skipped {
		t.Fatalf("%v %+v", err, out)
	}
	if f.comments["tpl"] != "pit-template:ab" {
		t.Errorf("comment %q", f.comments["tpl"])
	}
}

func TestCreateCleanupUsesLiveContext(t *testing.T) {
	f := newFake("170002")
	o, _ := f.ops()
	ctx, cancel := context.WithCancel(bg)
	o.RunCmd = func(context.Context, string, []string) error { cancel(); return errors.New("cancelled") }
	if _, err := o.Create(ctx, opt("auto", "no"), CreateInput{Migrate: "x"}); err == nil {
		t.Fatal("want error")
	}
	if _, ok := f.comments["tpl"]; ok {
		t.Error("the cleanup must run after a cancel")
	}
}

func TestCreateReplaceDropsOldClones(t *testing.T) {
	f := newFake("170002")
	f.comments["tpl"] = "pit-template:old"
	f.comments["tpl_1"] = "pit-clone:tpl"
	o, _ := f.ops()
	if _, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x", Fingerprint: "ee01"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.comments["tpl_1"]; ok {
		t.Error("old clone stays")
	}
}

func TestCloneReuseNeedsMarker(t *testing.T) {
	f := newFake("170002")
	f.comments["c1"] = "pit-clone:other"
	o, _ := f.ops()
	if _, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}, IfExists: "reuse"}); err == nil {
		t.Error("a clone of another template must not be reused")
	}
}

func TestLockComesFirst(t *testing.T) {
	for _, op := range []string{"create", "clone", "drop"} {
		f := newFake("170002")
		o, _ := f.ops()
		switch op {
		case "create":
			o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x"})
		case "clone":
			o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}})
		default:
			o.Drop(bg, opt("auto", "no"), false)
		}
		if len(f.queries) == 0 || !strings.HasPrefix(f.queries[0], "SELECT 1 FROM (SELECT pg_advisory_lock") {
			t.Errorf("%s: first query %q", op, f.queries)
		}
	}
}

// Two creates of one template at the same time: the lock makes the second
// one see the finished template.
func TestParallelCreateAndClone(t *testing.T) {
	f := newFake("170002")
	var adv sync.Mutex
	var running, maxRunning int32
	o := Ops{
		Dial: func(context.Context, string, string) (DB, error) { return &lockConn{f: f, adv: &adv}, nil },
		RunCmd: func(context.Context, string, []string) error {
			n := atomic.AddInt32(&running, 1)
			if n > maxRunning {
				maxRunning = n
			}
			time.Sleep(60 * time.Millisecond)
			atomic.AddInt32(&running, -1)
			return nil
		},
		Sleep: func(time.Duration) {},
	}
	var wg sync.WaitGroup
	var skipped, made, cloneErr int32
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := o.Create(bg, opt("auto", "no"), CreateInput{Migrate: "x", Fingerprint: "ab"})
			if err != nil {
				t.Error(err)
			} else if out.Skipped {
				atomic.AddInt32(&skipped, 1)
			} else {
				atomic.AddInt32(&made, 1)
			}
		}()
	}
	wg.Add(1)
	go func() { // a clone that starts while the template is made
		defer wg.Done()
		time.Sleep(20 * time.Millisecond)
		if _, err := o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}}); err != nil {
			atomic.AddInt32(&cloneErr, 1)
		}
	}()
	wg.Wait()
	if made != 1 || skipped != 1 || maxRunning != 1 || cloneErr != 0 {
		t.Errorf("made %d skipped %d max running %d clone errors %d", made, skipped, maxRunning, cloneErr)
	}
	if n := count(f.execs, "CREATE DATABASE \"tpl\""); n != 1 {
		t.Errorf("template created %d times", n)
	}
}

func TestCreateCommentFailsCleansUp(t *testing.T) {
	for _, in := range []CreateInput{{Migrate: "x"}, {Source: "app"}} {
		f := newFake("170002")
		f.failNext("COMMENT ON DATABASE", errors.New("comment failed"))
		o, _ := f.ops()
		_, err := o.Create(bg, opt("auto", "no"), in)
		if err == nil || !strings.Contains(err.Error(), "comment failed") {
			t.Fatalf("%+v: %v", in, err)
		}
		if _, ok := f.comments["tpl"]; ok {
			t.Errorf("%+v: the new database stays", in)
		}
		// the drop fails too: both errors show, and the marker allows recovery
		f2 := newFake("170002")
		f2.failNext("COMMENT ON DATABASE", errors.New("comment failed"))
		f2.failNext("DROP DATABASE", errors.New("drop failed"))
		o2, _ := f2.ops()
		_, err = o2.Create(bg, opt("auto", "no"), in)
		if err == nil || !strings.Contains(err.Error(), "comment failed") || !strings.Contains(err.Error(), "drop failed") {
			t.Errorf("%+v: both errors must show: %v", in, err)
		}
	}
}

func TestDropDBVersion(t *testing.T) {
	for v, want := range map[int]string{120000: `DROP DATABASE "x"`, 129999: `DROP DATABASE "x"`, 130000: `DROP DATABASE "x" WITH (FORCE)`, 180001: `DROP DATABASE "x" WITH (FORCE)`} {
		f := newFake("170002")
		s := &session{db: f, version: v}
		if err := s.dropDB(bg, "x"); err != nil || f.execs[0] != want {
			t.Errorf("%d: %q %v", v, f.execs, err)
		}
	}
}
