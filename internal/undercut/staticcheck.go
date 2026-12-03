// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"debug/elf"
	"os/exec"
)

// staticCheck returns one Result for each name that is a static ELF binary.
func staticCheck(names []string) []Result {
	var out []Result
	for _, n := range names {
		p, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		f, err := elf.Open(p)
		if err != nil {
			continue
		}
		static := true
		for _, pr := range f.Progs {
			if pr.Type == elf.PT_INTERP {
				static = false
				break
			}
		}
		f.Close()
		if static {
			out = append(out, Result{"static_check", "skipped", n + ": static binary: LD_PRELOAD has no effect"})
		}
	}
	return out
}
