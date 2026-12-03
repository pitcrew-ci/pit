// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Sample is one reading of the machine counters.
type Sample struct {
	Time time.Time
	CPU  CPU
	// PSI has the keys cpu, memory and io. It is nil when the kernel has no PSI.
	PSI  map[string]PSI
	Disk Disk
	Mem  Mem
	// HasDisk and HasMem are false when the kernel gives no such values.
	HasDisk, HasMem bool
}

// Sampler reads the counter files below two root folders.
type Sampler struct{ ProcRoot, SysRoot string }

var skipPrefixes = []string{"loop", "ram", "zram", "dm-", "md"}

func (s Sampler) wholeDisks() map[string]bool {
	ents, err := os.ReadDir(filepath.Join(s.SysRoot, "block"))
	if err != nil {
		return nil
	}
	whole := map[string]bool{}
next:
	for _, e := range ents {
		for _, p := range skipPrefixes {
			if strings.HasPrefix(e.Name(), p) {
				continue next
			}
		}
		whole[e.Name()] = true
	}
	return whole
}

// Read takes one sample. Only a missing stat file is an error.
func (s Sampler) Read(now time.Time) (Sample, error) {
	out := Sample{Time: now}
	data, err := os.ReadFile(filepath.Join(s.ProcRoot, "stat"))
	if err != nil {
		return out, err
	}
	if out.CPU, err = ParseStat(data); err != nil {
		return out, err
	}
	for _, r := range []string{"cpu", "memory", "io"} {
		data, err := os.ReadFile(filepath.Join(s.ProcRoot, "pressure", r))
		if err != nil {
			continue
		}
		p, err := ParsePressure(data)
		if err != nil {
			continue
		}
		if out.PSI == nil {
			out.PSI = map[string]PSI{}
		}
		out.PSI[r] = p
	}
	if data, err := os.ReadFile(filepath.Join(s.ProcRoot, "diskstats")); err == nil {
		if whole := s.wholeDisks(); len(whole) > 0 {
			out.Disk = ParseDiskstats(data, whole)
			out.HasDisk = true
		}
	}
	if data, err := os.ReadFile(filepath.Join(s.ProcRoot, "meminfo")); err == nil {
		if m, err := ParseMeminfo(data); err == nil {
			out.Mem, out.HasMem = m, true
		}
	}
	return out, nil
}
