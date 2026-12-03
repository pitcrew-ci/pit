// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type sqlErr struct{ state string }

func (e sqlErr) Error() string    { return "sql error " + e.state }
func (e sqlErr) SQLState() string { return e.state }

// fakeDB records the Exec text and answers the catalog queries from a map.
type fakeDB struct {
	mu       sync.Mutex
	execs    []string
	queries  []string
	version  string
	dataDir  string
	fsync    string
	comments map[string]string // database name -> comment; a key means: the database exists
	fail     map[string][]error
	closed   bool
}

func newFake(version string) *fakeDB {
	return &fakeDB{version: version, fsync: "on", dataDir: "/data", comments: map[string]string{}, fail: map[string][]error{}}
}

func (f *fakeDB) failNext(prefix string, errs ...error) {
	f.fail[prefix] = append(f.fail[prefix], errs...)
}

func (f *fakeDB) Exec(_ context.Context, sql string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execs = append(f.execs, sql)
	for p, q := range f.fail {
		if strings.HasPrefix(sql, p) && len(q) > 0 {
			f.fail[p] = q[1:]
			if q[0] != nil {
				return q[0]
			}
			return nil
		}
	}
	var n string
	switch {
	case strings.HasPrefix(sql, "CREATE DATABASE "):
		fmt.Sscanf(sql[len("CREATE DATABASE "):], "%q", &n)
		f.comments[n] = ""
	case strings.HasPrefix(sql, "DROP DATABASE "):
		fmt.Sscanf(sql[len("DROP DATABASE "):], "%q", &n)
		delete(f.comments, n)
	case strings.HasPrefix(sql, "COMMENT ON DATABASE "):
		fmt.Sscanf(sql[len("COMMENT ON DATABASE "):], "%q", &n)
		f.comments[n] = sql[strings.Index(sql, "IS '")+4 : len(sql)-1]
	}
	return nil
}

func (f *fakeDB) QueryStrings(_ context.Context, sql string, args ...any) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, sql)
	switch {
	case sql == "SHOW server_version_num":
		return []string{f.version}, nil
	case strings.HasPrefix(sql, "SELECT 1 FROM (SELECT pg_advisory_lock"):
		return []string{"1"}, nil
	case sql == "SHOW fsync":
		return []string{f.fsync}, nil
	case sql == "SHOW data_directory":
		return []string{f.dataDir}, nil
	case sql == commentQuery:
		if c, ok := f.comments[args[0].(string)]; ok {
			return []string{c}, nil
		}
		return nil, nil
	case sql == clonesQuery:
		var out []string
		for n, c := range f.comments {
			if c == args[0].(string) {
				out = append(out, n)
			}
		}
		sort.Strings(out)
		return out, nil
	}
	return nil, fmt.Errorf("fake: unexpected query %q", sql)
}

func (f *fakeDB) Close(context.Context) error { f.closed = true; return nil }

func (f *fakeDB) ops() (Ops, *[]time.Duration) {
	var sleeps []time.Duration
	return Ops{
		Dial:    func(context.Context, string, string) (DB, error) { return f, nil },
		RunCmd:  func(context.Context, string, []string) error { return nil },
		Reflink: func(string) string { return "no" },
		Sleep:   func(d time.Duration) { sleeps = append(sleeps, d) },
	}, &sleeps
}

func count(list []string, prefix string) int {
	n := 0
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// lockConn is one connection to a shared fake server. It holds a real lock
// for the advisory lock query, so two connections exclude each other.
type lockConn struct {
	f    *fakeDB
	adv  *sync.Mutex
	held bool
}

func (c *lockConn) Exec(ctx context.Context, sql string, args ...any) error {
	return c.f.Exec(ctx, sql, args...)
}

func (c *lockConn) QueryStrings(ctx context.Context, sql string, args ...any) ([]string, error) {
	if strings.HasPrefix(sql, "SELECT 1 FROM (SELECT pg_advisory_lock") && !c.held {
		c.adv.Lock()
		c.held = true
	}
	return c.f.QueryStrings(ctx, sql, args...)
}

func (c *lockConn) Close(context.Context) error {
	if c.held {
		c.held = false
		c.adv.Unlock()
	}
	return nil
}
