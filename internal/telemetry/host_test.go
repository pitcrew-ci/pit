// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const mountinfoExt4 = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,discard,data=writeback,commit=60,barrier=0
23 22 0:5 / /dev rw,nosuid - devtmpfs udev rw
`

const mountinfoXfs = `22 1 8:1 / / rw,relatime - xfs /dev/vda1 rw,attr2,nobarrier,inode64
`

const mountinfoPlain = `22 1 8:1 / / rw,relatime - ext4 /dev/sda1 rw,errors=remount-ro
`

const mountinfoOverlay = `22 1 0:40 / / rw,relatime - overlay overlay rw,lowerdir=/x/y,upperdir=/u/v
`

func hostWith(files map[string]string) Host {
	return Host{
		ReadFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, errors.New("absent")
		},
		Glob: func(pat string) []string {
			var out []string
			if pat == "/etc/dpkg/dpkg.cfg.d/*" {
				for _, n := range []string{"/etc/dpkg/dpkg.cfg.d/00-a", "/etc/dpkg/dpkg.cfg.d/99-b"} {
					if _, ok := files[n]; ok {
						out = append(out, n)
					}
				}
			}
			return out
		},
	}
}

func byID(fs []Finding, id string) *Finding {
	for i := range fs {
		if fs[i].Check == id {
			return &fs[i]
		}
	}
	return nil
}

func TestRootMountOptions(t *testing.T) {
	f := rootMountFindings(hostWith(map[string]string{"/proc/self/mountinfo": mountinfoExt4}))
	m := byID(f, "root_mount_options")
	if m == nil || m.Severity != "INFO" {
		t.Fatalf("%+v", f)
	}
	for _, w := range []string{"ext4", "barrier=0", "data=writeback", "commit=60", "discard"} {
		if !strings.Contains(m.Message, w) {
			t.Errorf("message lacks %q: %s", w, m.Message)
		}
	}
	if d := byID(f, "root_discard"); d == nil || !strings.Contains(d.Hint, "fstrim") || !strings.Contains(d.Hint, "rm -rf") {
		t.Fatalf("root_discard: %+v", f)
	}
	// Privacy: no device name, no path other than /.
	for _, x := range f {
		if strings.Contains(x.Message+x.Hint, "/dev") || strings.Contains(x.Message, "sda") {
			t.Errorf("leak: %+v", x)
		}
	}
}

func TestRootMountXfsAndPlain(t *testing.T) {
	f := rootMountFindings(hostWith(map[string]string{"/proc/self/mountinfo": mountinfoXfs}))
	if m := byID(f, "root_mount_options"); m == nil || !strings.Contains(m.Message, "nobarrier") || byID(f, "root_discard") != nil {
		t.Fatalf("%+v", f)
	}
	f = rootMountFindings(hostWith(map[string]string{"/proc/self/mountinfo": mountinfoPlain}))
	if m := byID(f, "root_mount_options"); m == nil || !strings.Contains(m.Message, "none of the options") || byID(f, "root_discard") != nil {
		t.Fatalf("%+v", f)
	}
}

func TestRootMountSkips(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"overlay": {"/proc/self/mountinfo": mountinfoOverlay},
		"absent":  {},
		"garbage": {"/proc/self/mountinfo": "nonsense\n"},
	} {
		if f := rootMountFindings(hostWith(files)); len(f) != 0 {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func TestDpkgUnsafeIO(t *testing.T) {
	dpkg := "/etc/dpkg/dpkg.cfg"
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"not set", map[string]string{dpkg: "# comment\nno-debsig\n"}, true},
		{"set main", map[string]string{dpkg: "force-unsafe-io\n"}, false},
		{"set in d", map[string]string{dpkg: "", "/etc/dpkg/dpkg.cfg.d/00-a": "  force-unsafe-io  \n"}, false},
		{"commented", map[string]string{dpkg: "#force-unsafe-io\n"}, true},
		{"unset later", map[string]string{dpkg: "force-unsafe-io\n", "/etc/dpkg/dpkg.cfg.d/99-b": "no-force-unsafe-io\n"}, true},
		{"dpkg status only", map[string]string{"/var/lib/dpkg/status": "x"}, true},
		{"not debian", map[string]string{}, false},
	}
	for _, c := range cases {
		f := dpkgFindings(hostWith(c.files))
		if got := len(f) == 1 && f[0].Check == "dpkg_unsafe_io" && f[0].Severity == "INFO"; got != c.want {
			t.Errorf("%s: %+v", c.name, f)
		}
	}
}

func TestDockerStore(t *testing.T) {
	probe := func(driver string) map[string]any {
		return map[string]any{"containers": map[string]any{"storage_driver": driver}}
	}
	called := false
	h := Host{DockerInfo: func(context.Context) (string, error) { called = true; return "", errors.New("no") }}
	f := dockerStoreFindings(context.Background(), probe("overlay2"), h)
	if len(f) != 1 || f[0].Check != "docker_store" || !strings.Contains(f[0].Message, "overlay2") ||
		!strings.Contains(f[0].Message, "not in use") || called {
		t.Fatalf("%+v called=%v", f, called)
	}
	f = dockerStoreFindings(context.Background(), probe("overlayfs"), h)
	if len(f) != 1 || strings.Contains(f[0].Message, "not in use") {
		t.Fatalf("%+v", f)
	}
	// No probe value: use docker info.
	h.DockerInfo = func(context.Context) (string, error) {
		return `overlayfs [["driver-type","io.containerd.snapshotter.v1"]]` + "\n", nil
	}
	f = dockerStoreFindings(context.Background(), map[string]any{}, h)
	if len(f) != 1 || !strings.Contains(f[0].Message, "overlayfs") || strings.Contains(f[0].Message, "not in use") {
		t.Fatalf("%+v", f)
	}
	h.DockerInfo = func(context.Context) (string, error) {
		return `overlay2 [["Backing Filesystem","extfs"],["Supports d_type","true"]]`, nil
	}
	f = dockerStoreFindings(context.Background(), map[string]any{}, h)
	if len(f) != 1 || !strings.Contains(f[0].Message, "not in use") || strings.Contains(f[0].Message+f[0].Hint, "extfs") {
		t.Fatalf("%+v", f)
	}
	// Docker absent: no finding.
	h.DockerInfo = func(context.Context) (string, error) { return "", errors.New("not found") }
	if f := dockerStoreFindings(context.Background(), map[string]any{}, h); len(f) != 0 {
		t.Fatalf("%+v", f)
	}
}

func TestDoctorHostSkipsMacOS(t *testing.T) {
	h := hostWith(map[string]string{"/proc/self/mountinfo": mountinfoExt4})
	if f := DoctorHost(context.Background(), map[string]any{"meta": map[string]any{"os_kind": "macos"}}, h); len(f) != 0 {
		t.Fatalf("%+v", f)
	}
	if f := DoctorHost(context.Background(), map[string]any{}, h); byID(f, "root_mount_options") == nil {
		t.Fatalf("%+v", f)
	}
}

func TestDockerAPIOld(t *testing.T) {
	probe := func(v string) map[string]any {
		return map[string]any{"containers": map[string]any{"docker_server": v}}
	}
	none := Host{DockerInfo: func(context.Context) (string, error) { return "", errors.New("no") }}
	for v, old := range map[string]bool{
		"24.0.7": true, "20.10.25+azure-2": true, "1.13.1": true,
		"25.0.0": false, "28.0.4": false, "28.0.4+azure-1": false, "27.5.1-0ubuntu3": false,
		"": false, "unknown": false, "dev": false,
	} {
		f := dockerAPIFindings(context.Background(), probe(v), none)
		if old != (len(f) == 1) {
			t.Errorf("%q: %+v", v, f)
			continue
		}
		if old && (f[0].Check != "docker_api_old" || f[0].Severity != "INFO" ||
			!strings.Contains(f[0].Message, v) || !strings.Contains(f[0].Hint, "--no-start-interval")) {
			t.Errorf("%q: %+v", v, f[0])
		}
	}
	// No probe value: the version comes from docker info.
	h := Host{DockerInfo: func(context.Context) (string, error) {
		return `overlay2 [["Backing Filesystem","extfs"]] "24.0.9"` + "\n", nil
	}}
	if f := dockerAPIFindings(context.Background(), map[string]any{}, h); len(f) != 1 || !strings.Contains(f[0].Message, "24.0.9") {
		t.Fatalf("%+v", f)
	}
	// The driver part still parses with the version after it.
	if d, c := parseDockerInfo(`overlayfs [["driver-type","io.containerd.snapshotter.v1"]] "28.0.4"`); d != "overlayfs" || !c {
		t.Fatalf("%s %v", d, c)
	}
	if f := dockerAPIFindings(context.Background(), map[string]any{}, none); len(f) != 0 {
		t.Fatalf("%+v", f)
	}
}

func TestDoctorHostCallsDockerInfoOnce(t *testing.T) {
	n := 0
	h := Host{DockerInfo: func(context.Context) (string, error) {
		n++
		return `overlay2 [] "24.0.9"`, nil
	}}
	f := DoctorHost(context.Background(), map[string]any{}, h)
	if n != 1 || byID(f, "docker_store") == nil || byID(f, "docker_api_old") == nil {
		t.Fatalf("calls %d: %+v", n, f)
	}
}
