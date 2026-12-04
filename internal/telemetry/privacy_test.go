// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"encoding/json"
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

func TestSanitizeKeepsMacosDataMount(t *testing.T) {
	raw := `{"schema":"pitcrew.runner-probe/v1","probe_version":2,
"disk":{"filesystems":[{"path":"/System/Volumes/Data","mount":"/System/Volumes/Data","fstype":"apfs","size_mb":1}]}}`
	m, _ := ParseProbe([]byte(raw))
	d := Sanitize(m)["disk"].(map[string]any)["filesystems"].([]any)
	if d[0].(map[string]any)["mount"] != "/System/Volumes/Data" {
		t.Fatalf("%v", d)
	}
}

// TestSanitizeMacOS gives Sanitize a noisy macOS probe file: a host name,
// /Users paths, a volume UUID and a volume name. None of them may stay, and
// the 32 keys of the macos section stay.
func TestSanitizeMacOS(t *testing.T) {
	t.Setenv("HOME", "/Users/alice")
	raw := `{"schema":"pitcrew.runner-probe/v1","probe_version":2,
"meta":{"schema":"pitcrew.runner-probe/v1","clock_resolution_ms":10,"runner_name":"Alices-MacBook-Pro"},
"os":{"hostname":"Alices-MacBook-Pro.local","nodename":"Alices-MacBook-Pro.local","pretty_name":"macOS 15.8.2","kernel_release":"24.6.0"},
"runner":{"user":"alice","home":"/Users/alice","work_dir":"/Users/alice/actions-runner/_work"},
"disk":{"filesystems":[{"path":"/System/Volumes/Data","mount":"/System/Volumes/Data","device":"/dev/disk3s5","fstype":"apfs","volume_uuid":"5E1C0A7B-1D2E-4F3A-9B8C-7D6E5F4A3B2C","size_mb":100},
 {"path":"/Users/alice/actions-runner/_work","mount":"/Volumes/Alice Backup","device":"/dev/disk6s1","fstype":"apfs","size_mb":100}]},
"toolchains":{"go":"go1.27"},
"macos":{"sip_status":"disabled","spotlight_root":"enabled","memory_pressure_level":1,"page_size":16384,
"pages_free":1,"pages_active":2,"pages_inactive":3,"pages_wired":4,"pages_compressed":5,
"pageins":6,"pageouts":7,"swapins":8,"swapouts":9,"mem_available_mb":10,
"rosetta_translated":0,"rosetta_installed":false,"root_fs_personality":"APFS","root_solid_state":1,
"root_virtual":1,"root_block_size":4096,"root_encrypted":0,"ram_disks":1,
"softwareupdate_auto_check":0,"timemachine_auto_backup":null,"brew_prefix_kind":"opt_homebrew",
"brew_version":"Homebrew 4.4.0","xcode_version":"Xcode 16.4","hw_model":"VirtualMac2,1",
"perflevel0_cpus":3,"perflevel1_cpus":null,"cachelinesize":128,"l2cachesize":4194304,
"volume_name":"Alice HD","volume_uuid":"5E1C0A7B-1D2E-4F3A-9B8C-7D6E5F4A3B2C","serial":"C02XYZ","home":"/Users/alice"}}`
	m, err := ParseProbe([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	out := Sanitize(m)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Alices-MacBook-Pro", "/Users/alice", "alice", "Alice", "5E1C0A7B", "C02XYZ", "Alice HD"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("%q stays in the output: %s", bad, b)
		}
	}
	mac, ok := out["macos"].(map[string]any)
	if !ok || len(mac) != 32 {
		t.Fatalf("macos section: %v", out["macos"])
	}
	fs := out["disk"].(map[string]any)["filesystems"].([]any)
	if fs[0].(map[string]any)["mount"] != "/System/Volumes/Data" || fs[1].(map[string]any)["mount"] != "other" {
		t.Fatalf("%v", fs)
	}
}

func TestSanitizeKeepsMacosKeys(t *testing.T) {
	raw := `{"schema":"pitcrew.runner-probe/v1","probe_version":2,
"meta":{"schema":"pitcrew.runner-probe/v1","clock_resolution_ms":10,"bash_version":"3.2.57","runner_name":"secretbox"},
"macos":{"sip_status":"enabled","spotlight_root":"disabled","memory_pressure_level":1,"page_size":16384,
"pages_free":1,"pages_active":2,"pages_inactive":3,"pages_wired":4,"pages_compressed":5,
"pageins":6,"pageouts":7,"swapins":8,"swapouts":9,"mem_available_mb":10,
"rosetta_translated":0,"rosetta_installed":true,"root_fs_personality":"APFS","root_solid_state":1,
"root_virtual":null,"root_block_size":4096,"root_encrypted":0,"ram_disks":0,
"softwareupdate_auto_check":1,"timemachine_auto_backup":null,"brew_prefix_kind":"opt_homebrew",
"brew_version":"Homebrew 4.4.0","xcode_version":"Xcode 16.0","hw_model":"VirtualMac2,1",
"perflevel0_cpus":4,"perflevel1_cpus":null,"cachelinesize":128,"l2cachesize":4194304,
"volume_name":"Secret Disk","serial":"C02XYZ","home":"/Users/alice"}}`
	m, err := ParseProbe([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	out := Sanitize(m)
	mac, ok := out["macos"].(map[string]any)
	if !ok {
		t.Fatalf("macos section dropped: %v", out)
	}
	if len(mac) != 32 {
		t.Fatalf("want 32 keys, got %d: %v", len(mac), mac)
	}
	for _, bad := range []string{"volume_name", "serial", "home"} {
		if _, found := mac[bad]; found {
			t.Fatalf("key %s must be dropped", bad)
		}
	}
	meta := out["meta"].(map[string]any)
	if _, found := meta["clock_resolution_ms"]; !found {
		t.Fatalf("clock_resolution_ms dropped: %v", meta)
	}
	if _, found := meta["bash_version"]; found {
		t.Fatalf("bash_version must be dropped")
	}
	if mac["root_virtual"] != nil || mac["hw_model"] != "VirtualMac2,1" {
		t.Fatalf("%v", mac)
	}
}
