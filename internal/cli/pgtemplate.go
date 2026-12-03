// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/pgtemplate"
	"github.com/spf13/cobra"
)

// pgDialer and pgRunCmd are variables so that tests can replace them.
var (
	pgDialer pgtemplate.Dialer = pgtemplate.PgxDialer
	pgRunCmd                   = runShellLine
)

func runShellLine(ctx context.Context, line string, env []string) error {
	var c *exec.Cmd
	if runtime.GOOS == "windows" {
		c = exec.CommandContext(ctx, "cmd", "/C", line)
	} else {
		c = exec.CommandContext(ctx, "sh", "-c", line)
	}
	c.Env = append(os.Environ(), env...)
	c.Stdout = os.Stderr // stdout of pit is for the result only
	c.Stderr = os.Stderr
	return c.Run()
}

type pgFlags struct {
	dsn, maintenanceDB, template, strategy, reflink string
}

func (f *pgFlags) resolveDSN() string {
	if f.dsn != "" {
		return f.dsn
	}
	return os.Getenv("DATABASE_URL")
}

func (f *pgFlags) check() error {
	if f.template == "" {
		return usageErr(errors.New("--template is required"))
	}
	if err := pgtemplate.ValidName(f.template); err != nil {
		return usageErr(err)
	}
	if err := pgtemplate.ValidName(f.maintenanceDB); err != nil {
		return usageErr(err)
	}
	switch f.strategy {
	case "auto", "clone", "file_copy", "wal_log", "legacy":
	default:
		return usageErr(fmt.Errorf("unknown --strategy %q: use auto, clone, file_copy, wal_log or legacy", f.strategy))
	}
	switch f.reflink {
	case "auto", "yes", "no":
	default:
		return usageErr(fmt.Errorf("unknown --reflink %q: use auto, yes or no", f.reflink))
	}
	return nil
}

func (f *pgFlags) options(version string) pgtemplate.Options {
	return pgtemplate.Options{DSN: f.resolveDSN(), MaintenanceDB: f.maintenanceDB, Template: f.template, Strategy: f.strategy, ReflinkHint: f.reflink, Version: version}
}

func newPgOps() pgtemplate.Ops {
	return pgtemplate.Ops{Dial: pgDialer, RunCmd: pgRunCmd, Reflink: pgtemplate.Reflink}
}

// finish records the outcome, prints the summary line and converts the error.
// The text of the error holds no connection secret.
func pgFinish(cmd *cobra.Command, version, dsn string, out pgtemplate.Outcome, err error) error {
	if err != nil {
		var ue *pgtemplate.UsageError
		if errors.As(err, &ue) {
			return usageErr(err)
		}
		err = pgtemplate.Redact(dsn, err)
		err = errors.New(ci.Scrub(err.Error(), os.Getenv))
	}
	if rerr := pgtemplate.Record(ci.Detect(os.Getenv), version, out, err); rerr != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "pit garage pg-template: results file: "+rerr.Error())
	}
	if out.Fallback != "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "pit garage pg-template: warning: the server refused strategy %s; used the legacy statement\n", out.Fallback)
	}
	if err != nil {
		return err
	}
	secs := out.End.Sub(out.Start).Seconds()
	n := len(out.Databases)
	noun := "databases"
	if n == 1 {
		noun = "database"
	}
	if out.Skipped {
		fmt.Fprintf(cmd.ErrOrStderr(), "pit garage pg-template: %s skipped, the template is current, %.2f s\n", out.Operation, secs)
		return nil
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "pit garage pg-template: %s %d %s, strategy %s (%s), %.2f s\n", out.Operation, n, noun, out.Strategy, out.Reason, secs)
	return nil
}

