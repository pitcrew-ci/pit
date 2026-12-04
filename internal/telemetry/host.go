// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Host gives the host facts that the host checks read. The checks only read
// and report. A test replaces the fields with fixture inputs.
type Host struct {
	// ReadFile reads a file. It returns an error when the file is absent.
	ReadFile func(path string) ([]byte, error)
	// Glob returns the paths that match a pattern, sorted.
	Glob func(pattern string) []string
	// DockerInfo returns the output of docker info, or an error when Docker
	// is absent or does not answer.
	DockerInfo func(ctx context.Context) (string, error)
}

// DockerInfoTimeout is the time limit for the docker info command.
const DockerInfoTimeout = 5 * time.Second

// OSHost gives the Host of the running system.
func OSHost() Host {
	return Host{
		ReadFile: os.ReadFile,
		Glob: func(p string) []string {
			m, _ := filepath.Glob(p)
			sort.Strings(m)
			return m
		},
		DockerInfo: func(ctx context.Context) (string, error) {
			bin, err := exec.LookPath("docker")
			if err != nil {
				return "", err
			}
			ctx, cancel := context.WithTimeout(ctx, DockerInfoTimeout)
			defer cancel()
			out, err := exec.CommandContext(ctx, bin, "info", "--format",
				"{{.Driver}} {{json .DriverStatus}} {{json .ServerVersion}}").Output()
			return string(out), err
		},
	}
}

// DoctorHost gives the Linux host-fact findings. A probe of another system
// gives no finding. All findings have the level INFO.
func DoctorHost(ctx context.Context, probe map[string]any, h Host) []Finding {
	if k, _ := dig(probe, "meta", "os_kind").(string); k == "macos" {
		return nil
	}
	if k, _ := dig(probe, "meta", "runner_os").(string); k != "" && k != "Linux" {
		return nil
	}
	if h.DockerInfo != nil {
		h.DockerInfo = onceInfo(h.DockerInfo)
	}
	var out []Finding
	out = append(out, rootMountFindings(h)...)
	out = append(out, dpkgFindings(h)...)
	out = append(out, dockerStoreFindings(ctx, probe, h)...)
	out = append(out, dockerAPIFindings(ctx, probe, h)...)
	return out
}

// onceInfo runs docker info at most one time and keeps the result.
func onceInfo(f func(context.Context) (string, error)) func(context.Context) (string, error) {
	var done bool
	var out string
	var err error
	return func(ctx context.Context) (string, error) {
		if !done {
			out, err = f(ctx)
			done = true
		}
		return out, err
	}
}

// dockerAPIFindings reports a Docker server older than 25.0 (API 1.44).
// Such a server refuses the health start interval of pit garage preset.
func dockerAPIFindings(ctx context.Context, probe map[string]any, h Host) []Finding {
	v, _ := dig(probe, "containers", "docker_server").(string)
	if v == "" && h.DockerInfo != nil {
		if raw, err := h.DockerInfo(ctx); err == nil {
			v = dockerInfoVersion(raw)
		}
	}
	major, ok := leadingInt(v)
	if !ok || major >= 25 {
		return nil
	}
	return []Finding{{"docker_api_old", "INFO",
		"The Docker server is " + v + ". It is older than 25.0 (API 1.44) and refuses --health-start-interval.",
		"Use --no-start-interval in pit garage preset."}}
}

// leadingInt reads the number at the start of a version text.
func leadingInt(v string) (int, bool) {
	n, i := 0, 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' && i < 6 {
		n = n*10 + int(v[i]-'0')
		i++
	}
	if i == 0 || (i < len(v) && v[i] != '.') {
		return 0, false
	}
	return n, true
}

// dockerInfoVersion reads the server version, the third value of the
// output "<driver> <json DriverStatus> <json ServerVersion>".
func dockerInfoVersion(raw string) string {
	_, rest, _ := strings.Cut(strings.TrimSpace(raw), " ")
	dec := json.NewDecoder(bytes.NewBufferString(rest))
	var status any
	var version string
	if dec.Decode(&status) != nil || dec.Decode(&version) != nil {
		return ""
	}
	return version
}

