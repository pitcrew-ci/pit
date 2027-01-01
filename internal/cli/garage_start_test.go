// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/garage"
)

func useFakeStart(t *testing.T, lookErr, spawnErr error) *int {
	t.Helper()
	useFakePrepull(t, lookErr, nil)
	n := 0
	old := spawnStartFor
	t.Cleanup(func() { spawnStartFor = old })
	spawnStartFor = func(string) garage.SpawnStart {
		return func(string, string) (int, error) { n++; return 4242, spawnErr }
	}
	return &n
}

func TestGarageStartUsage(t *testing.T) {
	n := useFakeStart(t, nil, nil)
	for _, args := range [][]string{
		{},
		{"postgres:19", "postgres:18"},
		{"mysql:9.7"},
		{"--wait", "postgres:19"},
		{"--stop", "postgres:19"},
		{"--wait", "--stop"},
		{"--wait", "--timeout", "0s"},
		{"--wait", "--password", "x"},
		{"--stop", "--host-port", "1"},
		{"postgres:19", "--timeout", "1s"},
		{"postgres:19", "--password", ""},
		{"postgres:19", "--name", "-x"},
	} {
		_, err := runRoot(t, append([]string{"garage", "start"}, args...)...)
		if err == nil || ExitCode(err) != 2 {
			t.Errorf("%v: err = %v, want exit code 2", args, err)
		}
	}
	if *n != 0 {
		t.Errorf("%d spawns", *n)
	}
}

func TestGarageStart(t *testing.T) {
	n := useFakeStart(t, nil, nil)
	stdout, stderr, err := runSplit(t, "garage", "start", "postgres:19")
	if err != nil || stdout != "" || *n != 1 || !strings.Contains(stderr, "start pit-postgres applied: started postgres:19 in the background") {
		t.Fatalf("err = %v, stdout = %q, stderr = %q, n = %d", err, stdout, stderr, *n)
	}
	fi, err := os.Stat(filepath.Join(os.Getenv("PIT_DIR"), "start", "pit-postgres.args"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("args file: %v, %v", fi, err)
	}
}

func TestGarageStartFails(t *testing.T) {
	useFakeStart(t, errors.New("not found"), nil)
	if _, err := runRoot(t, "garage", "start", "postgres:19"); !errors.Is(err, garage.ErrNoDocker) || ExitCode(err) != 1 {
		t.Errorf("no docker: err = %v", err)
	}
	useFakeStart(t, nil, errors.New("boom"))
	if _, err := runRoot(t, "garage", "start", "postgres:19"); err == nil || ExitCode(err) != 1 {
		t.Errorf("spawn: err = %v", err)
	}
	if _, err := runRoot(t, "garage", "start", "--wait"); !errors.Is(err, garage.ErrNoStart) || ExitCode(err) != 1 {
		t.Errorf("wait: err = %v", err)
	}
	if out, err := runRoot(t, "garage", "start", "--stop"); err != nil || !strings.Contains(out, "no container to stop") {
		t.Errorf("stop: err = %v, out = %s", err, out)
	}
}
