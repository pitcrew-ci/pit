// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"context"
	"errors"
	"reflect"
	"strings"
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
	if last := f.execs[len(f.execs)-1]; last != `DROP DATABASE "tpl"` {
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
	want := []string{`ALTER DATABASE "tpl" IS_TEMPLATE false`, `DROP DATABASE "tpl"`, `CREATE DATABASE "tpl"`}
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
	if _, err = o.Clone(bg, opt("auto", "no"), CloneInput{Names: []string{"c1"}, IfExists: "replace"}); err != nil || f.execs[0] != `DROP DATABASE "c1"` || count(f.execs, "CREATE DATABASE") != 1 {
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
