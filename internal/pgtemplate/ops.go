// SPDX-License-Identifier: Apache-2.0

package pgtemplate

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Options are the settings that all operations share.
type Options struct {
	DSN           string
	MaintenanceDB string // default postgres
	Template      string
	Strategy      string // auto, clone, file_copy, wal_log, legacy
	ReflinkHint   string // auto, yes, no
	Version       string // pit version
}

// Ops runs the operations. The fields make tests possible.
type Ops struct {
	Dial   Dialer
	RunCmd func(ctx context.Context, shellLine string, env []string) error
	// Reflink checks the file system of the data directory.
	Reflink func(string) string
	Sleep   func(time.Duration)
}

// Outcome describes what an operation did.
type Outcome struct {
	Operation, Strategy, Reflink string
	VersionNum                   int
	Databases                    []string
	Skipped                      bool
	Fallback                     string
	Reason                       string // why pit chose the strategy
	Start, End                   time.Time
}

// CreateInput is the input of Create.
type CreateInput struct {
	Source, Migrate, Fingerprint string
	Force                        bool
}

// CloneInput is the input of Clone.
type CloneInput struct {
	Names    []string
	IfExists string // error, reuse, replace
}

const (
	templateMark = "pit-template:"
	cloneMark    = "pit-clone:"

	commentQuery = `SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1`
	lockQuery    = `SELECT 1 FROM (SELECT pg_advisory_lock(hashtext($1))) l`
	buildingMark = "pit-building:"
	clonesQuery  = `SELECT datname FROM pg_database WHERE shobj_description(oid, 'pg_database') = $1 ORDER BY datname`

	maxInUseTries = 5
	inUseWait     = 200 * time.Millisecond
)

var fingerprintRE = regexp.MustCompile(`^[0-9a-f]*$`)

