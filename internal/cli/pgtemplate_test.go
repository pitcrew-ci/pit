// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pitcrew-ci/pit/internal/pgtemplate"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

type cliFakeDB struct {
	mu    *sync.Mutex
	execs *[]string
}

func (f cliFakeDB) Exec(_ context.Context, sql string, _ ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.execs = append(*f.execs, sql)
	return nil
}

func (f cliFakeDB) QueryStrings(_ context.Context, sql string, _ ...any) ([]string, error) {
	if sql == "SHOW server_version_num" {
		return []string{"170002"}, nil
	}
	return nil, nil
}
func (f cliFakeDB) Close(context.Context) error { return nil }

// useFakeDial replaces the dialer. It returns the list of executed SQL.
func useFakeDial(t *testing.T, dialErr error) *[]string {
	t.Helper()
	execs := &[]string{}
	old := pgDialer
	t.Cleanup(func() { pgDialer = old })
	pgDialer = func(_ context.Context, dsn, _ string) (pgtemplate.DB, error) {
		if dialErr != nil {
			return nil, dialErr
		}
		return cliFakeDB{mu: &sync.Mutex{}, execs: execs}, nil
	}
	return execs
}

const testDSN = "postgres://u:S3CRET@h:5432/db"

func TestPgTemplateUsage(t *testing.T) {
	execs := useFakeDial(t, nil)
	sectorsDir(t)
	cases := [][]string{
		{"garage", "pg-template", "clone", "--name", "a"},
		{"garage", "pg-template", "clone", "--template", "t", "--name", "a", "--count", "2"},
		{"garage", "pg-template", "clone", "--template", "t", "--count", "0"},
		{"garage", "pg-template", "clone", "--template", "t", "--count", "257"},
		{"garage", "pg-template", "clone", "--template", "t", "--name", "a", "--strategy", "fast"},
		{"garage", "pg-template", "clone", "--template", "t", "--name", `a"b`},
		{"garage", "pg-template", "clone", "--template", "t;x", "--name", "a"},
		{"garage", "pg-template", "clone", "--template", "t"},
		{"garage", "pg-template", "clone", "--template", "t", "--name", "a", "--format", "xml"},
		{"garage", "pg-template", "create", "--template", "t"},
		{"garage", "pg-template", "create", "--template", "t", "--migrate", "x", "--source", "y"},
		{"garage", "pg-template", "create", "--template", "t", "--migrate", "x", "--fingerprint-files", "/no/such/file"},
		{"garage", "pg-template", "drop", "--template", "T"},
	}
	for _, args := range cases {
		err, _, _ := runPit(t, append(args, "--dsn", testDSN)...)
		if err == nil || ExitCode(err) != 2 {
			t.Errorf("%v: err %v code %d", args, err, ExitCode(err))
		}
	}
	if len(*execs) != 0 {
		t.Errorf("SQL ran: %q", *execs)
	}
}

func TestCloneFormats(t *testing.T) {
	useFakeDial(t, nil)
	sectorsDir(t)
	base := []string{"garage", "pg-template", "clone", "--template", "t", "--dsn", testDSN}
	err, out, _ := runPit(t, append(base, "--name", "c1")...)
	if err != nil || out != "postgres://u:S3CRET@h:5432/c1\n" {
		t.Errorf("url: %v %q", err, out)
	}
	err, out, _ = runPit(t, append(base, "--name", "c1", "--format", "env")...)
	if err != nil || out != "PIT_PG_TEMPLATE=t\nDATABASE_URL=postgres://u:S3CRET@h:5432/c1\n" {
		t.Errorf("env: %v %q", err, out)
	}
	err, out, _ = runPit(t, append(base, "--count", "2", "--format", "env")...)
	if err != nil || !strings.Contains(out, "DATABASE_URL_2=postgres://u:S3CRET@h:5432/t_2\n") {
		t.Errorf("env count: %v %q", err, out)
	}
	err, out, _ = runPit(t, append(base, "--count", "2", "--format", "json")...)
	var v struct {
		Template, Strategy string
		Databases          []struct{ Name, URL string }
	}
	if err != nil || json.Unmarshal([]byte(out), &v) != nil || v.Template != "t" || v.Strategy != "wal_log" || len(v.Databases) != 2 || v.Databases[0].Name != "t_1" {
		t.Errorf("json: %v %q %+v", err, out, v)
	}
}

func TestCloneCountNames(t *testing.T) {
	execs := useFakeDial(t, nil)
	sectorsDir(t)
	err, out, _ := runPit(t, "garage", "pg-template", "clone", "--template", "app", "--count", "3", "--dsn", testDSN)
	if err != nil || strings.Count(out, "\n") != 3 {
		t.Fatalf("%v %q", err, out)
	}
	n := 0
	for _, s := range *execs {
		if strings.HasPrefix(s, "CREATE DATABASE") {
			n++
		}
	}
	if n != 3 || !strings.Contains(strings.Join(*execs, "\n"), `CREATE DATABASE "app_3" TEMPLATE "app"`) {
		t.Errorf("%q", *execs)
	}
}

