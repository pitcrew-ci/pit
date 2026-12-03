// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"strings"
	"testing"

	"github.com/pitcrew-ci/pit/internal/ci"
	"github.com/pitcrew-ci/pit/internal/otlpout"
)

const privateProbe = `{"schema":"pitcrew.runner-probe/v1","probe_version":1,
"meta":{"schema":"pitcrew.runner-probe/v1","start_ms":1796292000000,"platform":"example","label":"pit","runner_name":"secretbox-runner-9","runner_os":"Linux","repository":"corp/internal-repo","job":"deploy-x"},
"os":{"hostname":"buildbox-7","nodename":"buildbox-7.corp.example","pretty_name":"Ubuntu 24.04 LTS","kernel_release":"6.8.0","loadavg":"1 2 3"},
"cpu":{"model":"Example Runner CPU","vendor":"ExampleVendor","nproc":4},
"memory":{"total_mb":16000,"thp":"always","swaps":[{"name":"/swap/secret-swapfile","size_mb":1}]},
"runner":{"user":"runner","home":"/home/runner","work_dir":"/srv/runners/acme/_work"},
"env":{"allowed_values":{"HOME":"/home/runner"}},
"cgroup":{"version":"2","path":"/system.slice/acme-runner.service","cpu_max":"max 100000"},
"disk":{"filesystems":[{"path":"/srv/acme-ws","mount":"/srv/acme-ws","device":"/dev/mapper/acmecrypt","fstype":"ext4","size_mb":100,"used_mb":10,"avail_mb":90,"used_pct":"10%"},
 {"path":"/","mount":"/","device":"/dev/sda1","fstype":"ext4","size_mb":100,"used_mb":10,"avail_mb":90,"used_pct":"10%"}],
 "block_devices":[{"name":"nvme-acme0","size_mb":100,"rotational":0,"model":"ExampleDisk","vendor":"V","scheduler":"none","driver":"nvme"}]},
"tmpfs":{"mounts":[{"mount":"/run/acme-secret","size_mb":5}],"tmp_fstype":"tmpfs","dev_shm_mb":64},
"network":{"default_iface":"acme-vpn0","interfaces":[{"name":"acme-vpn0","mtu":1400,"speed_mbps":100,"driver":"tun"}],"default_mtu":1400,"ipv6_global_address":true,"resolv_search":"corp.example","resolv_nameservers":["10.9.9.9"],"resolv_ndots":5},
"virt":{"vm":"kvm","dmi_sys_vendor":"ExampleVendor","dmi_product_name":"Model X","dev_kvm":true,"dmi_board_name":"acme-board-77"},
"containers":{"docker_server":"27.0","storage_driver":"overlay2","root_dir":"/srv/acme/docker","mirrors":"https://mirror.acme.example","docker_log_driver":"json-file"},
"toolchains":{"go":"go1.27","node":null},
"packages":{"dpkg":900,"apt_hosts":["apt.acme.example"],"apt_timers_active":["apt-daily.timer"]},
"clock":{"clocksource":"tsc","ntp_synchronized":"yes","chrony_reference":"ntp.acme.example"},
"net_latency":{"github":{"ttfb":1}},"toolcache":{"dir":"/opt/acme/hostedtoolcache"},
"probe":{"total_ms":9000,"redactions":0,"section_ms":{"cpu":5},"errors":{"gpu":"timeout at /srv/acme/x"}}}`

func TestConvertAllowList(t *testing.T) {
	b, err := Convert([]byte(privateProbe), otlpout.NewResource(ci.Context{}, "test"))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := otlpout.Lines(b)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Join(func() []string {
		var s []string
		for _, l := range lines {
			s = append(s, string(l))
		}
		return s
	}(), "\n")
	for _, bad := range []string{"buildbox", "acme", "secret", "corp.", "10.9.9.9", "nvme-", "/dev/", "internal-repo", "deploy-x", "chrony", "toolcache", "/home/", "timeout at"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q is still in the output", bad)
		}
	}
	// Values that look like a user name or host name stay unchanged.
	for _, keep := range []string{"pitcrew.runner-probe/v1", "Example Runner CPU", "Ubuntu 24.04 LTS", "ExampleDisk", "Model X", "go1.27", "overlay2", "apt-daily.timer", `"key":"gpu"`} {
		if !strings.Contains(out, keep) {
			t.Fatalf("%q was lost", keep)
		}
	}
	for _, kv := range b.Logs[0].Body.GetKvlistValue().Values {
		switch kv.Key {
		case "env", "runner", "net_latency", "toolcache":
			t.Fatalf("section %s must be dropped", kv.Key)
		}
	}
}

func TestSanitizeKeepsMountLabels(t *testing.T) {
	m, _ := ParseProbe([]byte(privateProbe))
	d := Sanitize(m)["disk"].(map[string]any)["filesystems"].([]any)
	if d[0].(map[string]any)["mount"] != "other" || d[1].(map[string]any)["mount"] != "/" {
		t.Fatalf("%v", d)
	}
}
