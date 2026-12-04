// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

type spawnCall struct {
	dir, id string
	images  []string
}

func fakeSpawn(pid int, calls *[]spawnCall) Spawn {
	return func(dir, id string, images []string) (int, error) {
		*calls = append(*calls, spawnCall{dir, id, images})
		return pid, nil
	}
}

func aliveSet(pids ...int) func(int) bool {
	return func(p int) bool {
		for _, q := range pids {
			if p == q {
				return true
			}
		}
		return false
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestComposeImages(t *testing.T) {
	f := &fakeDocker{reply: func([]string) (string, error) { return "postgres:17\n\nredis:8\n", nil }}
	got, err := ComposeImages(context.Background(), f, "stack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"postgres:17", "redis:8"}) {
		t.Fatalf("got %v", got)
	}
	if len(f.calls) != 1 || f.calls[0] != "compose | -f | stack.yaml | config | --images" {
		t.Fatalf("calls %v", f.calls)
	}
	boom := errors.New("docker compose: bad file")
	f = &fakeDocker{reply: func([]string) (string, error) { return "", boom }}
	if _, err := ComposeImages(context.Background(), f, "x.yaml"); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}

func TestPrepullStart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "prepull")
	now := time.Unix(0, 1700000000000000000)
	var calls []spawnCall
	id, n, err := PrepullStart(dir, []string{"a:1", "b:2", "a:1", ""}, now, aliveSet(), fakeSpawn(4242, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if id != "1700000000000000000" || n != 2 {
		t.Fatalf("id %q n %d", id, n)
	}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].images, []string{"a:1", "b:2"}) || calls[0].dir != dir || calls[0].id != id {
		t.Fatalf("spawn %v", calls)
	}
	if got := readFile(t, filepath.Join(dir, id+".images")); got != "a:1\nb:2\n" {
		t.Fatalf("images %q", got)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(dir, id+".pid"))); got != "4242" {
		t.Fatalf("pid %q", got)
	}
	calls = nil
	if _, _, err := PrepullStart(dir, []string{"", ""}, now, aliveSet(), fakeSpawn(1, &calls)); err == nil || len(calls) != 0 {
		t.Fatalf("no image: err %v calls %v", err, calls)
	}
	boom := errors.New("spawn failed")
	_, _, err = PrepullStart(dir, []string{"c:3"}, now.Add(1), aliveSet(), func(string, string, []string) (int, error) { return 0, boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}

func TestPrepullWorker(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	imgs := []string{"bad.invalid/x:1", "ok:1"}
	id, _, err := PrepullStart(dir, imgs, time.Unix(0, 5), aliveSet(), fakeSpawn(7, &calls))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDocker{reply: func(a []string) (string, error) {
		if a[len(a)-1] == "bad.invalid/x:1" {
			return "", errors.New("docker pull: no such host")
		}
		return "sha256:abc\n", nil
	}}
	if err := PrepullWorker(context.Background(), f, dir, id, imgs); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"pull | -q | -- | ok:1", "pull | -q | -- | bad.invalid/x:1"} {
		if !f.has(c) {
			t.Fatalf("missing %q in %v", c, f.calls)
		}
	}
	for _, n := range []string{id + ".0.log", id + ".1.log", id + ".done"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	res := PrepullWait(dir, time.Second, aliveSet(), noSleep)
	if len(res) != 2 {
		t.Fatalf("res %v", res)
	}
	if res[0] != (Result{"bad.invalid/x:1", Failed, "docker pull: no such host; the later start pulls the image again"}) {
		t.Fatalf("res0 %v", res[0])
	}
	if res[1].Setting != "ok:1" || res[1].Result != Applied || !strings.HasPrefix(res[1].Reason, "pulled in ") || !strings.HasSuffix(res[1].Reason, " s") {
		t.Fatalf("res1 %v", res[1])
	}
}

func TestPrepullWaitStoppedEarly(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	if _, _, err := PrepullStart(dir, []string{"a:1", "b:2"}, time.Unix(0, 9), aliveSet(), fakeSpawn(3, &calls)); err != nil {
		t.Fatal(err)
	}
	res := PrepullWait(dir, time.Second, aliveSet(), noSleep)
	if len(res) != 2 {
		t.Fatalf("res %v", res)
	}
	for _, r := range res {
		if r.Result != Failed || !strings.Contains(r.Reason, "the pull process stopped early") {
			t.Fatalf("%v", r)
		}
	}
}

func TestPrepullWaitTimeout(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	if _, _, err := PrepullStart(dir, []string{"a:1", "b:2"}, time.Unix(0, 9), aliveSet(), fakeSpawn(3, &calls)); err != nil {
		t.Fatal(err)
	}
	sleeps := 0
	res := PrepullWait(dir, time.Second, aliveSet(3), func(time.Duration) { sleeps++ })
	if len(res) != 2 {
		t.Fatalf("res %v", res)
	}
	for _, r := range res {
		if r.Result != Skipped || r.Reason != "the pull did not end in 1s" {
			t.Fatalf("%v", r)
		}
	}
	if sleeps != 5 && sleeps != 6 {
		t.Fatalf("sleeps %d", sleeps)
	}
}

func TestPrepullWaitNothing(t *testing.T) {
	if res := PrepullWait(t.TempDir(), time.Second, aliveSet(), noSleep); res != nil {
		t.Fatalf("%v", res)
	}
	if res := PrepullWait(filepath.Join(t.TempDir(), "none"), time.Second, aliveSet(), noSleep); res != nil {
		t.Fatalf("%v", res)
	}
}

func TestPrepullTwoCalls(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	t0 := time.Unix(0, 1700000000000000000)
	id1, _, err := PrepullStart(dir, []string{"a:1"}, t0, aliveSet(), fakeSpawn(11, &calls))
	if err != nil {
		t.Fatal(err)
	}
	id2, _, err := PrepullStart(dir, []string{"b:2"}, t0.Add(1), aliveSet(11), fakeSpawn(12, &calls))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{id1 + ".images", id1 + ".pid"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("call 1 file gone: %v", err)
		}
	}
	f := &fakeDocker{}
	if err := PrepullWorker(context.Background(), f, dir, id1, []string{"a:1"}); err != nil {
		t.Fatal(err)
	}
	if err := PrepullWorker(context.Background(), f, dir, id2, []string{"b:2"}); err != nil {
		t.Fatal(err)
	}
	res := PrepullWait(dir, time.Second, aliveSet(), noSleep)
	if len(res) != 2 || res[0].Setting != "a:1" || res[1].Setting != "b:2" || res[0].Result != Applied || res[1].Result != Applied {
		t.Fatalf("res %v", res)
	}
}

