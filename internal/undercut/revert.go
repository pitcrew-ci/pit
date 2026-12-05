// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// ManifestName is the name of the revert manifest.
const ManifestName = "undercut-revert.json"

const manifestVersion = 1

// Change kinds in the revert manifest.
const (
	changeUnmask = "unmask" // Target is a unit of HygieneUnits
	changeUmount = "umount" // Target is a directory with a tmpfs of pit
	changeRmdir  = "rmdir"  // Target is a mount point that pit made
	// changeRamdisk: Target is the mount point of a macOS RAM disk. Device
	// is the device that pit attached, Sectors is its size in 512-byte
	// sectors, and Created is the create date in its HFS+ volume header.
	changeRamdisk = "ramdisk"
	// changeSpotlight: Target is a macOS volume where pit stopped Spotlight
	// indexing.
	changeSpotlight = "spotlight"
	// changeEnv: Target is an environment variable that pit gave to the later
	// steps of the job, and Value is its value. --revert clears it.
	changeEnv = "env"
)

// Change is one host change that pit made and that --revert can undo.
type Change struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Device  string `json:"device,omitempty"`
	Sectors int64  `json:"sectors,omitempty"`
	Created uint32 `json:"hfs_created,omitempty"`
	Value   string `json:"value,omitempty"`
	// Job is the job of an env entry (see jobID). It is empty outside GitHub Actions.
	Job string `json:"job,omitempty"`
	// Token is the value of NpmTokenVar in the job of an env entry. It is
	// empty outside GitHub Actions.
	Token string `json:"token,omitempty"`
}

type manifest struct {
	Version int      `json:"version"`
	Changes []Change `json:"changes"`
}

// ManifestPath returns the path where pit writes the revert manifest.
// On a persistent runner it is the state folder, because the runner empties
// RUNNER_TEMP (and so the results folder) after each job. Elsewhere it is the
// results folder.
func ManifestPath(c ci.Context) string {
	if c.Persistent() {
		return filepath.Join(ci.StateDir(os.Getenv), ManifestName)
	}
	return filepath.Join(ci.ResultsDir(c, os.Getenv), ManifestName)
}

// manifestPaths lists every place where Revert looks for a manifest.
func manifestPaths(c ci.Context) []string {
	paths := []string{filepath.Join(ci.StateDir(os.Getenv), ManifestName)}
	if p := filepath.Join(ci.ResultsDir(c, os.Getenv), ManifestName); p != paths[0] {
		paths = append(paths, p)
	}
	return paths
}

// checkManifestFile refuses a manifest that another user can have written.
func checkManifestFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return errors.New("group or others can write it")
	}
	if !ownedByMe(fi) {
		return errors.New("it belongs to another user")
	}
	return nil
}

func readManifest(path string) (manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return manifest{Version: manifestVersion}, err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return manifest{Version: manifestVersion}, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	return m, nil
}

