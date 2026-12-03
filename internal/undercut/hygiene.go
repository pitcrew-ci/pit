// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"context"
	"strings"
)

// HygieneUnits are the units that hygiene stops. The list matches the probe.
var HygieneUnits = []string{
	"apt-daily.timer", "apt-daily-upgrade.timer", "man-db.timer",
	"plocate-updatedb.timer", "snapd.service", "unattended-upgrades.service",
}

func applyHygiene(ctx context.Context, x Exec, osName string, manifest string) Result {
	if osName == "macos" {
		return applyHygieneMacOS(ctx, x)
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
		if err := addChange(manifest, Change{changeUnmask, u}); err != nil {
			return Result{"hygiene", "failed", "cannot write the revert manifest: " + err.Error()}
		}
		if err := x.Run(ctx, "sudo", "-n", "systemctl", "stop", "--", u); err != nil {
			_ = removeChange(manifest, Change{changeUnmask, u}) // nothing changed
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

// applyHygieneMacOS stops Spotlight indexing. It is the only hygiene action
// on macOS.
func applyHygieneMacOS(ctx context.Context, x Exec) Result {
	out, err := x.Output(ctx, "mdutil", "-s", "/")
	if err != nil {
		return Result{"hygiene", "skipped", "cannot read the Spotlight state"}
	}
	if !strings.Contains(string(out), "Indexing enabled") {
		return Result{"hygiene", "applied", "Spotlight indexing is off"}
	}
	if err := x.Run(ctx, "sudo", "-n", "mdutil", "-a", "-i", "off"); err != nil {
		return Result{"hygiene", "skipped", "no root access: sudo -n failed"}
	}
	return Result{"hygiene", "applied", "stopped Spotlight indexing"}
}