func TestPrepullStartKeepsDashNames(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	id, _, err := PrepullStart(dir, []string{"-x"}, time.Unix(0, 3), aliveSet(), fakeSpawn(5, &calls))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDocker{}
	if err := PrepullWorker(context.Background(), f, dir, id, calls[0].images); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0] != "pull | -q | -- | -x" {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestPrepullStartOrder(t *testing.T) {
	dir := t.TempDir()
	// While the worker starts, the call must not be visible: ID.images is the
	// last file. A second start or a wait in that window must see nothing to
	// delete and nothing to report.
	spawn := func(d, id string, _ []string) (int, error) {
		if exists(filepath.Join(d, id+".images")) {
			t.Error("ID.images exists before the spawn")
		}
		if res := PrepullWait(d, time.Second, aliveSet(), noSleep); res != nil {
			t.Errorf("wait saw the call: %v", res)
		}
		return 21, nil
	}
	id, _, err := PrepullStart(dir, []string{"a:1"}, time.Unix(0, 40), aliveSet(), spawn)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(dir, id+".pid"))); got != "21" {
		t.Fatalf("pid %q", got)
	}
}

func TestPrepullKeepsPidOnlyCall(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "50.pid"), []byte("31\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	var calls []spawnCall
	if _, _, err := PrepullStart(dir, []string{"a:1"}, time.Unix(0, 51), aliveSet(31), fakeSpawn(32, &calls)); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(dir, "50.pid")) {
		t.Fatal("a call that starts was deleted")
	}
}

