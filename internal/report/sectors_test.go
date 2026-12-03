// SPDX-License-Identifier: Apache-2.0

package report

import (
	"strings"
	"testing"
	"time"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
	"github.com/pitcrew-ci/pit/internal/sectors"
)

func sectorsBatch(psi bool) []otlpout.Batch {
	s := time.Unix(100, 0)
	mk := func(i int, cpu float64, rd, wr uint64, avail uint64) sectors.Sample {
		x := sectors.Sample{
			Time:    s.Add(time.Duration(i) * 5 * time.Second),
			CPU:     sectors.CPU{User: cpu, System: cpu / 2, IOWait: cpu / 10},
			Disk:    sectors.Disk{ReadBytes: rd, WriteBytes: wr},
			Mem:     sectors.Mem{Available: avail},
			HasDisk: true, HasMem: true,
		}
		if psi {
			x.PSI = map[string]sectors.PSI{
				"io":     {Some: float64(i) * 1.5},
				"memory": {Some: float64(i) * 0.5},
			}
		}
		return x
	}
	r := sectors.StepResult{
		Name: "build", Program: "make", Start: s, End: s.Add(10 * time.Second), ExitCode: 2,
		Interval: time.Second,
		Samples: []sectors.Sample{
			mk(0, 10, 1<<20, 5<<20, 800<<20),
			mk(1, 12, 3<<20, 9<<20, 600<<20),
			mk(2, 14, 5<<20, 25<<20, 700<<20),
		},
		Phases: []sectors.Phase{{Name: "compile", Start: s, End: s.Add(4 * time.Second)}},
	}
	return []otlpout.Batch{sectors.Batch(ci.Context{}, "test", r)}
}

func TestSectorsSection(t *testing.T) {
	md := Markdown(sectorsBatch(true))
	header := "| Step | Wall s | CPU user s | CPU system s | I/O wait s | I/O stall s | Memory stall s | Read MiB | Written MiB | Min available MiB | Exit |"
	row := "| build | 10.00 | 4.00 | 2.00 | 0.40 | 3.00 | 1.00 | 4.0 | 20.0 | 600.0 | 2 |"
	for _, want := range []string{"## Sectors", header, row, "| Step | Phase | Seconds |", "| build | compile | 4.00 |"} {
		if !strings.Contains(md, want) {
			t.Fatalf("missing %q in\n%s", want, md)
		}
	}
}

func TestSectorsSectionMissingPSI(t *testing.T) {
	md := Markdown(sectorsBatch(false))
	row := "| build | 10.00 | 4.00 | 2.00 | 0.40 | n/a | n/a | 4.0 | 20.0 | 600.0 | 2 |"
	if !strings.Contains(md, row) {
		t.Fatalf("missing row in\n%s", md)
	}
}
