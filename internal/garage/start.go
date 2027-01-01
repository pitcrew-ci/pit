// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// StartDirName is the folder of the state files in the results folder.
const StartDirName = "start"

// StartRecipe is the page for the databases that Start does not support.
const StartRecipe = "https://pitcrew-ci.dev/recipes/service-containers-in-step/"

const startPoll = 100 * time.Millisecond

// ErrNoStart means that no start is recorded for the container name.
var ErrNoStart = errors.New("no start is recorded")

var (
	containerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	digestRe        = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	containerIDRe   = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
)

// StartOptions are the settings of one start.
type StartOptions struct {
	Image           string // postgres[:TAG][@sha256:DIGEST]
	Name            string // container name
	HostPort        int    // 0 means the port of the service
	DBUser          string // empty means postgres
	Password        string // empty means postgres
	NoStartInterval bool   // for Docker before 25
}

// StartArgs returns the arguments of docker for one start, or an error for
// a wrong option. Only postgres is supported: the bench shows no gain of the
// background start over a start in a later step for mysql.
func StartArgs(o StartOptions) ([]string, error) {
	ref, digest, pinned := strings.Cut(o.Image, "@")
	if pinned && !digestRe.MatchString(digest) {
		return nil, fmt.Errorf("invalid digest %q (use sha256: and 64 hex digits)", digest)
	}
	name, tag, tagged := strings.Cut(ref, ":")
	if name != "postgres" {
		return nil, fmt.Errorf("pit garage start supports postgres only, not %q; for other databases see %s", name, StartRecipe)
	}
	if pinned && !tagged {
		return nil, errors.New("an image with a digest needs a tag too, for example postgres:19@sha256:...; the tag selects the data folder")
	}
	if tagged && tag == "" {
		return nil, fmt.Errorf("the tag of the image %q is empty", o.Image)
	}
	p, err := Get(name, tag)
	if err != nil {
		return nil, err
	}
	if !containerNameRe.MatchString(o.Name) {
		return nil, fmt.Errorf("invalid container name %q", o.Name)
	}
	if o.HostPort < 0 || o.HostPort > 65535 {
		return nil, fmt.Errorf("invalid host port %d", o.HostPort)
	}
	user, err := checkUser(o.DBUser)
	if err != nil {
		return nil, err
	}
	if err := checkPassword(p, o.Password); err != nil {
		return nil, err
	}
	port := serviceSpecs[name].Port
	host := o.HostPort
	if host == 0 {
		host = port
	}
	args := []string{"run", "-d", "--name", o.Name,
		"-p", strconv.Itoa(host) + ":" + strconv.Itoa(port),
		"--label", LabelKey + "=" + name}
	words := dockerWords(p, user, startEnv(p, user, o.Password), FormatOptions{Health: true, NoStartInterval: o.NoStartInterval})
	if pinned {
		for i, w := range words {
			if w == p.Image {
				words[i] = p.Image + "@" + digest
				break
			}
		}
	}
	return append(args, words...), nil
}

func startFile(dir, name, ext string) string { return filepath.Join(dir, name+"."+ext) }

// SpawnStart starts the worker of one start and returns its process id.
type SpawnStart func(dir, name string) (pid int, err error)