func TestPrepullKeepsFinishedCalls(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	f := &fakeDocker{reply: func(a []string) (string, error) {
		if a[len(a)-1] == "bad:1" {
			return "", errors.New("docker pull: no such host")
		}
		return "sha256:abc\n", nil
	}}
	imgs1 := []string{"fast:1", "bad:1"}
	id1, _, err := PrepullStart(dir, imgs1, time.Unix(0, 70), aliveSet(), fakeSpawn(51, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepullWorker(context.Background(), f, dir, id1, imgs1); err != nil {
		t.Fatal(err)
	}
	id2, _, err := PrepullStart(dir, []string{"slow:2"}, time.Unix(0, 71), aliveSet(), fakeSpawn(52, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepullWorker(context.Background(), f, dir, id2, []string{"slow:2"}); err != nil {
		t.Fatal(err)
	}
	res := PrepullWait(dir, time.Second, aliveSet(), noSleep)
	if len(res) != 3 || res[0].Setting != "fast:1" || res[0].Result != Applied ||
		res[1].Setting != "bad:1" || res[1].Result != Failed ||
		res[2].Setting != "slow:2" || res[2].Result != Applied {
		t.Fatalf("res %v", res)
	}
	for _, n := range []string{id1 + ".0.log", id1 + ".1.log", id2 + ".0.log"} {
		if !exists(filepath.Join(dir, n)) {
			t.Fatalf("log %s is gone", n)
		}
	}
	// A second wait reports only the calls that are not reported yet.
	if res := PrepullWait(dir, time.Second, aliveSet(), noSleep); res != nil {
		t.Fatalf("second wait: %v", res)
	}
	id3, _, err := PrepullStart(dir, []string{"c:3"}, time.Unix(0, 72), aliveSet(), fakeSpawn(53, &calls))
	if err != nil {
		t.Fatal(err)
	}
	res = PrepullWait(dir, time.Second, aliveSet(53), noSleep)
	if len(res) != 1 || res[0].Setting != "c:3" || res[0].Result != Skipped {
		t.Fatalf("third wait: %v", res)
	}
	if exists(filepath.Join(dir, id3+".reported")) {
		t.Fatal("a call that did not end is marked as reported")
	}
}

func TestPrepullWaitReportsDeadCallOnce(t *testing.T) {
	dir := t.TempDir()
	var calls []spawnCall
	if _, _, err := PrepullStart(dir, []string{"a:1"}, time.Unix(0, 60), aliveSet(), fakeSpawn(41, &calls)); err != nil {
		t.Fatal(err)
	}
	res := PrepullWait(dir, time.Second, aliveSet(), noSleep)
	if len(res) != 1 || res[0].Result != Failed || !strings.Contains(res[0].Reason, "stopped early") {
		t.Fatalf("res %v", res)
	}
	if res := PrepullWait(dir, time.Second, aliveSet(), noSleep); res != nil {
		t.Fatalf("second wait: %v", res)
	}
}

func TestPrepullWorkerStateError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "none")
	if err := PrepullWorker(context.Background(), &fakeDocker{}, dir, "1", []string{"a:1"}); err == nil {
		t.Fatal("no error")
	}
}

func TestPrepullWorkerScrubsPaths(t *testing.T) {
	t.Setenv("HOME", "/home/secret-user")
	dir := t.TempDir()
	f := &fakeDocker{reply: func([]string) (string, error) {
		return "", errors.New("open /home/secret-user/.docker/config.json: denied")
	}}
	if err := PrepullWorker(context.Background(), f, dir, "1", []string{"a:1"}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"1.0.log", "1.status"} {
		got := readFile(t, filepath.Join(dir, n))
		if strings.Contains(got, "secret-user") || !strings.Contains(got, "config.json") {
			t.Errorf("%s = %q", n, got)
		}
	}
}