func writeManifest(path string, m manifest) error {
	if len(m.Changes) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	m.Version = manifestVersion
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// addChange appends a change to the manifest. The caller calls it before the
// host change, so a crash between the two steps never leaves an unrecorded change.
func addChange(path string, ch Change) error {
	m, err := readManifest(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, old := range m.Changes {
		if old == ch {
			return nil
		}
	}
	m.Changes = append(m.Changes, ch)
	return writeManifest(path, m)
}

// replaceChange puts ch in the place of old in the manifest.
func replaceChange(path string, old, ch Change) error {
	m, err := readManifest(path)
	if err != nil {
		return err
	}
	for i := range m.Changes {
		if m.Changes[i] == old {
			m.Changes[i] = ch
			return writeManifest(path, m)
		}
	}
	return errors.New("no entry to replace")
}

// removeChange takes a change out of the manifest.
func removeChange(path string, ch Change) error {
	m, err := readManifest(path)
	if err != nil {
		return err
	}
	var keep []Change
	for _, old := range m.Changes {
		if old != ch {
			keep = append(keep, old)
		}
	}
	m.Changes = keep
	return writeManifest(path, m)
}

// Revert undoes the host changes in the manifests, newest first. It undoes
// only what pit can have made: a unit of HygieneUnits, and a tmpfs with the
// source name pit-undercut. It drops an entry that fails this check (result
// skipped). It keeps an entry whose command fails, for a later call.
// A call with no manifest changes nothing and returns no error.
// It returns an error when a command fails, when it refuses a manifest, or
// when it cannot write the log.
func Revert(ctx context.Context, c ci.Context, version string, x Exec, out io.Writer) ([]Result, error) {
	var results []Result
	var firstErr error
	for _, path := range manifestPaths(c) {
		res, err := revertManifest(ctx, c, path, x, out)
		results = append(results, res...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if len(results) == 0 {
		results = append(results, Result{"revert", "skipped", "no recorded host change"})
	}
	for i := range results {
		results[i].Reason = ci.Scrub(results[i].Reason, os.Getenv)
	}
	// The record has no profile: a revert run is not a profile.
	if err := Record(c, Options{Version: version}, results); err != nil && firstErr == nil {
		firstErr = err
	}
	return results, firstErr
}

func revertManifest(ctx context.Context, c ci.Context, path string, x Exec, out io.Writer) ([]Result, error) {
	if err := checkManifestFile(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return refused(path, err.Error())
	}
	m, err := readManifest(path)
	if err != nil {
		return refused(path, "it is not valid JSON")
	}
	if m.Version != manifestVersion {
		return refused(path, fmt.Sprintf("version %d is not %d", m.Version, manifestVersion))
	}
	var results []Result
	var left []Change
	for i := len(m.Changes) - 1; i >= 0; i-- {
		ch := m.Changes[i]
		r := revertOne(ctx, c, x, ch, out)
		results = append(results, r)
		if r.Result == "failed" {
			left = append([]Change{ch}, left...)
		}
	}
	if err := writeManifest(path, manifest{Version: manifestVersion, Changes: left}); err != nil {
		return results, err
	}
	for _, r := range results {
		if r.Result == "failed" {
			return results, fmt.Errorf("%s %s: %s", r.Action, r.Result, r.Reason)
		}
	}
	return results, nil
}

// refused reports a manifest that pit does not trust. pit keeps the file.
func refused(path, why string) ([]Result, error) {
	r := Result{"revert", "failed", "manifest " + filepath.Base(path) + " refused: " + why}
	return []Result{r}, fmt.Errorf("%s %s: %s", r.Action, r.Result, r.Reason)
}

func validUnit(u string) bool {
	for _, k := range HygieneUnits {
		if u == k {
			return true
		}
	}
	return false
}

func revertOne(ctx context.Context, c ci.Context, x Exec, ch Change, out io.Writer) Result {
	switch ch.Kind {
	case changeUnmask:
		if !validUnit(ch.Target) {
			return Result{"revert_unmask", "skipped", "entry dropped: " + quoteTarget(ch.Target) + " is not a unit that pit masks"}
		}
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "unmask", "--runtime", "--", ch.Target); err != nil {
			return Result{"revert_unmask", "failed", "could not unmask " + ch.Target}
		}
		// The unit ran before pit stopped it, so start it again. A unit that
		// does not start is not reverted: keep the entry for a retry.
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "start", "--", ch.Target); err != nil {
			return Result{"revert_unmask", "failed", "unmasked " + ch.Target + ", but it did not start"}
		}
		return Result{"revert_unmask", "applied", "unmasked and started " + ch.Target}
	case changeRmdir:
		return revertRmdir(ch.Target)
	case changeUmount:
		if !filepath.IsAbs(ch.Target) || filepath.Clean(ch.Target) != ch.Target {
			return Result{"revert_umount", "skipped", "entry dropped: " + quoteTarget(ch.Target) + " is not a clean absolute path"}
		}
		target := resolveDir(ch.Target)
		mine, err := isPitTmpfs(target)
		if err != nil {
			return Result{"revert_umount", "failed", "cannot read the mount table"}
		}
		if !mine {
			return Result{"revert_umount", "skipped", target + " has no tmpfs of pit"}
		}
		if err := x.Run(ctx, "sudo", "-n", "umount", "--", target); err != nil {
			return Result{"revert_umount", "failed", "could not unmount " + target}
		}
		return Result{"revert_umount", "applied", "unmounted " + target}
	case changeRamdisk:
		return revertRamdisk(ctx, x, ch)
	case changeSpotlight:
		return revertSpotlight(ctx, x, ch.Target)
	case changeEnv:
		return revertEnv(c, ch, out)
	}
	return Result{"revert", "skipped", "entry dropped: unknown kind " + quoteTarget(ch.Kind)}
}

// mountedOn returns the folder where dev is mounted, from the text of mount.
// A line has the form "/dev/disk4 on /private/tmp/x (hfs, local, ...)".
func mountedOn(mountText, dev string) string {
	for _, line := range strings.Split(mountText, "\n") {
		rest, ok := strings.CutPrefix(line, dev+" on ")
		if !ok {
			continue
		}
		if i := strings.LastIndex(rest, " ("); i >= 0 {
			rest = rest[:i]
		}
		return rest
	}
	return ""
}

// partitionMounted reports whether a partition of dev (dev followed by "s"
// and a digit) is in the text of mount.
func partitionMounted(mountText, dev string) bool {
	for _, line := range strings.Split(mountText, "\n") {
		rest, ok := strings.CutPrefix(line, dev+"s")
		if ok && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			return true
		}
	}
	return false
}

// revertRamdisk unmounts and detaches a RAM disk that pit made. It acts only
// on a device that agrees with the entry: a ram:// image in hdiutil info
// with the recorded size, no partitions, and the recorded HFS+ create date.
// The
// device must be mounted on the recorded folder or not mounted.
func revertRamdisk(ctx context.Context, x Exec, ch Change) Result {
	const a = "revert_ramdisk"
	if !filepath.IsAbs(ch.Target) || filepath.Clean(ch.Target) != ch.Target {
		return Result{a, "skipped", "entry dropped: " + quoteTarget(ch.Target) + " is not a clean absolute path"}
	}
	if !ramDevice.MatchString(ch.Device) {
		return Result{a, "skipped", "entry dropped: " + quoteTarget(ch.Device) + " is not a disk device"}
	}
	if ch.Sectors <= 0 || ch.Created == 0 {
		return Result{a, "skipped", "entry dropped: the entry for " + ch.Device + " has no size or no HFS+ mark"}
	}
	info, err := x.Output(ctx, "hdiutil", "info")
	if err != nil {
		return Result{a, "failed", "cannot read hdiutil info"}
	}
	img, ok := ramImages(string(info))[ch.Device]
	switch {
	case !ok:
		return Result{a, "skipped", ch.Device + " is not an attached RAM disk"}
	case img.Partitioned:
		return Result{a, "skipped", "entry dropped: " + ch.Device + " has partitions; pit did not make it"}
	case img.Sectors != ch.Sectors:
		return Result{a, "skipped", "entry dropped: " + ch.Device + " has another size; pit did not make it"}
	}
	mt, err := x.Output(ctx, "mount")
	if err != nil {
		return Result{a, "failed", "cannot read the mount table"}
	}
	if partitionMounted(string(mt), ch.Device) {
		return Result{a, "skipped", "entry dropped: " + ch.Device + " has partitions; pit did not make it"}
	}
	on := mountedOn(string(mt), ch.Device)
	if on != "" && on != ch.Target {
		return Result{a, "skipped", "entry dropped: " + ch.Device + " is mounted on " + on + ", not on " + ch.Target}
	}
	if mark, err := hfsMark(ch.Device); err != nil || mark != ch.Created {
		return Result{a, "skipped", "entry dropped: the HFS+ volume on " + ch.Device + " is not the one that pit made"}
	}
	if on != "" {
		if err := x.Run(ctx, "sudo", "-n", "umount", ch.Target); err != nil {
			return Result{a, "failed", "could not unmount " + ch.Target}
		}
	}
	if err := x.Run(ctx, "hdiutil", "detach", ch.Device); err != nil {
		return Result{a, "failed", "could not detach " + ch.Device}
	}
	return Result{a, "applied", "unmounted " + ch.Target + " and detached " + ch.Device}
}

// revertSpotlight starts Spotlight indexing again on one volume where pit
// stopped it.
func revertSpotlight(ctx context.Context, x Exec, vol string) Result {
	const a = "revert_spotlight"
	if !filepath.IsAbs(vol) || filepath.Clean(vol) != vol {
		return Result{a, "skipped", "entry dropped: " + quoteTarget(vol) + " is not a clean absolute path"}
	}
	out, err := x.Output(ctx, "mdutil", "-s", "-a")
	if err != nil {
		return Result{a, "failed", "cannot read the Spotlight state"}
	}
	state, ok := spotlightStates(string(out))[vol]
	switch {
	case !ok:
		return Result{a, "skipped", "entry dropped: " + quoteTarget(vol) + " is not a volume in mdutil -s -a"}
	case state:
		return Result{a, "skipped", "Spotlight indexing is already on for " + vol}
	}
	if err := x.Run(ctx, "sudo", "-n", "mdutil", "-i", "on", vol); err != nil {
		// mdutil can exit with an error and still start indexing (seen on
		// macos-26 for /System/Volumes/Preboot). Read the state again.
		for i := 0; i < spotlightRetries; i++ {
			time.Sleep(spotlightWait)
			out, err := x.Output(ctx, "mdutil", "-s", vol)
			if err == nil && spotlightStates(string(out))[vol] {
				return Result{a, "applied", "started Spotlight indexing on " + vol + " (mdutil gave an error, but indexing is on)"}
			}
		}
		return Result{a, "failed", "could not start Spotlight indexing on " + vol}
	}
	return Result{a, "applied", "started Spotlight indexing on " + vol}
}

// After a failed mdutil -i on, revert reads the state spotlightRetries
// times, spotlightWait apart. Tests change spotlightWait.
const spotlightRetries = 3

var spotlightWait = time.Second

// revertRmdir removes a mount point that pit made. The manifest holds this
// entry only for a folder that did not exist before pit made it. The entry
// is older than the umount entry, so Revert runs it after the umount. It
// removes only an empty folder of the calling user that has no mount.
func revertRmdir(target string) Result {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return Result{"revert_rmdir", "skipped", "entry dropped: " + quoteTarget(target) + " is not a clean absolute path"}
	}
	fi, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return Result{"revert_rmdir", "skipped", target + " is already gone"}
	}
	if err != nil {
		return Result{"revert_rmdir", "failed", "cannot read " + target}
	}
	if !fi.IsDir() || !ownedByMe(fi) {
		return Result{"revert_rmdir", "skipped", "entry dropped: " + target + " is not a folder of the calling user"}
	}
	if found, err := isMountPoint(resolveDir(target)); err != nil {
		return Result{"revert_rmdir", "failed", "cannot read the mount table"}
	} else if found {
		return Result{"revert_rmdir", "failed", target + " is still a mount point"}
	}
	if err := os.Remove(target); err != nil { // fails when the folder is not empty
		return Result{"revert_rmdir", "skipped", "kept " + target + ": " + err.Error()}
	}
	return Result{"revert_rmdir", "applied", "removed " + target}
}