// Start writes the state files and starts the worker. The worker runs
// docker, so Start returns before the image pull ends. The arguments hold
// the password. They go through a file that only the user can read, and the
// worker deletes it.
func Start(dir, name string, args []string, spawn SpawnStart) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if exists(startFile(dir, name, "pid")) && !exists(startFile(dir, name, "stop")) {
		return fmt.Errorf("the container %s was started before; use another --name", name)
	}
	for _, ext := range []string{"args", "pid", "done", "stop"} {
		if err := os.Remove(startFile(dir, name, ext)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if err := os.WriteFile(startFile(dir, name, "args"), data, 0o600); err != nil {
		return err
	}
	pid, err := spawn(dir, name)
	if err != nil {
		_ = os.Remove(startFile(dir, name, "args"))
		return err
	}
	return writeWhole(startFile(dir, name, "pid"), []byte(strconv.Itoa(pid)+"\n"))
}

// StartWorker runs docker and writes the done file: "ok", a tab and the
// container id, or "fail", a tab and the reason.
func StartWorker(ctx context.Context, r Runner, dir, name string) error {
	file := startFile(dir, name, "args")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil {
		return err
	}
	var args []string
	if err := json.Unmarshal(data, &args); err != nil {
		return err
	}
	out, rerr := r.Docker(ctx, args...)
	id := containerID(out)
	if rerr == nil && id == "" {
		rerr = errors.New("docker run printed no container id")
	}
	if rerr != nil {
		// docker run can create the container and then fail to start it, for
		// example when the port is in use. Then it has printed the id.
		if id != "" {
			_, _ = r.Docker(ctx, "rm", "-f", "-v", id)
		}
		reason := oneLine(ci.Scrub(rerr.Error(), os.Getenv))
		return writeWhole(startFile(dir, name, "done"), []byte(statusFail+statusSep+reason+"\n"))
	}
	if err := writeWhole(startFile(dir, name, "done"), []byte(statusOK+statusSep+id+"\n")); err != nil {
		return err
	}
	// StopStarted writes the stop file and then reads the done file. The
	// order here is the reverse, so one of the two removes the container.
	if exists(startFile(dir, name, "stop")) {
		_, err := r.Docker(ctx, "rm", "-f", "-v", id)
		return err
	}
	return nil
}

func containerID(out string) string {
	f := strings.Fields(out)
	if len(f) == 0 || !containerIDRe.MatchString(f[len(f)-1]) {
		return ""
	}
	return f[len(f)-1]
}

// readDone returns the container id, or an error with the reason of the
// failed start. done is false when the worker has not written the file.
func readDone(dir, name string) (id string, done bool, err error) {
	b, rerr := os.ReadFile(startFile(dir, name, "done"))
	if rerr != nil {
		return "", false, nil
	}
	state, text, _ := strings.Cut(strings.TrimSpace(string(b)), statusSep)
	if state != statusOK {
		return "", true, errors.New(text)
	}
	return text, true, nil
}

// StartWait waits until the container is healthy, at most timeout. The error
// holds the reason and the last log lines of the container.
func StartWait(ctx context.Context, r Runner, dir, name string, timeout time.Duration, alive func(pid int) bool, sleep func(time.Duration)) error {
	if !exists(startFile(dir, name, "pid")) || exists(startFile(dir, name, "stop")) {
		return fmt.Errorf("%w for the container %s; run pit garage start IMAGE first", ErrNoStart, name)
	}
	pid := readPid(dir, name)
	deadline := time.Now().Add(timeout)
	state := "the image pull or docker run did not end"
	for {
		live := alive(pid) // before readDone: the worker writes the file and then ends
		id, done, err := readDone(dir, name)
		switch {
		case err != nil:
			return err
		case !done && !live:
			return errors.New("the start process stopped early")
		case done:
			out, err := r.Docker(ctx, "inspect", "-f", "{{.State.Status}} {{.State.Health.Status}}", id)
			if err != nil {
				return errors.New(oneLine(ci.Scrub(err.Error(), os.Getenv)))
			}
			f := append(strings.Fields(out), "", "")
			if f[0] == "running" && f[1] == "healthy" {
				return nil
			}
			state = "state " + f[0] + ", health " + f[1]
			if f[0] == "exited" || f[0] == "dead" || f[1] == "unhealthy" {
				return fmt.Errorf("%s%s", state, startLog(ctx, r, id))
			}
			if !time.Now().Before(deadline) {
				return fmt.Errorf("not healthy in %s: %s%s", timeout, state, startLog(ctx, r, id))
			}
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("not healthy in %s: %s", timeout, state)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		sleep(startPoll)
	}
}

// startLog returns the last log lines of a container as an error suffix.
func startLog(ctx context.Context, r Runner, id string) string {
	lr, ok := r.(logRunner)
	if !ok {
		return ""
	}
	out := strings.TrimSpace(ci.Scrub(lr.Logs(ctx, id), os.Getenv))
	if out == "" {
		return ""
	}
	return "\nlast log lines of the container:\n" + out
}

// logRunner reads the container log. Docker writes the log of the container
// to both output streams, so Runner.Docker cannot return all of it.
type logRunner interface {
	Logs(ctx context.Context, id string) string
}

// StopStarted removes the containers that pit started, and only those. An
// empty name means all of them.
func StopStarted(ctx context.Context, r Runner, dir, name string) []Result {
	var names []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		n, ok := strings.CutSuffix(e.Name(), ".pid")
		if ok && (name == "" || n == name) && !exists(startFile(dir, n, "stop")) {
			names = append(names, n)
		}
	}
	var res []Result
	for _, n := range names {
		if err := writeWhole(startFile(dir, n, "stop"), nil); err != nil {
			res = append(res, Result{n, Failed, err.Error()})
			continue
		}
		id, done, err := readDone(dir, n)
		switch {
		case err != nil:
			res = append(res, Result{n, Skipped, "the container did not start"})
			continue
		case !done:
			res = append(res, Result{n, Applied, "the start process removes the container when docker run ends"})
			continue
		}
		if _, err := r.Docker(ctx, "rm", "-f", "-v", id); err != nil {
			res = append(res, Result{n, Failed, oneLine(ci.Scrub(err.Error(), os.Getenv))})
			continue
		}
		res = append(res, Result{n, Applied, "removed the container"})
	}
	return res
}