// fingerprint hashes the sorted paths and the contents of the files that the
// patterns match. A directory adds all files below it. No pattern gives an
// empty value, so the template is always made again.
func fingerprint(patterns []string) (string, error) {
	if len(patterns) == 0 {
		return "", nil
	}
	set := map[string]bool{}
	for _, p := range patterns {
		matches, err := filepath.Glob(p)
		if err != nil {
			return "", fmt.Errorf("bad pattern %q: %w", p, err)
		}
		if len(matches) == 0 {
			return "", fmt.Errorf("pattern %q matches no file", p)
		}
		for _, m := range matches {
			err := filepath.WalkDir(m, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.IsDir() {
					set[filepath.ToSlash(path)] = true
				}
				return nil
			})
			if err != nil {
				return "", err
			}
		}
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%d:%s\n", len(p), p)
		st, _ := f.Stat()
		fmt.Fprintf(h, "%d\n", st.Size())
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func newPgTemplateCmd(version string) *cobra.Command {
	f := &pgFlags{}
	root := &cobra.Command{
		Use:   "pg-template",
		Short: "Make a migrated PostgreSQL template database and fast clones of it.",
		Long: "Make one migrated PostgreSQL template database, and clone it for each test file or test worker.\n" +
			"For CI only. The url and env outputs hold the password: keep them out of the job log.\n" +
			"The connection comes from --dsn, then DATABASE_URL, then the libpq variables.\n" +
			"The exit code is 0 on success, 1 for a connection, SQL or migration failure, and 2 for a usage error.\n" +
			"A usage error that depends on the server version (for example --strategy clone on PostgreSQL 17) comes after the connection, and pit writes no span for it.\n" +
			"One advisory lock for each template name, in the maintenance database, serializes create, clone and drop of one template.",
	}
	p := root.PersistentFlags()
	p.StringVar(&f.dsn, "dsn", "", "connection URL (default: DATABASE_URL, then the libpq variables)")
	p.StringVar(&f.maintenanceDB, "maintenance-db", "postgres", "database for the connection that runs CREATE DATABASE")
	p.StringVar(&f.template, "template", "", "name of the template database")
	p.StringVar(&f.strategy, "strategy", "auto", "auto, clone, file_copy, wal_log or legacy (auto: file_copy when fsync is off, else wal_log; legacy before PostgreSQL 15)")
	p.StringVar(&f.reflink, "reflink", "auto", "auto, yes or no: whether the data directory is on a reflink file system (only recorded)")

	// create
	var migrate, source string
	var globs []string
	var force bool
	create := &cobra.Command{
		Use:   "create",
		Short: "Make the template database.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := f.check(); err != nil {
				return err
			}
			if (migrate == "") == (source == "") {
				return usageErr(errors.New("use exactly one of --migrate and --source"))
			}
			fp, err := fingerprint(globs)
			if err != nil {
				return usageErr(err)
			}
			if fp != "" {
				// A changed migrate command or source gives a new template.
				sum := sha256.Sum256([]byte(fp + "\nmigrate:" + migrate + "\nsource:" + source))
				fp = hex.EncodeToString(sum[:])
			}
			out, err := newPgOps().Create(cmd.Context(), f.options(version), pgtemplate.CreateInput{Source: source, Migrate: migrate, Fingerprint: fp, Force: force})
			return pgFinish(cmd, version, f.resolveDSN(), out, err)
		},
	}
	create.Flags().StringVar(&migrate, "migrate", "", "shell command that migrates the empty template (it gets PGDATABASE and DATABASE_URL)")
	create.Flags().StringVar(&source, "source", "", "copy this database to make the template")
	create.Flags().StringArrayVar(&globs, "fingerprint-files", nil, "file, directory or glob for the fingerprint (repeatable); without it the template is always made again")
	create.Flags().BoolVar(&force, "force", false, "with --source: end the sessions of the source database first")

	// clone
	var name, key, ifExists, format string
	var count int
	clone := &cobra.Command{
		Use:   "clone",
		Short: "Clone the template database.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := f.check(); err != nil {
				return err
			}
			given := 0
			for _, c := range []string{"name", "key", "count"} {
				if cmd.Flags().Changed(c) {
					given++
				}
			}
			if given != 1 {
				return usageErr(errors.New("use exactly one of --name, --key and --count"))
			}
			var names []string
			switch {
			case cmd.Flags().Changed("count"):
				if count < 1 || count > 256 {
					return usageErr(errors.New("--count must be from 1 to 256"))
				}
				for i := 1; i <= count; i++ {
					names = append(names, f.template+"_"+strconv.Itoa(i))
				}
			case cmd.Flags().Changed("key"):
				names = []string{pgtemplate.CloneName(f.template, key)}
			default:
				names = []string{name}
			}
			for _, n := range names {
				if err := pgtemplate.ValidName(n); err != nil {
					return usageErr(err)
				}
			}
			switch ifExists {
			case "error", "reuse", "replace":
			default:
				return usageErr(fmt.Errorf("unknown --if-exists %q: use error, reuse or replace", ifExists))
			}
			switch format {
			case "url", "env", "json":
			default:
				return usageErr(fmt.Errorf("unknown --format %q: use url, env or json", format))
			}
			dsn := f.resolveDSN()
			out, err := newPgOps().Clone(cmd.Context(), f.options(version), pgtemplate.CloneInput{Names: names, IfExists: ifExists})
			if err == nil {
				var clones []pgtemplate.Clone
				for _, n := range out.Databases {
					u, uerr := pgtemplate.URLFor(dsn, n)
					if uerr != nil {
						err = uerr
						break
					}
					clones = append(clones, pgtemplate.Clone{Name: n, URL: u})
				}
				if err == nil {
					var text string
					text, err = pgtemplate.FormatClones(format, f.template, out.Strategy, clones, cmd.Flags().Changed("count"))
					if err == nil {
						fmt.Fprint(cmd.OutOrStdout(), text)
					}
				}
			}
			return pgFinish(cmd, version, dsn, out, err)
		},
	}
	clone.Flags().StringVar(&name, "name", "", "name of the clone")
	clone.Flags().StringVar(&key, "key", "", "make the name of the clone from this text, for example a test file path")
	clone.Flags().IntVar(&count, "count", 0, "make <template>_1 to <template>_N (1 to 256), for worker pools")
	clone.Flags().StringVar(&ifExists, "if-exists", "error", "error, reuse or replace")
	clone.Flags().StringVar(&format, "format", "url", "url, env or json")

	// drop
	var clonesOnly bool
	drop := &cobra.Command{
		Use:   "drop",
		Short: "Drop the clones and the template database.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := f.check(); err != nil {
				return err
			}
			out, err := newPgOps().Drop(cmd.Context(), f.options(version), clonesOnly)
			return pgFinish(cmd, version, f.resolveDSN(), out, err)
		},
	}
	drop.Flags().BoolVar(&clonesOnly, "clones-only", false, "keep the template database")

	helper := &cobra.Command{
		Use:   "helper NAME",
		Short: "Print a helper file for a test framework (" + strings.Join(pgtemplate.HelperNames(), ", ") + ").",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := pgtemplate.Helper(args[0])
			if err != nil {
				return usageErr(err)
			}
			fmt.Fprint(cmd.OutOrStdout(), s)
			return nil
		},
	}

	root.AddCommand(create, clone, drop, helper)
	return root
}
