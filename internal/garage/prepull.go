// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PrepullDirName is the folder of the state files in the results folder.
const PrepullDirName = "prepull"

// ErrPrepullUnsupported means that the system cannot start a detached worker.
var ErrPrepullUnsupported = errors.New("pit garage prepull is not supported on this system")

// Spawn starts the worker for one call and returns its process id.
type Spawn func(dir, id string, images []string) (pid int, err error)

const (
	prepullPoll  = 200 * time.Millisecond
	prepullAgain = "the later start pulls the image again"
	statusOK     = "ok"
	statusFail   = "fail"
	statusSep    = "\t"
)

// ComposeImages returns the images of a compose file, one for each line of
// the output of `docker compose config --images`.
func ComposeImages(ctx context.Context, r Runner, file string) ([]string, error) {
	out, err := r.Docker(ctx, "compose", "-f", file, "config", "--images")
	if err != nil {
		return nil, err
	}
	return fields(out), nil
}

// PrepullStart writes the state files of one call and starts the worker.
// It first deletes the files of each earlier call that is finished.
func PrepullStart(dir string, images []string, now time.Time, alive func(pid int) bool, spawn Spawn) (id string, n int, err error) {
	seen := map[string]bool{}
	var list []string
	for _, im := range images {
		im = strings.TrimSpace(im)
		if im == "" || seen[im] {
			continue
		}
		seen[im] = true
		list = append(list, im)
	}
	if len(list) == 0 {
		return "", 0, errors.New("no image to pull")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, err
	}
	cleanFinished(dir, alive)
	id = strconv.FormatInt(now.UnixNano(), 10)
	// Write order matters. ID.images marks a call, and a call without a live
	// ID.pid counts as dead: cleanFinished deletes it and PrepullWait reports
	// "stopped early". So ID.images comes last, after the worker runs and
	// ID.pid exists. Each file appears whole (write to a temporary name, then
	// rename). The worker takes its images from its arguments, not from
	// ID.images. If the pid write fails, the worker still runs; the caller
	// gets the error and the next cleanup deletes the call files.
	pid, err := spawn(dir, id, list)
	if err != nil {
		return "", 0, err
	}
	if err := writeWhole(filepath.Join(dir, id+".pid"), []byte(strconv.Itoa(pid)+"\n")); err != nil {
		return "", 0, err
	}
	if err := writeWhole(filepath.Join(dir, id+".images"), []byte(strings.Join(list, "\n")+"\n")); err != nil {
		return "", 0, err
	}
	return id, len(list), nil
}

// writeWhole writes a file so that a reader sees all of it or none of it.
func writeWhole(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// callIDs returns the IDs of the calls in dir, sorted by number.
func callIDs(dir string) []string {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range es {
		if id, ok := strings.CutSuffix(e.Name(), ".images"); ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, ea := strconv.ParseInt(ids[i], 10, 64)
		b, eb := strconv.ParseInt(ids[j], 10, 64)
		if ea != nil || eb != nil {
			return ids[i] < ids[j]
		}
		return a < b
	})
	return ids
}

func readPid(dir, id string) int {
	b, err := os.ReadFile(filepath.Join(dir, id+".pid"))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return pid
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// cleanFinished deletes the files of each call that is done or whose worker
// is not alive. A call that still runs stays.
func cleanFinished(dir string, alive func(int) bool) {
	for _, id := range callIDs(dir) {
		if exists(filepath.Join(dir, id+".done")) {
			removeCall(dir, id)
			continue
		}
		if pid := readPid(dir, id); pid <= 0 || !alive(pid) {
			removeCall(dir, id)
		}
	}
}

func removeCall(dir, id string) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), id+".") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// PrepullWorker pulls all images at the same time and writes the log, status
// and done files. A failed pull is a status line, not an error.
func PrepullWorker(ctx context.Context, r Runner, dir, id string, images []string) error {
	status, err := os.OpenFile(filepath.Join(dir, id+".status"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	defer status.Close()
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		werr error
	)
	note := func(e error) {
		mu.Lock()
		if werr == nil {
			werr = e
		}
		mu.Unlock()
	}
	for i, im := range images {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			out, perr := r.Docker(ctx, "pull", "-q", "--", im)
			secs := time.Since(start).Seconds()
			text := out
			if perr != nil {
				text += perr.Error() + "\n"
			}
			if e := os.WriteFile(filepath.Join(dir, id+"."+strconv.Itoa(i)+".log"), []byte(text), 0o640); e != nil {
				note(e)
			}
			line := strconv.Itoa(i) + statusSep + statusOK + statusSep + strconv.FormatFloat(secs, 'f', 1, 64) + "\n"
			if perr != nil {
				line = strconv.Itoa(i) + statusSep + statusFail + statusSep + oneLine(perr.Error()) + "\n"
			}
			if _, e := status.WriteString(line); e != nil {
				note(e)
			}
		}()
	}
	wg.Wait()
	// The done file is the last file, also after a log write error.
	if e := os.WriteFile(filepath.Join(dir, id+".done"), nil, 0o640); e != nil {
		note(e)
	}
	return werr
}

type pullStatus struct {
	ok   bool
	text string
}

func readStatus(dir, id string) map[int]pullStatus {
	out := map[int]pullStatus{}
	b, err := os.ReadFile(filepath.Join(dir, id+".status"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.SplitN(line, statusSep, 3)
		if len(f) != 3 {
			continue
		}
		i, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		out[i] = pullStatus{ok: f[1] == statusOK, text: f[2]}
	}
	return out
}

// PrepullWait waits for the workers of all calls in dir, at most timeout in
// total, and returns one Result for each image.
func PrepullWait(dir string, timeout time.Duration, alive func(pid int) bool, sleep func(time.Duration)) []Result {
	var res []Result
	var waited time.Duration
	for _, id := range callIDs(dir) {
		b, err := os.ReadFile(filepath.Join(dir, id+".images"))
		if err != nil {
			continue
		}
		images := fields(string(b))
		pid := readPid(dir, id)
		done := func() bool {
			return exists(filepath.Join(dir, id+".done")) || pid <= 0 || !alive(pid)
		}
		for !done() && waited < timeout {
			sleep(prepullPoll)
			waited += prepullPoll
		}
		finished := done()
		st := readStatus(dir, id)
		for i, im := range images {
			s, ok := st[i]
			switch {
			case ok && s.ok:
				res = append(res, Result{im, Applied, "pulled in " + s.text + " s"})
			case ok:
				res = append(res, Result{im, Failed, s.text + "; " + prepullAgain})
			case finished:
				res = append(res, Result{im, Failed, "the pull process stopped early; " + prepullAgain})
			default:
				res = append(res, Result{im, Skipped, fmt.Sprintf("the pull did not end in %s", timeout)})
			}
		}
	}
	return res
}
