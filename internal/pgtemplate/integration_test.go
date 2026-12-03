// SPDX-License-Identifier: Apache-2.0

package pgtemplate_test

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pitcrew-ci/pit/internal/pgtemplate"
)

// These tests need a PostgreSQL server. Set PIT_PG_TEST_DSN, for example
// postgres://postgres:pit@127.0.0.1:55432/postgres. They are skipped otherwise.

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("PIT_PG_TEST_DSN")
	if dsn == "" {
		t.Skip("PIT_PG_TEST_DSN is not set")
	}
	return dsn
}

func realOps(migrate func(ctx context.Context, line string, env []string) error) pgtemplate.Ops {
	return pgtemplate.Ops{Dial: pgtemplate.PgxDialer, RunCmd: migrate, Reflink: pgtemplate.Reflink}
}

func envValue(env []string, key string) string {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, key+"="); ok {
			return v
		}
	}
	return ""
}

// ddl returns the statements of a migration with n tables.
func ddl(n, rows int) []string {
	var q []string
	for i := 1; i <= n; i++ {
		q = append(q, fmt.Sprintf(`CREATE TABLE t%d (id bigserial PRIMARY KEY, name text NOT NULL, note text, created timestamptz DEFAULT now())`, i))
		q = append(q, fmt.Sprintf(`CREATE INDEX t%d_name ON t%d (name)`, i, i))
		if rows > 0 {
			q = append(q, fmt.Sprintf(`INSERT INTO t%d (name, note) SELECT 'n' || g, repeat('x', 40) FROM generate_series(1, %d) g`, i, rows))
		}
	}
	return q
}

// migrateWith returns a RunCmd that applies statements through pgx. It reads
// the connection from DATABASE_URL, as a real migration tool does.
func migrateWith(statements []string) func(context.Context, string, []string) error {
	return func(ctx context.Context, _ string, env []string) error {
		conn, err := pgx.Connect(ctx, envValue(env, "DATABASE_URL"))
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		for _, s := range statements {
			if _, err := conn.Exec(ctx, s, pgx.QueryExecModeSimpleProtocol); err != nil {
				return err
			}
		}
		return nil
	}
}

