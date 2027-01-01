// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Runner runs one docker command. It returns the standard output.
// On a failure the error holds the standard error text.
type Runner interface {
	Docker(ctx context.Context, args ...string) (string, error)
}

// OSRunner runs the docker program of the host.
type OSRunner struct{}

// Docker runs docker with the arguments.
func (OSRunner) Docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrNoDocker
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("docker %s: %s", args[0], msg)
	}
	return out.String(), nil
}

// Logs returns the last 20 log lines of a container, from both streams.
func (OSRunner) Logs(ctx context.Context, id string) string {
	out, _ := exec.CommandContext(ctx, "docker", "logs", "--tail", "20", id).CombinedOutput()
	return string(out)
}

// ApplyOptions are the settings of one apply run.
type ApplyOptions struct {
	Container string        // name or ID; empty means find by label or image
	Restart   bool          // restart the container when a setting needs it
	DBUser    string        // PostgreSQL user; default postgres
	Wait      time.Duration // how long to wait for the server after a restart
	Sleep     func(time.Duration)
}

// Result is the outcome of one setting.
type Result struct {
	Setting, Result, Reason string
}

const (
	Applied = "applied"
	Skipped = "skipped"
	Failed  = "failed"
)

type pgSetting struct {
	name, value string
}

var pgSettings = []pgSetting{
	{"fsync", "off"},
	{"synchronous_commit", "off"},
	{"full_page_writes", "off"},
	{"wal_level", "minimal"},
	{"max_wal_senders", "0"},
	{"max_wal_size", "512MB"},
	{"checkpoint_timeout", "30min"},
}

// ErrNoDocker means that the docker program is not in PATH.
var ErrNoDocker = errors.New("docker not found in PATH")

// ValidContainer rejects an empty name and a name that starts with a dash.
// Docker would read such a name as a flag.
func ValidContainer(c string) error {
	if c == "" {
		return fmt.Errorf("%w: --container is empty", ErrContainer)
	}
	if strings.HasPrefix(c, "-") {
		return fmt.Errorf("%w: container %q starts with a dash", ErrContainer, c)
	}
	return nil
}

// ErrContainer means that no container, or more than one, matches. The
// caller must pass a container name.
var ErrContainer = errors.New("container not found")

// FindContainer finds the running container of a preset. It looks for the
// label that the services format sets. It then looks for the image name.
func FindContainer(ctx context.Context, r Runner, p Preset) (string, error) {
	out, err := r.Docker(ctx, "ps", "--filter", "label="+LabelKey+"="+p.Name, "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	ids := fields(out)
	if len(ids) == 0 {
		out, err = r.Docker(ctx, "ps", "--format", "{{.ID}} {{.Image}}")
		if err != nil {
			return "", err
		}
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) == 2 && imageRepo(f[1]) == p.Image {
				ids = append(ids, f[0])
			}
		}
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("%w: no running container for %s: use --container", ErrContainer, p.Name)
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("%w: %d running containers match %s (%s): use --container", ErrContainer, len(ids), p.Name, strings.Join(ids, ", "))
}

func fields(s string) []string { return strings.Fields(s) }

func imageRepo(image string) string {
	for _, pre := range []string{"docker.io/library/", "docker.io/", "library/"} {
		image = strings.TrimPrefix(image, pre)
	}
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndex(image, ":"); i >= 0 && !strings.Contains(image[i:], "/") {
		image = image[:i]
	}
	return image
}

// Apply sets the runtime settings of a preset in a running container.
// The returned error is not nil only when a setting failed.
func Apply(ctx context.Context, r Runner, p Preset, o ApplyOptions) ([]Result, error) {
	if !SupportsApply(p.Name) {
		return nil, fmt.Errorf("pit garage apply does not support %s", p.Name)
	}
	if o.Sleep == nil {
		o.Sleep = time.Sleep
	}
	if o.Wait == 0 {
		o.Wait = 60 * time.Second
	}
	if o.DBUser == "" {
		o.DBUser = "postgres"
	}
	if o.Container != "" {
		if err := ValidContainer(o.Container); err != nil {
			return nil, err
		}
	} else {
		id, err := FindContainer(ctx, r, p)
		if err != nil {
			return nil, err
		}
		o.Container = id
	}
	out, err := r.Docker(ctx, "inspect", "-f", "{{.State.Running}}", "--", o.Container)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no such") {
			return nil, fmt.Errorf("%w: %s", ErrContainer, short(err))
		}
		return nil, err
	}
	if strings.TrimSpace(out) != "true" {
		return nil, fmt.Errorf("%w: %s is not running", ErrContainer, o.Container)
	}
	var res []Result
	switch p.Name {
	case "postgres":
		res = applyPostgres(ctx, r, o)
	case "mysql", "mariadb":
		res = applyMySQL(ctx, r, o)
	case "redis", "valkey":
		res = applyRedis(ctx, r, o)
	}
	for _, x := range res {
		if x.Result == Failed {
			return res, fmt.Errorf("%s failed: %s", x.Setting, x.Reason)
		}
	}
	return res, nil
}

