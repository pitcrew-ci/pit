// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"sort"
	"strings"
)

// HygieneUnits are the units that hygiene stops. The list matches the probe.
var HygieneUnits = []string{
	"apt-daily.timer", "apt-daily-upgrade.timer", "man-db.timer",
	"plocate-updatedb.timer", "snapd.service", "unattended-upgrades.service",
}

func applyHygiene(ctx context.Context, x Exec, osName string, manifest string) Result {
	if osName == "macos" {
		return applyHygieneMacOS(ctx, x, manifest)
	}
	if osName != "linux" {
		return Result{"hygiene", "skipped", "hygiene needs Linux with systemd, or macOS"}
	}
	var active []string
	for _, u := range HygieneUnits {
		if x.Run(ctx, "systemctl", "is-active", "--quiet", u) == nil {
			active = append(active, u)
		}
	}
	if len(active) == 0 {
		return Result{"hygiene", "applied", "no listed unit is active"}
	}
	var done []string
	for _, u := range active {
		// Record the change before it is made.
		if err := addChange(manifest, Change{Kind: changeUnmask, Target: u}); err != nil {
			return Result{"hygiene", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "stop", "--", u); err != nil {
			_ = removeChange(manifest, Change{Kind: changeUnmask, Target: u}) // nothing changed
			if len(done) == 0 {
				return Result{"hygiene", "skipped", "no root access: sudo -n failed"}
			}
			return Result{"hygiene", "failed", "could not stop " + u}
		}
		// A runtime mask lives in /run, so a reboot removes it.
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "mask", "--runtime", "--", u); err != nil {
			return Result{"hygiene", "failed", "could not mask " + u}
		}
		done = append(done, u)
	}
	return Result{"hygiene", "applied", "stopped and masked (until reboot) " + strings.Join(done, ", ")}
}

// spotlightStates reads the text of mdutil -s -a. It returns true for a
// volume with indexing on and false for a volume with indexing off. A volume
// with an other text is not in the map. The text has the form:
//
//	/System/Volumes/Data:
//		Indexing enabled.
func spotlightStates(text string) map[string]bool {
	out := map[string]bool{}
	vol := ""
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' && strings.HasSuffix(t, ":") {
			vol = strings.TrimSuffix(t, ":")
			continue
		}
		if vol == "" {
			continue
		}
		switch {
		case strings.Contains(t, "Indexing enabled"):
			out[vol] = true
		case strings.Contains(t, "disabled"):
			out[vol] = false
		}
		vol = ""
	}
	return out
}

// spotlightVolumes are the volumes where hygiene stops Spotlight indexing.
// They hold the files of the job. Other volumes, for example
// /System/Volumes/Preboot, hold no project files, so indexing them costs
// nothing in a job. On macos-26, mdutil -i on for Preboot can exit with an
// error after it stops indexing there.
var spotlightVolumes = map[string]bool{"/": true, "/System/Volumes/Data": true}

// applyHygieneMacOS stops Spotlight indexing on / and /System/Volumes/Data
// where it is on. pit records each volume in the revert manifest before the
// change, so that revert starts indexing again only on these volumes. The
// reason names the other volumes with indexing on, which pit leaves as they
// are.
func applyHygieneMacOS(ctx context.Context, x Exec, manifest string) Result {
	out, err := x.Output(ctx, "mdutil", "-s", "-a")
	if err != nil {
		return Result{"hygiene", "skipped", "cannot read the Spotlight state"}
	}
	states := spotlightStates(string(out))
	var on, left []string
	for vol, enabled := range states {
		switch {
		case !enabled:
		case spotlightVolumes[vol]:
			on = append(on, vol)
		default:
			left = append(left, vol)
		}
	}
	sort.Strings(on)
	sort.Strings(left)
	note := ""
	if len(left) > 0 {
		note = "; left indexing on for " + strings.Join(left, ", ") + " (no project files)"
	}
	if len(on) == 0 {
		return Result{"hygiene", "applied", "Spotlight indexing is off on / and /System/Volumes/Data" + note}
	}
	if err := x.Run(ctx, "sudo", "-n", "true"); err != nil {
		return Result{"hygiene", "skipped", "no root access: sudo -n failed"}
	}
	var done []string
	for _, vol := range on {
		ch := Change{Kind: changeSpotlight, Target: vol}
		// Record the change before it is made.
		if err := addChange(manifest, ch); err != nil {
			return Result{"hygiene", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		if err := x.Run(ctx, "sudo", "-n", "mdutil", "-i", "off", vol); err != nil {
			_ = removeChange(manifest, ch) // nothing changed
			return Result{"hygiene", "failed", "could not stop Spotlight indexing on " + vol}
		}
		done = append(done, vol)
	}
	return Result{"hygiene", "applied", "stopped Spotlight indexing on " + strings.Join(done, ", ") + note}
}