func markerCount(t *testing.T, dsn string) int {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var n int
	err = conn.QueryRow(context.Background(), `SELECT count(*) FROM pg_database WHERE shobj_description(oid, 'pg_database') LIKE 'pit-%'`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIntegrationPG(t *testing.T) {
	dsn := testDSN(t)
	ctx := context.Background()
	o := realOps(migrateWith([]string{`CREATE TABLE t(i int)`, `INSERT INTO t VALUES (7)`}))
	opt := pgtemplate.Options{DSN: dsn, Template: "pit_it_tpl", Strategy: "auto", ReflinkHint: "auto"}
	t.Cleanup(func() { _, _ = o.Drop(ctx, opt, false) })
	_, _ = o.Drop(ctx, opt, false)

	out, err := o.Create(ctx, opt, pgtemplate.CreateInput{Migrate: "migrate", Fingerprint: "ab"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("create: version %d strategy %s (%s) reflink %s", out.VersionNum, out.Strategy, out.Reason, out.Reflink)
	want := "wal_log"
	if c, cerr := pgx.Connect(ctx, dsn); cerr == nil {
		var fsync string
		_ = c.QueryRow(ctx, `SHOW fsync`).Scan(&fsync)
		c.Close(ctx)
		if fsync == "off" {
			want = "file_copy"
		}
	}
	if out.VersionNum < 150000 {
		want = "legacy"
	}
	if out.Strategy != want {
		t.Errorf("strategy %s, want %s", out.Strategy, want)
	}
	again, err := o.Create(ctx, opt, pgtemplate.CreateInput{Migrate: "migrate", Fingerprint: "ab"})
	if err != nil || !again.Skipped {
		t.Errorf("same fingerprint must skip: %v %+v", err, again)
	}
	cl, err := o.Clone(ctx, opt, pgtemplate.CloneInput{Names: []string{"pit_it_tpl_1", "pit_it_tpl_2", "pit_it_tpl_3"}})
	if err != nil || len(cl.Databases) != 3 || cl.Fallback != "" {
		t.Fatalf("clone: %v %+v", err, cl)
	}
	u, err := pgtemplate.URLFor(dsn, "pit_it_tpl_2")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	err = conn.QueryRow(ctx, `SELECT i FROM t`).Scan(&got)
	conn.Close(ctx)
	if err != nil || got != 7 {
		t.Errorf("clone 2: %d %v", got, err)
	}
	if n := markerCount(t, dsn); n != 4 {
		t.Errorf("marked databases: %d, want 4", n)
	}
	if _, err := o.Drop(ctx, opt, false); err != nil {
		t.Fatal(err)
	}
	if n := markerCount(t, dsn); n != 0 {
		t.Errorf("marked databases after drop: %d", n)
	}
}

func pct(d []time.Duration, p float64) time.Duration {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	idx := int(float64(len(s)-1)*p + 0.5)
	return s[idx]
}

// TestMeasurePG measures the time of 30 clones for each strategy and the time
// of 30 migrations. It runs only when PIT_PG_MEASURE=1.
// PIT_PG_MEASURE_ROWS sets the rows in each of the 50 tables (default 0).
// PIT_PG_REFLINK (yes or no) is the reflink hint: pit cannot see inside a container.
func TestMeasurePG(t *testing.T) {
	dsn := testDSN(t)
	if os.Getenv("PIT_PG_MEASURE") != "1" {
		t.Skip("PIT_PG_MEASURE is not 1")
	}
	rows, _ := strconv.Atoi(os.Getenv("PIT_PG_MEASURE_ROWS"))
	hint := os.Getenv("PIT_PG_REFLINK")
	if hint == "" {
		hint = "auto"
	}
	const runs = 30
	ctx := context.Background()
	statements := ddl(50, rows)
	o := realOps(migrateWith(statements))
	opt := pgtemplate.Options{DSN: dsn, Template: "pit_m_tpl", Strategy: "auto", ReflinkHint: hint}
	t.Cleanup(func() { _, _ = o.Drop(ctx, opt, false) })
	_, _ = o.Drop(ctx, opt, false)
	out, err := o.Create(ctx, opt, pgtemplate.CreateInput{Migrate: "migrate"})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	var size string
	_ = conn.QueryRow(ctx, `SELECT pg_size_pretty(pg_database_size('pit_m_tpl'))`).Scan(&size)
	conn.Close(ctx)
	t.Logf("MEASURE server_version_num=%d tables=50 rows_per_table=%d template_size=%s reflink_hint=%s runs=%d", out.VersionNum, rows, size, hint, runs)

	strategies := []string{"legacy", "wal_log", "file_copy", "clone"}
	for _, s := range strategies {
		so := opt
		so.Strategy = s
		if _, _, err := pgtemplate.Pick(s, out.VersionNum, "off"); err != nil {
			t.Logf("MEASURE strategy=%s not available: %v", s, err)
			continue
		}
		var d []time.Duration
		fallback := ""
		for i := 0; i < runs; i++ {
			name := fmt.Sprintf("pit_m_c%d", i)
			start := time.Now()
			cl, err := o.Clone(ctx, so, pgtemplate.CloneInput{Names: []string{name}, IfExists: "replace"})
			if err != nil {
				t.Fatalf("%s: %v", s, err)
			}
			d = append(d, time.Since(start))
			fallback = cl.Fallback
		}
		if _, err := o.Drop(ctx, opt, true); err != nil {
			t.Fatal(err)
		}
		t.Logf("MEASURE strategy=%s clone_p50=%.1f ms clone_p95=%.1f ms fallback=%q", s, ms(pct(d, .5)), ms(pct(d, .95)), fallback)
	}

	// Baseline: a new database and the migration, 30 times.
	var d []time.Duration
	for i := 0; i < runs; i++ {
		name := fmt.Sprintf("pit_m_mig%d", i)
		start := time.Now()
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Exec(ctx, `CREATE DATABASE "`+name+`"`, pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatal(err)
		}
		u, _ := pgtemplate.URLFor(dsn, name)
		if err := migrateWith(statements)(ctx, "", []string{"DATABASE_URL=" + u}); err != nil {
			t.Fatal(err)
		}
		d = append(d, time.Since(start))
		if _, err := c.Exec(ctx, `DROP DATABASE "`+name+`"`, pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatal(err)
		}
		c.Close(ctx)
	}
	t.Logf("MEASURE migrate_p50=%.1f ms migrate_p95=%.1f ms", ms(pct(d, .5)), ms(pct(d, .95)))
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
