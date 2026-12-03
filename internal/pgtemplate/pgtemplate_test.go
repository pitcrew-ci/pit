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
		v       int
		reflink string
		want    string
	}{
		{140010, "yes", StrategyLegacy},
		{149999, "no", StrategyLegacy},
		{150000, "yes", StrategyWalLog},
		{170005, "yes", StrategyWalLog},
		{179999, "unknown", StrategyWalLog},
		{180000, "yes", StrategyClone},
		{180001, "no", StrategyWalLog},
		{180001, "unknown", StrategyWalLog},
		{190000, "yes", StrategyClone},
	}
	for _, r := range rows {
		got, err := Pick("auto", r.v, r.reflink)
		if err != nil || got != r.want {
			t.Errorf("%d %s: got %q, %v; want %q", r.v, r.reflink, got, err, r.want)
		}
	}
	for _, c := range []struct {
		want string
		v    int
	}{{"clone", 170000}, {"wal_log", 140000}, {"file_copy", 140000}, {"fast", 180000}} {
		if _, err := Pick(c.want, c.v, "yes"); err == nil {
			t.Errorf("%s %d: want error", c.want, c.v)
		}
	}
	if got, err := Pick("legacy", 180000, "yes"); err != nil || got != "legacy" {
		t.Errorf("legacy: %q %v", got, err)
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
