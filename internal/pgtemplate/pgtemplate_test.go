// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"errors"
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for _, s := range []string{"app_test", "_x", "a1"} {
		if err := ValidName(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"App", `a"b`, "a;b", "", strings.Repeat("a", 64), "1a", "a-b"} {
		err := ValidName(s)
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Errorf("%q: want usage error, got %v", s, err)
		}
	}
}

func TestCloneName(t *testing.T) {
	if CloneName("t", "k") != CloneName("t", "k") {
		t.Error("same key must give the same name")
	}
	if CloneName("t", "k1") == CloneName("t", "k2") {
		t.Error("two keys must give two names")
	}
	n := CloneName(strings.Repeat("a", 60), "key")
	if len(n) > 63 || ValidName(n) != nil {
		t.Errorf("bad name %q", n)
	}
	if got := CloneName("t", "k"); len(got) != len("t_")+12 {
		t.Errorf("got %q", got)
	}
}

func TestStrategyAuto(t *testing.T) {
	rows := []struct {
		v     int
		fsync string
		want  string
	}{
		{140010, "off", StrategyLegacy},
		{149999, "on", StrategyLegacy},
		{150000, "off", StrategyFileCopy},
		{170005, "off", StrategyFileCopy},
		{150000, "on", StrategyWalLog},
		{179999, "", StrategyWalLog},
		{180001, "off", StrategyFileCopy},
		{180001, "on", StrategyWalLog},
		{190000, "", StrategyWalLog},
	}
	for _, r := range rows {
		got, reason, err := Pick("auto", r.v, r.fsync)
		if err != nil || got != r.want || reason == "" {
			t.Errorf("%d %q: got %q, %q, %v; want %q", r.v, r.fsync, got, reason, err, r.want)
		}
	}
	for _, c := range []struct {
		want string
		v    int
	}{{"clone", 170000}, {"wal_log", 140000}, {"file_copy", 140000}, {"fast", 180000}} {
		if _, _, err := Pick(c.want, c.v, "off"); err == nil {
			t.Errorf("%s %d: want error", c.want, c.v)
		}
	}
	if got, _, err := Pick("clone", 180000, "on"); err != nil || got != "clone" {
		t.Errorf("explicit clone: %q %v", got, err)
	}
}

func TestCreateSQL(t *testing.T) {
	cases := map[string][]string{
		"legacy":    {`CREATE DATABASE "n" TEMPLATE "t"`},
		"wal_log":   {`CREATE DATABASE "n" TEMPLATE "t" STRATEGY = WAL_LOG`},
		"file_copy": {`CREATE DATABASE "n" TEMPLATE "t" STRATEGY = FILE_COPY`},
		"clone":     {`SET file_copy_method = clone`, `CREATE DATABASE "n" TEMPLATE "t" STRATEGY = FILE_COPY`},
	}
	for s, want := range cases {
		got := CreateSQL("n", "t", s)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: got %q", s, got)
		}
	}
}

func TestRedact(t *testing.T) {
	dsn := "postgres://postgres:S3CRET@db.example.com:5432/app"
	err := errors.New("failed to connect to `user=postgres database=app`: 10.1.2.3:5432 (db.example.com): password for user \"postgres\" S3CRET; postgresql is down")
	got := Redact(dsn, err).Error()
	for _, bad := range []string{"S3CRET", "10.1.2.3", "db.example.com", "user=postgres", `user "postgres"`} {
		if strings.Contains(got, bad) {
			t.Errorf("%q in %q", bad, got)
		}
	}
	if !strings.Contains(got, "postgresql is down") {
		t.Errorf("readable text lost: %q", got)
	}
}