// rootMountFindings reads /proc/self/mountinfo. It does not run a command.
func rootMountFindings(h Host) []Finding {
	if h.ReadFile == nil {
		return nil
	}
	data, err := h.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	fstype, opts, ok := rootMountOptions(string(data))
	if !ok || (fstype != "ext4" && fstype != "xfs") {
		return nil
	}
	var facts []string
	discard := false
	for _, o := range opts {
		switch {
		case o == "nobarrier" || o == "barrier=0":
			facts = append(facts, o)
		case strings.HasPrefix(o, "data="), strings.HasPrefix(o, "commit="):
			facts = append(facts, o)
		case o == "discard" || strings.HasPrefix(o, "discard="):
			facts = append(facts, o)
			discard = true
		}
	}
	msg := "The root file system is " + fstype + "."
	if len(facts) > 0 {
		msg = "The root file system is " + fstype + " with the options " + strings.Join(facts, ", ") + "."
	} else {
		msg += " It has none of the options nobarrier, data=, commit= or discard."
	}
	out := []Finding{{"root_mount_options", "INFO", msg,
		"These options change the cost of fsync. Compare them across runners before you compare nosync gains."}}
	if discard {
		out = append(out, Finding{"root_discard", "INFO",
			"The root file system uses online discard.",
			"A rm -rf of a large tree can be slow. Run fstrim on a schedule instead."})
	}
	return out
}

// rootMountOptions returns the file system type and the merged mount and
// super block options of the last mount at /. It uses no device name.
func rootMountOptions(mountinfo string) (fstype string, opts []string, ok bool) {
	sc := bufio.NewScanner(strings.NewReader(mountinfo))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		pre, post, found := strings.Cut(sc.Text(), " - ")
		if !found {
			continue
		}
		a := strings.Fields(pre)
		b := strings.Fields(post)
		if len(a) < 6 || len(b) < 3 || a[4] != "/" {
			continue
		}
		fstype = b[0]
		opts = append(strings.Split(a[5], ","), strings.Split(b[2], ",")...)
		ok = true
	}
	return fstype, opts, ok
}

// dpkgFindings checks force-unsafe-io on a Debian or Ubuntu system.
func dpkgFindings(h Host) []Finding {
	if h.ReadFile == nil || h.Glob == nil {
		return nil
	}
	files := append([]string{"/etc/dpkg/dpkg.cfg"}, h.Glob("/etc/dpkg/dpkg.cfg.d/*")...)
	seen, set := false, false
	for _, f := range files {
		data, err := h.ReadFile(f)
		if err != nil {
			continue
		}
		seen = true
		set = dpkgUnsafeIO(string(data), set)
	}
	if !seen {
		if _, err := h.ReadFile("/var/lib/dpkg/status"); err != nil {
			return nil // not a Debian or Ubuntu system
		}
	}
	if set {
		return nil
	}
	return []Finding{{"dpkg_unsafe_io", "INFO",
		"The dpkg option force-unsafe-io is not set. An apt install does extra syncs.",
		"Measure first: time an apt install with and without force-unsafe-io in a throwaway job. pit does not set this option."}}
}

// dpkgUnsafeIO applies the lines of one dpkg config file to the state.
func dpkgUnsafeIO(cfg string, state bool) bool {
	for _, line := range strings.Split(cfg, "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "--")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		switch line {
		case "force-unsafe-io":
			state = true
		case "no-force-unsafe-io":
			state = false
		}
	}
	return state
}

// dockerStoreFindings reports the storage driver and the image store.
func dockerStoreFindings(ctx context.Context, probe map[string]any, h Host) []Finding {
	driver, _ := dig(probe, "containers", "storage_driver").(string)
	containerd := driver == "overlayfs" || strings.Contains(driver, "containerd")
	if driver == "" {
		if h.DockerInfo == nil {
			return nil
		}
		raw, err := h.DockerInfo(ctx)
		if err != nil {
			return nil
		}
		driver, containerd = parseDockerInfo(raw)
		if driver == "" {
			return nil
		}
	}
	msg := "The Docker storage driver is " + driver + ". The containerd image store is "
	if containerd {
		msg += "in use."
	} else {
		msg += "not in use."
	}
	return []Finding{{"docker_store", "INFO", msg,
		"The storage driver and the image store change the cost of image pulls and builds."}}
}

// parseDockerInfo reads the output "<driver> <json DriverStatus> ...".
func parseDockerInfo(raw string) (driver string, containerd bool) {
	raw = strings.TrimSpace(raw)
	driver, rest, _ := strings.Cut(raw, " ")
	var status [][]string
	if err := json.NewDecoder(bytes.NewBufferString(rest)).Decode(&status); err == nil {
		for _, kv := range status {
			for _, s := range kv {
				if strings.Contains(s, "io.containerd.snapshotter") {
					containerd = true
				}
			}
		}
	}
	if driver == "overlayfs" {
		containerd = true
	}
	return driver, containerd
}