func quoteTarget(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, s)
	if len(s) > 60 {
		s = s[:60] + "..."
	}
	return fmt.Sprintf("%q", s)
}

// resolveDir returns the clean path of dir with symbolic links resolved. The
// mount table holds resolved paths. When the resolve fails, it returns the clean path.
func resolveDir(dir string) string {
	dir = filepath.Clean(dir)
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return dir
}

// revertEnv clears one npm variable that pit set. It acts only on a name of
// NpmQuietVars, and only when the variable still has the value that pit set.
// In GitHub Actions, exportVars writes an empty value, because a step cannot
// remove a variable there, and npm ignores an empty value. Elsewhere it
// prints an unset line.
func revertEnv(c ci.Context, ch Change, out io.Writer) Result {
	const a = "revert_env"
	name := ch.Target
	known := false
	for _, v := range NpmQuietVars {
		known = known || v[0] == name
	}
	if !known {
		return Result{a, "skipped", "entry dropped: " + plainName(name) + " is not a variable that pit sets"}
	}
	// A matrix leg has the job id of the other legs of its run, but not
	// their token. An entry with no token comes from an older pit version.
	// The step that wrote the token to GITHUB_ENV does not have it in its
	// environment.
	other := "entry dropped: " + name + " belongs to another job; pit keeps the value"
	if ch.Job != jobID(c) {
		return Result{a, "skipped", other}
	}
	if c.InActions {
		switch token := os.Getenv(NpmTokenVar); {
		case ch.Token == "":
			return Result{a, "skipped", "entry dropped: " + name + " has no token (an older pit version wrote it); pit keeps the value"}
		case token == "":
			return Result{a, "skipped", "entry dropped: " + name + ": this environment has no " + NpmTokenVar + ", so pit cannot tell that the entry belongs to this job; pit keeps the value"}
		case token != ch.Token:
			return Result{a, "skipped", other}
		}
	}
	switch got := os.Getenv(name); {
	case got == "":
		return Result{a, "skipped", name + " is not set in this environment; pit keeps it as it is"}
	case got != ch.Value:
		return Result{a, "skipped", name + " has a value that pit did not set; pit keeps it"}
	}
	if _, err := exportVars(c, out, [][2]string{{name, ""}}); err != nil {
		return Result{a, "failed", err.Error()}
	}
	return Result{a, "applied", "cleared " + name}
}

var plainNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// plainName returns a variable name as it is, or a quoted and cleaned form
// when it has unusual characters.
func plainName(s string) string {
	if plainNameRe.MatchString(s) {
		return s
	}
	return quoteTarget(s)
}

// jobID names the job of a run. An env entry holds it, because the manifest
// of a persistent runner lives after the job, and the values in GITHUB_ENV do
// not. Outside GitHub Actions there is no job, so the id is empty.
func jobID(c ci.Context) string {
	if !c.InActions {
		return ""
	}
	return c.RunID + "/" + c.RunAttempt + "/" + c.Job
}
