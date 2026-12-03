// SPDX-License-Identifier: Apache-2.0

package sectors

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestParseStat(t *testing.T) {
	c, err := ParseStat([]byte("cpu  100 20 50 1000 25 3 2 3 0 0\ncpu0 1 1 1 1 1 1 1 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !near(c.User, 1.20) || !near(c.System, 0.55) || !near(c.Idle, 10) || !near(c.IOWait, 0.25) || !near(c.Steal, 0.03) {
		t.Fatalf("got %+v", c)
	}
	if _, err := ParseStat([]byte("intr 1\n")); err == nil {
		t.Fatal("want error")
	}
}

func TestParsePressure(t *testing.T) {
	p, err := ParsePressure([]byte("some avg10=0.00 avg60=0.00 avg300=0.00 total=2500000\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=500000\n"))
	if err != nil || !near(p.Some, 2.5) || !near(p.Full, 0.5) || !p.HasFull {
		t.Fatalf("got %+v %v", p, err)
	}
	p, err = ParsePressure([]byte("some avg10=0.00 avg60=0.00 avg300=0.00 total=1000000\n"))
	if err != nil || p.HasFull || !near(p.Some, 1) {
		t.Fatalf("got %+v %v", p, err)
	}
}

func TestParseDiskstats(t *testing.T) {
	data := []byte(`   8       0 sda 100 0 2000 50 200 0 4000 80 0 1500 130
   8       1 sda1 90 0 1800 40 190 0 3800 70 0 1400 110
 259       0 nvme0n1 10 0 100 5 20 0 200 8 0 500 13
 259       1 nvme0n1p1 10 0 100 5 20 0 200 8 0 500 13
   7       0 loop0 5 0 50 1 0 0 0 0 0 10 1
 253       0 dm-0 7 0 70 1 0 0 0 0 0 10 1
`)
	d := ParseDiskstats(data, map[string]bool{"sda": true, "nvme0n1": true})
	if d.ReadBytes != 2100*512 || d.WriteBytes != 4200*512 || !near(d.BusySeconds, 2.0) {
		t.Fatalf("got %+v", d)
	}
}

func TestParseMeminfo(t *testing.T) {
	m, err := ParseMeminfo([]byte("MemTotal: 9 kB\nMemAvailable:   1024 kB\nDirty: 8 kB\nWriteback: 4 kB\n"))
	if err != nil || m.Available != 1048576 || m.Dirty != 8192 || m.Writeback != 4096 {
		t.Fatalf("got %+v %v", m, err)
	}
}

func tree(name string) Sampler {
	r := filepath.Join("testdata", name)
	return Sampler{ProcRoot: filepath.Join(r, "proc"), SysRoot: filepath.Join(r, "sys")}
}

func TestSamplerRead(t *testing.T) {
	now := time.Unix(100, 0)
	s, err := tree("proc-a").Read(now)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Time.Equal(now) || !near(s.CPU.User, 1.2) || s.Mem.Available != 1048576 {
		t.Fatalf("got %+v", s)
	}
	if s.Disk.ReadBytes != 2100*512 || !near(s.Disk.BusySeconds, 2.0) {
		t.Fatalf("disk %+v", s.Disk)
	}
	if len(s.PSI) != 3 || !near(s.PSI["io"].Some, 2.5) || !s.PSI["io"].HasFull || s.PSI["cpu"].HasFull {
		t.Fatalf("psi %+v", s.PSI)
	}
}

func TestSamplerMissingPSI(t *testing.T) {
	s, err := tree("proc-b").Read(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if s.PSI != nil {
		t.Fatalf("want nil PSI, got %+v", s.PSI)
	}
	if !near(s.CPU.User, 1.2) {
		t.Fatalf("cpu %+v", s.CPU)
	}
}

func TestSamplerNoStat(t *testing.T) {
	d := t.TempDir()
	if _, err := (Sampler{ProcRoot: d, SysRoot: d}).Read(time.Now()); err == nil {
		t.Fatal("want error")
	}
}