func short(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func psql(ctx context.Context, r Runner, o ApplyOptions, sql string) (string, error) {
	return r.Docker(ctx, "exec", "--", o.Container, "psql", "-U", o.DBUser, "-d", "postgres",
		"-v", "ON_ERROR_STOP=1", "-tA", "-c", sql)
}

func applyPostgres(ctx context.Context, r Runner, o ApplyOptions) []Result {
	var res []Result
	var ok []pgSetting
	for _, s := range pgSettings {
		if _, err := psql(ctx, r, o, fmt.Sprintf("ALTER SYSTEM SET %s = '%s'", s.name, s.value)); err != nil {
			res = append(res, Result{s.name, Failed, short(err)})
			continue
		}
		ok = append(ok, s)
	}
	if len(ok) == 0 {
		return res
	}
	if _, err := psql(ctx, r, o, "SELECT pg_reload_conf()"); err != nil {
		return append(res, Result{"pg_reload_conf", Failed, short(err)})
	}
	// The reload sets pending_restart for a setting that needs a restart.
	out, err := psql(ctx, r, o, "SELECT name FROM pg_settings WHERE pending_restart ORDER BY name")
	if err != nil {
		return append(res, Result{"pending_restart", Failed, short(err)})
	}
	pending := map[string]bool{}
	for _, n := range fields(out) {
		pending[n] = true
	}
	var names []string
	for n := range pending {
		names = append(names, n)
	}
	sort.Strings(names)
	restart := false
	reason := ""
	if len(pending) > 0 {
		switch {
		case !o.Restart:
			reason = "needs a restart: run again with --restart"
		default:
			if tm, err := hasTmpfs(ctx, r, o.Container); err != nil {
				reason = "cannot check the mounts: " + short(err)
			} else if tm {
				reason = "needs a restart, but the container has a tmpfs: a restart removes the data and the ALTER SYSTEM file"
			} else {
				restart = true
			}
		}
	}
	if restart {
		if _, err := r.Docker(ctx, "restart", "--", o.Container); err != nil {
			reason = "restart failed: " + short(err)
			restart = false
		} else if err := waitReady(ctx, r, o, "pg_isready", "-U", o.DBUser, "-h", "127.0.0.1"); err != nil {
			res = append(res, Result{"restart", Failed, short(err)})
			restart = false
			reason = "restart did not end in a ready server"
		} else {
			res = append(res, Result{"restart", Applied, "for " + strings.Join(names, ", ")})
		}
	}
	for _, s := range ok {
		switch {
		case !pending[s.name]:
			res = append(res, Result{s.name, Applied, "reload"})
		case restart:
			res = append(res, Result{s.name, Applied, "restart"})
		default:
			res = append(res, Result{s.name, Skipped, reason})
		}
	}
	return res
}

// hasTmpfs reports whether the container has a tmpfs, set with --tmpfs
// or with --mount type=tmpfs.
func hasTmpfs(ctx context.Context, r Runner, c string) (bool, error) {
	const f = "{{range $k, $v := .HostConfig.Tmpfs}}tmpfs {{$k}}\n{{end}}{{range .HostConfig.Mounts}}{{.Type}} {{.Target}}\n{{end}}"
	out, err := r.Docker(ctx, "inspect", "-f", f, "--", c)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if w := strings.Fields(line); len(w) > 0 && w[0] == "tmpfs" {
			return true, nil
		}
	}
	return false, nil
}

func waitReady(ctx context.Context, r Runner, o ApplyOptions, cmd ...string) error {
	deadline := time.Now().Add(o.Wait)
	var last error
	for {
		_, last = r.Docker(ctx, append([]string{"exec", "--", o.Container}, cmd...)...)
		if last == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("server not ready after %s: %v", o.Wait, last)
		}
		o.Sleep(time.Second)
	}
}

const mysqlClient = `MYSQL_PWD="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}" exec "$(command -v mariadb || command -v mysql)" -uroot -e "$1"`

func applyMySQL(ctx context.Context, r Runner, o ApplyOptions) []Result {
	sql := func(q string) error {
		_, err := r.Docker(ctx, "exec", "--", o.Container, "sh", "-c", mysqlClient, "sh", q)
		return err
	}
	var res []Result
	if err := sql("SET GLOBAL innodb_flush_log_at_trx_commit = 0"); err != nil {
		res = append(res, Result{"innodb_flush_log_at_trx_commit", Failed, short(err)})
	} else {
		res = append(res, Result{"innodb_flush_log_at_trx_commit", Applied, "SET GLOBAL"})
	}
	// The doublewrite buffer is dynamic in MySQL 8.0.30 and later only.
	if err := sql("SET GLOBAL innodb_doublewrite = OFF"); err != nil {
		res = append(res, Result{"innodb_doublewrite", Skipped, "not dynamic in this server: " + short(err)})
	} else {
		res = append(res, Result{"innodb_doublewrite", Applied, "SET GLOBAL"})
	}
	for _, n := range []string{"log_bin", "performance_schema"} {
		res = append(res, Result{n, Skipped, "read-only at run time: set at server start"})
	}
	return res
}

func applyRedis(ctx context.Context, r Runner, o ApplyOptions) []Result {
	// redis-cli can exit 0 after an error reply, so the reply must be OK.
	cli := func(args ...string) error {
		a := append([]string{"exec", "--", o.Container, "sh", "-c", `exec "$(command -v valkey-cli || command -v redis-cli)" "$@"`, "sh"}, args...)
		out, err := r.Docker(ctx, a...)
		if err == nil && strings.TrimSpace(out) != "OK" {
			err = fmt.Errorf("reply: %s", strings.TrimSpace(out))
		}
		return err
	}
	var res []Result
	for _, s := range []struct{ name, val string }{{"save", ""}, {"appendonly", "no"}} {
		if err := cli("CONFIG", "SET", s.name, s.val); err != nil {
			res = append(res, Result{s.name, Failed, short(err)})
		} else {
			res = append(res, Result{s.name, Applied, "CONFIG SET"})
		}
	}
	return res
}
