// SPDX-License-Identifier: Apache-2.0

// Package sectors runs one step, samples the machine while it runs and
// records the result as OpenTelemetry signals.
package sectors

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// CPU holds CPU times in seconds.
type CPU struct{ User, System, IOWait, Idle, Steal float64 }

// PSI holds pressure stall totals in seconds.
type PSI struct {
	Some, Full float64
	HasFull    bool
}

// Disk holds the totals of the whole disks.
type Disk struct {
	ReadBytes, WriteBytes uint64
	BusySeconds           float64
}

// Mem holds memory values in bytes.
type Mem struct{ Available, Dirty, Writeback uint64 }

const ticksPerSecond = 100

// ParseStat reads the first cpu line of /proc/stat.
func ParseStat(data []byte) (CPU, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || f[0] != "cpu" {
			continue
		}
		var v [8]float64
		if len(f)-1 < 4 {
			return CPU{}, errors.New("short cpu line")
		}
		for i := 0; i < 8 && i+1 < len(f); i++ {
			n, err := strconv.ParseFloat(f[i+1], 64)
			if err != nil {
				return CPU{}, fmt.Errorf("bad cpu field: %w", err)
			}
			v[i] = n
		}
		// Fields: user nice system idle iowait irq softirq steal.
		return CPU{
			User:   (v[0] + v[1]) / ticksPerSecond,
			System: (v[2] + v[5] + v[6]) / ticksPerSecond,
			Idle:   v[3] / ticksPerSecond,
			IOWait: v[4] / ticksPerSecond,
			Steal:  v[7] / ticksPerSecond,
		}, nil
	}
	return CPU{}, errors.New("no cpu line")
}

// ParsePressure reads a file of /proc/pressure.
func ParsePressure(data []byte) (PSI, error) {
	var p PSI
	found := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || (f[0] != "some" && f[0] != "full") {
			continue
		}
		for _, kv := range f[1:] {
			v, ok := strings.CutPrefix(kv, "total=")
			if !ok {
				continue
			}
			us, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return PSI{}, fmt.Errorf("bad pressure total: %w", err)
			}
			if f[0] == "some" {
				p.Some = float64(us) / 1e6
				found = true
			} else {
				p.Full = float64(us) / 1e6
				p.HasFull = true
			}
		}
	}
	if !found {
		return PSI{}, errors.New("no some line")
	}
	return p, nil
}

// ParseDiskstats adds the counters of the devices in whole.
func ParseDiskstats(data []byte, whole map[string]bool) Disk {
	var d Disk
	var ms uint64
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 13 || !whole[f[2]] {
			continue
		}
		rd, err1 := strconv.ParseUint(f[5], 10, 64)
		wr, err2 := strconv.ParseUint(f[9], 10, 64)
		io, err3 := strconv.ParseUint(f[12], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		d.ReadBytes += rd * 512
		d.WriteBytes += wr * 512
		ms += io
	}
	d.BusySeconds = float64(ms) / 1000
	return d
}

// ParseMeminfo reads MemAvailable, Dirty and Writeback of /proc/meminfo.
func ParseMeminfo(data []byte) (Mem, error) {
	var m Mem
	found := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		var dst *uint64
		switch f[0] {
		case "MemAvailable:":
			dst = &m.Available
			found = true
		case "Dirty:":
			dst = &m.Dirty
		case "Writeback:":
			dst = &m.Writeback
		default:
			continue
		}
		kb, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			return Mem{}, fmt.Errorf("bad meminfo value: %w", err)
		}
		*dst = kb * 1024
	}
	if !found {
		return Mem{}, errors.New("no MemAvailable line")
	}
	return m, nil
}
