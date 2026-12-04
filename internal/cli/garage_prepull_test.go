// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/garage"
)

type spawnCall struct {
	dir    string
	images []string
	n      int
}

// useFakePrepull replaces the two side effects of the prepull command.
func useFakePrepull(t *testing.T, lookErr, spawnErr error) *spawnCall {
	t.Helper()
	t.Setenv("PIT_DIR", t.TempDir())
	t.Setenv("GITHUB_ACTIONS", "")
	call := &spawnCall{}
	oldLook, oldSpawn := lookDocker, spawnFor
	t.Cleanup(func() { lookDocker, spawnFor = oldLook, oldSpawn })
	lookDocker = func(string) (string, error) {
		if lookErr != nil {
			return "", lookErr
		}
		return "/usr/bin/docker", nil
	}
	spawnFor = func(string) garage.Spawn {
		return func(dir, _ string, images []string) (int, error) {
			call.n++
			call.dir, call.images = dir, images
			if spawnErr != nil {
				return 0, spawnErr
			}
			return 4242, nil
		}
	}
	return call
}

func TestGaragePrepullUsage(t *testing.T) {
	useFakePrepull(t, nil, nil)
	cases := [][]string{
		{"garage", "prepull"},
		{"garage", "prepull", "--compose", "f.yml", "a:1"},
		{"garage", "prepull", "--wait", "a:1"},
		{"garage", "prepull", "--wait", "--compose", "f.yml"},
		{"garage", "prepull", "--wait", "--timeout", "0s"},
		{"garage", "prepull", "--wait", "--timeout", "-1s"},
		{"garage", "prepull", "--timeout", "1s", "a:1"},
	}
	for _, args := range cases {
		_, err := runRoot(t, args...)
		if err == nil || ExitCode(err) != 2 {
			t.Errorf("%v: err = %v, want exit code 2", args, err)
		}
	}
}

func TestGaragePrepullNoDocker(t *testing.T) {
	call := useFakePrepull(t, errors.New("not found"), nil)
	_, err := runRoot(t, "garage", "prepull", "a:1")
	if !errors.Is(err, garage.ErrNoDocker) || ExitCode(err) != 1 {
		t.Fatalf("err = %v, code %d", err, ExitCode(err))
	}
	if call.n != 0 {
		t.Fatal("the spawn was called")
	}
}

func TestGaragePrepullStart(t *testing.T) {
	call := useFakePrepull(t, nil, nil)
	out, err := runRoot(t, "garage", "prepull", "a:1", "registry.invalid/x:1")
	if err != nil {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	if !strings.Contains(out, "pit garage: prepull applied: started the pull of 2 images") {
		t.Fatalf("out = %s", out)
	}
	if want := filepath.Join(os.Getenv("PIT_DIR"), "prepull"); call.dir != want || call.n != 1 {
		t.Fatalf("dir = %s, calls = %d", call.dir, call.n)
	}
	if want := []string{"a:1", "registry.invalid/x:1"}; !reflect.DeepEqual(call.images, want) {
		t.Fatalf("images = %v", call.images)
	}
}

func TestGaragePrepullSpawnFails(t *testing.T) {
	useFakePrepull(t, nil, garage.ErrPrepullUnsupported)
	out, err := runRoot(t, "garage", "prepull", "a:1")
	if err != nil || !strings.Contains(out, "prepull skipped: ") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
}

func TestGaragePrepullWaitNothing(t *testing.T) {
	useFakePrepull(t, nil, nil)
	out, err := runRoot(t, "garage", "prepull", "--wait")
	if err != nil || !strings.Contains(out, "prepull skipped: no pull to report") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
}

func TestGaragePrepullWorkerHidden(t *testing.T) {
	out, err := runRoot(t, "garage", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "prepull-worker") || !strings.Contains(out, "prepull") {
		t.Fatalf("out = %s", out)
	}
}

// runSplit runs the root command and returns stdout and stderr apart.
func runSplit(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := NewRoot("test")
	var o, e bytes.Buffer
	root.SetOut(&o)
	root.SetErr(&e)
	root.SetArgs(args)
	err = root.Execute()
	return o.String(), e.String(), err
}

func TestGaragePrepullLinesGoToStderr(t *testing.T) {
	useFakePrepull(t, nil, nil)
	stdout, stderr, err := runSplit(t, "garage", "prepull", "a:1")
	if err != nil || stdout != "" || !strings.Contains(stderr, "prepull applied: started the pull of 1 images") {
		t.Fatalf("err = %v, stdout = %q, stderr = %q", err, stdout, stderr)
	}
}

func TestGaragePrepullWaitNothingStderr(t *testing.T) {
	useFakePrepull(t, nil, nil)
	stdout, stderr, err := runSplit(t, "garage", "prepull", "--wait")
	if err != nil || stdout != "" || !strings.Contains(stderr, "prepull skipped: no pull to report") {
		t.Fatalf("err = %v, stdout = %q, stderr = %q", err, stdout, stderr)
	}
}

func TestGaragePrepullSpawnFailsStderr(t *testing.T) {
	useFakePrepull(t, nil, garage.ErrPrepullUnsupported)
	stdout, stderr, err := runSplit(t, "garage", "prepull", "a:1")
	if err != nil || stdout != "" || !strings.Contains(stderr, "prepull skipped: ") {
		t.Fatalf("err = %v, stdout = %q, stderr = %q", err, stdout, stderr)
	}
}

func TestGaragePrepullWaitResults(t *testing.T) {
	useFakePrepull(t, nil, nil)
	t.Setenv("HOME", "/home/secret-user")
	dir := filepath.Join(os.Getenv("PIT_DIR"), "prepull")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"1.images": "a:1\nb:2\n",
		"1.pid":    "1\n",
		"1.done":   "",
		"1.status": "0\tok\t1.2\n1\tfail\topen /home/secret-user/x/config.json: boom\n",
	}
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	stdout, stderr, err := runSplit(t, "garage", "prepull", "--wait", "--timeout", "1s")
	if err != nil || stdout != "" {
		t.Fatalf("err = %v, stdout = %q", err, stdout)
	}
	if strings.Contains(stderr, "secret-user") {
		t.Errorf("stderr = %q holds a private path", stderr)
	}
	for _, want := range []string{"pit garage: a:1 applied: pulled in 1.2 s", "pit garage: b:2 failed: open config.json: boom; "} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
}

func TestGaragePrepullComposeSkip(t *testing.T) {
	call := useFakePrepull(t, nil, nil)
	t.Setenv("PATH", t.TempDir()) // no docker: ComposeImages fails
	stdout, stderr, err := runSplit(t, "garage", "prepull", "--compose", "f.yml")
	if err != nil || stdout != "" || call.n != 0 {
		t.Fatalf("err = %v, stdout = %q, spawns = %d", err, stdout, call.n)
	}
	if !strings.Contains(stderr, "pit garage: prepull skipped: cannot read the images of f.yml: ") {
		t.Fatalf("stderr = %q", stderr)
	}
}