func (o Ops) sleep(d time.Duration) {
	if o.Sleep != nil {
		o.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (o Ops) checkOptions(opt *Options) error {
	if err := ValidName(opt.Template); err != nil {
		return err
	}
	if opt.MaintenanceDB == "" {
		opt.MaintenanceDB = "postgres"
	}
	return ValidName(opt.MaintenanceDB)
}

// session is an open connection with the facts about the server.
type session struct {
	db       DB
	version  int
	reflink  string
	strategy string
	fsync    string
}

func (o Ops) open(ctx context.Context, opt Options, out *Outcome) (*session, error) {
	db, err := o.Dial(ctx, opt.DSN, opt.MaintenanceDB)
	if err != nil {
		return nil, err
	}
	s := &session{db: db}
	// One session lock for each template name on this database. It stays until
	// the connection closes. It serializes create, clone and drop of one
	// template, so a clone never reads a template that is half made.
	if _, err = db.QueryStrings(ctx, lockQuery, templateMark+opt.Template); err != nil {
		_ = db.Close(ctx)
		return nil, err
	}
	vs, err := db.QueryStrings(ctx, "SHOW server_version_num")
	if err != nil || len(vs) != 1 {
		_ = db.Close(ctx)
		if err == nil {
			err = fmt.Errorf("server_version_num: no value")
		}
		return nil, err
	}
	if _, err := fmt.Sscanf(vs[0], "%d", &s.version); err != nil {
		_ = db.Close(ctx)
		return nil, fmt.Errorf("server_version_num: %q", vs[0])
	}
	out.VersionNum = s.version
	s.reflink = "unknown"
	switch opt.ReflinkHint {
	case "yes", "no":
		s.reflink = opt.ReflinkHint
	default:
		if ci, perr := parseConn(opt.DSN); perr == nil && localHost(ci.Host) && o.Reflink != nil {
			if dd, derr := db.QueryStrings(ctx, "SHOW data_directory"); derr == nil && len(dd) == 1 && dd[0] != "" {
				s.reflink = o.Reflink(dd[0])
			}
		}
	}
	out.Reflink = s.reflink
	if fs, ferr := db.QueryStrings(ctx, "SHOW fsync"); ferr == nil && len(fs) == 1 {
		s.fsync = fs[0]
	}
	var reason string
	s.strategy, reason, err = Pick(opt.Strategy, s.version, s.fsync)
	if err != nil {
		_ = db.Close(ctx)
		return nil, err
	}
	out.Strategy = s.strategy
	out.Reason = reason
	return s, nil
}

func (s *session) comment(ctx context.Context, name string) (string, bool, error) {
	rows, err := s.db.QueryStrings(ctx, commentQuery, name)
	if err != nil {
		return "", false, err
	}
	if len(rows) == 0 {
		return "", false, nil
	}
	return rows[0], true, nil
}

func (s *session) exec(ctx context.Context, sql string) error { return s.db.Exec(ctx, sql) }

// copyDB copies template to name. It retries when the template is in use. It
// falls back to the legacy statement one time when the server refuses the
// strategy.
func (o Ops) copyDB(ctx context.Context, s *session, name, template string, out *Outcome) error {
	strategy := s.strategy
	fellBack := false
	for try := 0; ; try++ {
		var err error
		for _, q := range CreateSQL(name, template, strategy) {
			if err = s.exec(ctx, q); err != nil {
				break
			}
		}
		if err == nil {
			return nil
		}
		switch sqlState(err) {
		case "55006":
			if try+1 >= maxInUseTries {
				return err
			}
			o.sleep(inUseWait)
		case "42601", "22023", "0A000":
			if fellBack || strategy == StrategyLegacy {
				return err
			}
			fellBack = true
			out.Fallback = strategy
			strategy = StrategyLegacy
		default:
			return err
		}
	}
}

// dropDB drops a database. PostgreSQL 13 and newer: WITH (FORCE) ends open
// sessions, so a leaked connection does not block the drop.
func (s *session) dropDB(ctx context.Context, name string) error {
	q := `DROP DATABASE ` + quote(name)
	if s.version >= 130000 {
		q += " WITH (FORCE)"
	}
	return s.exec(ctx, q)
}

// cleanup drops a database that is not complete. The context can be
// cancelled, so the drop uses a new one. It returns err, joined with the error
// of the drop when the drop fails.
func (s *session) cleanup(ctx context.Context, name string, err error) error {
	if derr := s.dropDB(context.WithoutCancel(ctx), name); derr != nil {
		return errors.Join(err, fmt.Errorf("cleanup failed, the next create replaces the template: %w", derr))
	}
	return err
}

// dropClones drops the databases that carry the clone marker of template.
func (s *session) dropClones(ctx context.Context, template string, out *Outcome) error {
	clones, err := s.db.QueryStrings(ctx, clonesQuery, cloneMark+template)
	if err != nil {
		return err
	}
	for _, n := range clones {
		if err := ValidName(n); err != nil {
			return err
		}
		if err := s.dropDB(ctx, n); err != nil {
			return err
		}
		out.Databases = append(out.Databases, n)
	}
	return nil
}

func quote(n string) string { return `"` + n + `"` }

// Create makes the template database.
func (o Ops) Create(ctx context.Context, opt Options, in CreateInput) (out Outcome, err error) {
	out.Operation = "create"
	out.Start = time.Now()
	defer func() { out.End = time.Now() }()
	if err = o.checkOptions(&opt); err != nil {
		return
	}
	if (in.Source == "") == (in.Migrate == "") {
		err = usagef("use exactly one of --migrate and --source")
		return
	}
	if in.Source != "" {
		if err = ValidName(in.Source); err != nil {
			return
		}
	}
	if !fingerprintRE.MatchString(in.Fingerprint) {
		err = usagef("invalid fingerprint")
		return
	}
	s, err := o.open(ctx, opt, &out)
	if err != nil {
		return
	}
	defer s.db.Close(ctx)
	t := opt.Template
	cm, exists, err := s.comment(ctx, t)
	if err != nil {
		return
	}
	if exists && in.Fingerprint != "" && cm == templateMark+in.Fingerprint {
		out.Skipped = true
		out.Databases = []string{t}
		return
	}
	if exists {
		if !strings.HasPrefix(cm, templateMark) && !strings.HasPrefix(cm, buildingMark) {
			err = fmt.Errorf("database %s exists and is not a pit template", t)
			return
		}
		// The clones of the old template have the old schema: drop them.
		var old Outcome
		if err = s.dropClones(ctx, t, &old); err != nil {
			return
		}
		if err = s.exec(ctx, `ALTER DATABASE `+quote(t)+` IS_TEMPLATE false`); err != nil {
			return
		}
		if err = s.dropDB(ctx, t); err != nil {
			return
		}
	}
	if in.Source != "" {
		if in.Force {
			if err = s.db.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, in.Source); err != nil {
				return
			}
		}
		if err = o.copyDB(ctx, s, t, in.Source, &out); err != nil {
			return
		}
		if err = s.exec(ctx, `COMMENT ON DATABASE `+quote(t)+` IS '`+buildingMark+`'`); err != nil {
			err = s.cleanup(ctx, t, err)
			return
		}
	} else {
		if err = s.exec(ctx, `CREATE DATABASE `+quote(t)); err != nil {
			return
		}
		// Not complete until the migration ends. A later create drops a
		// database with this marker and makes it again.
		if err = s.exec(ctx, `COMMENT ON DATABASE `+quote(t)+` IS '`+buildingMark+`'`); err != nil {
			err = s.cleanup(ctx, t, err)
			return
		}
		env := []string{"PGDATABASE=" + t}
		if ci, perr := parseConn(opt.DSN); perr == nil {
			if strings.HasPrefix(ci.Host, "/") || ci.Host != "" {
				env = append(env, "PGHOST="+ci.Host)
			}
			if ci.Port != "" {
				env = append(env, "PGPORT="+ci.Port)
			}
			if ci.User != "" {
				env = append(env, "PGUSER="+ci.User)
			}
			if ci.Password != "" {
				env = append(env, "PGPASSWORD="+ci.Password)
			}
		}
		if u, uerr := URLFor(opt.DSN, t); uerr == nil {
			env = append(env, "DATABASE_URL="+u)
		}
		if rerr := o.RunCmd(ctx, in.Migrate, env); rerr != nil {
			err = s.cleanup(ctx, t, fmt.Errorf("migration command failed: %w", rerr))
			return
		}
	}
	if err = s.exec(ctx, `ALTER DATABASE `+quote(t)+` IS_TEMPLATE true ALLOW_CONNECTIONS false`); err != nil {
		return
	}
	err = s.exec(ctx, `COMMENT ON DATABASE `+quote(t)+` IS '`+templateMark+in.Fingerprint+`'`)
	out.Databases = []string{t}
	return
}

// Clone makes one clone of the template for each name.
func (o Ops) Clone(ctx context.Context, opt Options, in CloneInput) (out Outcome, err error) {
	out.Operation = "clone"
	out.Start = time.Now()
	defer func() { out.End = time.Now() }()
	if err = o.checkOptions(&opt); err != nil {
		return
	}
	if len(in.Names) == 0 {
		err = usagef("no clone names")
		return
	}
	switch in.IfExists {
	case "":
		in.IfExists = "error"
	case "error", "reuse", "replace":
	default:
		err = usagef("unknown --if-exists value %q: use error, reuse or replace", in.IfExists)
		return
	}
	for _, n := range in.Names {
		if err = ValidName(n); err != nil {
			return
		}
	}
	s, err := o.open(ctx, opt, &out)
	if err != nil {
		return
	}
	defer s.db.Close(ctx)
	for _, n := range in.Names {
		cm, exists, cerr := s.comment(ctx, n)
		if cerr != nil {
			err = cerr
			return
		}
		if exists {
			switch in.IfExists {
			case "error":
				err = fmt.Errorf("database %s already exists", n)
				return
			case "reuse":
				if cm != cloneMark+opt.Template {
					err = fmt.Errorf("database %s exists and is not a clone of %s", n, opt.Template)
					return
				}
				out.Databases = append(out.Databases, n)
				continue
			case "replace":
				if !strings.HasPrefix(cm, cloneMark) {
					err = fmt.Errorf("database %s exists and is not a pit clone", n)
					return
				}
				if err = s.dropDB(ctx, n); err != nil {
					return
				}
			}
		}
		if err = o.copyDB(ctx, s, n, opt.Template, &out); err != nil {
			return
		}
		if err = s.exec(ctx, `COMMENT ON DATABASE `+quote(n)+` IS '`+cloneMark+opt.Template+`'`); err != nil {
			return
		}
		out.Databases = append(out.Databases, n)
	}
	return
}

// Drop drops the clones of the template and, unless clonesOnly, the template.
// It drops only databases that carry a pit marker.
func (o Ops) Drop(ctx context.Context, opt Options, clonesOnly bool) (out Outcome, err error) {
	out.Operation = "drop"
	out.Start = time.Now()
	defer func() { out.End = time.Now() }()
	if err = o.checkOptions(&opt); err != nil {
		return
	}
	s, err := o.open(ctx, opt, &out)
	if err != nil {
		return
	}
	defer s.db.Close(ctx)
	if err = s.dropClones(ctx, opt.Template, &out); err != nil {
		return
	}
	if clonesOnly {
		return
	}
	cm, exists, err := s.comment(ctx, opt.Template)
	if err != nil {
		return
	}
	if exists && (strings.HasPrefix(cm, templateMark) || strings.HasPrefix(cm, buildingMark)) {
		if err = s.exec(ctx, `ALTER DATABASE `+quote(opt.Template)+` IS_TEMPLATE false`); err != nil {
			return
		}
		if err = s.dropDB(ctx, opt.Template); err != nil {
			return
		}
		out.Databases = append(out.Databases, opt.Template)
	}
	return
}