func TestFingerprintStable(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.sql"), []byte("create table a();"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.sql"), []byte("create table b();"), 0o644)
	g := filepath.Join(dir, "*.sql")
	f1, err := fingerprint([]string{g})
	f2, _ := fingerprint([]string{g})
	if err != nil || f1 == "" || f1 != f2 {
		t.Fatalf("%q %q %v", f1, f2, err)
	}
	os.WriteFile(filepath.Join(dir, "b.sql"), []byte("create table c();"), 0o644)
	f3, _ := fingerprint([]string{g})
	if f3 == f1 {
		t.Error("a changed byte must change the value")
	}
	if f0, _ := fingerprint(nil); f0 != "" {
		t.Error("no flag: empty value")
	}
	if fd, err := fingerprint([]string{dir}); err != nil || fd == "" {
		t.Errorf("directory: %q %v", fd, err)
	}
}

func TestNoPasswordRecorded(t *testing.T) {
	dir := sectorsDir(t)
	useFakeDial(t, fmt.Errorf("failed to connect to %s: connection refused", testDSN))
	err, out, errOut := runPit(t, "garage", "pg-template", "clone", "--template", "t", "--name", "c1", "--dsn", testDSN)
	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("err %v code %d", err, ExitCode(err))
	}
	data, rerr := os.ReadFile(filepath.Join(dir, "results.otlp.jsonl"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, text := range []string{string(data), out, errOut, err.Error()} {
		if strings.Contains(text, "S3CRET") {
			t.Errorf("secret found in %q", text)
		}
	}
}

func TestSpanRecorded(t *testing.T) {
	dir := sectorsDir(t)
	useFakeDial(t, nil)
	if err, _, _ := runPit(t, "garage", "pg-template", "clone", "--template", "t", "--count", "3", "--dsn", testDSN); err != nil {
		t.Fatal(err)
	}
	spans := spansOf(t, dir)
	if len(spans) != 1 || spans[0].Name != "pit garage pg-template clone" {
		t.Fatalf("%+v", spans)
	}
	var got int64 = -1
	for _, a := range spans[0].Attributes {
		if a.Key == "pitcrew.garage.pg.database_count" {
			got = a.Value.GetIntValue()
		}
	}
	if got != 3 || spans[0].Status.Code != tracepb.Status_STATUS_CODE_OK {
		t.Errorf("count %d status %v", got, spans[0].Status)
	}
}

func TestFailureExit1(t *testing.T) {
	dir := sectorsDir(t)
	useFakeDial(t, errors.New("refused"))
	err, _, _ := runPit(t, "garage", "pg-template", "drop", "--template", "t", "--dsn", testDSN)
	if ExitCode(err) != 1 {
		t.Errorf("code %d", ExitCode(err))
	}
	spans := spansOf(t, dir)
	if len(spans) != 1 || spans[0].Status.Code != tracepb.Status_STATUS_CODE_ERROR {
		t.Errorf("%+v", spans)
	}
}

func TestGarageStillHasOtherCommands(t *testing.T) {
	err, out, _ := runPit(t, "garage", "list")
	if err != nil || !strings.Contains(out, "postgres") {
		t.Errorf("%v %q", err, out)
	}
	if err, _, _ := runPit(t, "garage", "preset", "postgres", "--format", "services"); err != nil {
		t.Error(err)
	}
}

func TestHelperCommand(t *testing.T) {
	err, out, _ := runPit(t, "garage", "pg-template", "helper", "jest")
	if err != nil || !strings.Contains(out, "PIT_PG_TEMPLATE") {
		t.Errorf("%v", err)
	}
	err, _, _ = runPit(t, "garage", "pg-template", "helper", "rspec")
	if ExitCode(err) != 2 {
		t.Errorf("code %d", ExitCode(err))
	}
}

func TestFingerprintIncludesMigrateCommand(t *testing.T) {
	useFakeDial(t, nil)
	dir := sectorsDir(t)
	files := t.TempDir()
	os.WriteFile(filepath.Join(files, "a.sql"), []byte("x"), 0o644)
	run := func(migrate string) string {
		t.Helper()
		var seen string
		old, oldRun := pgDialer, pgRunCmd
		pgDialer = func(_ context.Context, _, _ string) (pgtemplate.DB, error) {
			return fpDB{&seen}, nil
		}
		pgRunCmd = func(context.Context, string, []string) error { return nil }
		defer func() { pgDialer, pgRunCmd = old, oldRun }()
		if err, _, _ := runPit(t, "garage", "pg-template", "create", "--template", "t", "--migrate", migrate, "--fingerprint-files", filepath.Join(files, "*.sql"), "--dsn", testDSN); err != nil {
			t.Fatal(err)
		}
		return seen
	}
	a, b := run("one"), run("two")
	if a == "" || a == b {
		t.Errorf("%q %q", a, b)
	}
	_ = dir
}

// fpDB records the comment that create sets on the template.
type fpDB struct{ seen *string }

func (f fpDB) Exec(_ context.Context, sql string, _ ...any) error {
	if strings.HasPrefix(sql, "COMMENT ON DATABASE") && strings.Contains(sql, "pit-template:") {
		*f.seen = sql
	}
	return nil
}
func (f fpDB) QueryStrings(_ context.Context, sql string, _ ...any) ([]string, error) {
	if sql == "SHOW server_version_num" {
		return []string{"170002"}, nil
	}
	return nil, nil
}
func (f fpDB) Close(context.Context) error { return nil }
