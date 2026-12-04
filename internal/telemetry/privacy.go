// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"os"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// The snapshot keeps only the values that this list names. Everything else is
// dropped, so a new probe key stays out of the results until someone adds it
// here.

type section func(in map[string]any, f func(string) string) any

var keepSections = map[string]section{
	"meta": keys("schema", "probe_version", "platform", "label", "start_utc", "start_ms", "os_kind",
		"runner_os", "runner_arch", "runner_environment", "image_os", "image_version", "clock_resolution_ms"),
	"timing": nonStrings,
	"os": keys("kernel_name", "kernel_release", "kernel_version", "machine", "id", "version_id",
		"pretty_name", "pid1", "page_size", "build"),
	"cpu":     scalars,
	"memory":  scalars, // the swaps list (device paths) is not a scalar
	"cgroup":  cgroup,
	"disk":    disk,
	"tmpfs":   tmpfs,
	"network": network,
	"virt": keys("vm", "container", "dmi_sys_vendor", "dmi_product_name", "dev_kvm", "dev_kvm_rw",
		"kvm_nested_param", "dockerenv", "containerenv", "xen", "hv_vmm_present"),
	// The macos section holds no host name, user name, volume name, UUID or
	// serial number (the probe tests this). Only these keys pass.
	"macos": keys("sip_status", "spotlight_root", "memory_pressure_level", "page_size",
		"pages_free", "pages_active", "pages_inactive", "pages_wired", "pages_compressed",
		"pageins", "pageouts", "swapins", "swapouts", "mem_available_mb",
		"rosetta_translated", "rosetta_installed", "root_fs_personality", "root_solid_state",
		"root_virtual", "root_block_size", "root_encrypted", "ram_disks",
		"softwareupdate_auto_check", "timemachine_auto_backup", "brew_prefix_kind",
		"brew_version", "xcode_version", "hw_model", "perflevel0_cpus", "perflevel1_cpus",
		"cachelinesize", "l2cachesize"),
	"gpu": gpu,
	"containers": keys("docker_client", "docker_server", "storage_driver", "cgroup_driver", "cgroup_version",
		"docker_log_driver", "docker_userland_proxy", "ncpu", "mem_mb", "images", "containers",
		"security_options", "buildx", "compose", "docker-compose", "podman", "buildah", "skopeo",
		"containerd", "runc", "crun", "nerdctl", "qemu-img", "binfmt_qemu"),
	"toolchains": scalars,
	"packages":   keys("dpkg", "rpm", "apk", "apt_timers_active"),
	"clock":      keys("clocksource", "ntp_synchronized"),
	"probe":      probeInfo,
}

// Sanitize returns a copy of the probe data that holds only the allowed values.
// It runs ci.Scrub on every kept string.
func Sanitize(probe map[string]any) map[string]any {
	f := func(s string) string { return ci.Scrub(s, os.Getenv) }
	out := map[string]any{}
	for _, k := range []string{"schema", "probe_version"} {
		if v, ok := probe[k]; ok {
			out[k] = scrubValue(v, f)
		}
	}
	for name, rule := range keepSections {
		in, ok := probe[name].(map[string]any)
		if !ok {
			continue
		}
		if v := rule(in, f); v != nil {
			out[name] = v
		}
	}
	return out
}

func scrubValue(v any, f func(string) string) any {
	switch t := v.(type) {
	case string:
		return f(t)
	case []any:
		cp := make([]any, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				cp = append(cp, f(s))
			} else if isScalar(e) {
				cp = append(cp, e)
			}
		}
		return cp
	}
	if isScalar(v) {
		return v
	}
	return nil
}

func isScalar(v any) bool {
	switch v.(type) {
	case nil, bool, string:
		return true
	}
	return isNumber(v)
}

func isNumber(v any) bool {
	switch v.(type) {
	case float64, int, int64:
		return true
	}
	_, ok := v.(interface{ Float64() (float64, error) })
	return ok
}

// keys keeps the named keys. A list of strings is kept; an object is dropped.
func keys(names ...string) section {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return func(in map[string]any, f func(string) string) any {
		out := map[string]any{}
		for k, v := range in {
			if !set[k] {
				continue
			}
			if sv := scrubValue(v, f); sv != nil || v == nil {
				out[k] = sv
			}
		}
		return out
	}
}

// scalars keeps every string, number and bool, and drops lists and objects.
func scalars(in map[string]any, f func(string) string) any {
	out := map[string]any{}
	for k, v := range in {
		if _, isList := v.([]any); isList {
			continue
		}
		if sv := scrubValue(v, f); sv != nil || v == nil {
			out[k] = sv
		}
	}
	return out
}

// nonStrings keeps numbers, bools and null.
func nonStrings(in map[string]any, _ func(string) string) any {
	out := map[string]any{}
	for k, v := range in {
		if _, isStr := v.(string); isStr {
			continue
		}
		if isScalar(v) {
			out[k] = v
		}
	}
	return out
}

func cgroup(in map[string]any, f func(string) string) any {
	out := map[string]any{}
	for k, v := range in {
		if k == "path" || k == "cpuset_effective" {
			continue
		}
		if _, isList := v.([]any); isList {
			continue
		}
		if sv := scrubValue(v, f); sv != nil || v == nil {
			out[k] = sv
		}
	}
	return out
}

var wellKnownMounts = map[string]bool{"/": true, "/tmp": true, "/var/lib/docker": true, "/mnt": true, "/System/Volumes/Data": true}

func mountLabel(path string) string {
	// A label from an earlier Sanitize call stays as it is.
	if path == "workspace" || path == "runner_temp" || path == "other" {
		return path
	}
	if wellKnownMounts[path] {
		return path
	}
	if ws := os.Getenv("GITHUB_WORKSPACE"); ws != "" && path == ws {
		return "workspace"
	}
	if rt := os.Getenv("RUNNER_TEMP"); rt != "" && path == rt {
		return "runner_temp"
	}
	return "other"
}

func objects(v any) []map[string]any {
	l, _ := v.([]any)
	var out []map[string]any
	for _, e := range l {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func pick(m map[string]any, names ...string) map[string]any {
	out := map[string]any{}
	for _, n := range names {
		if v, ok := m[n]; ok && (v == nil || isNumber(v) || isScalar(v)) {
			if s, isStr := v.(string); isStr {
				v = ci.Scrub(s, os.Getenv)
			}
			out[n] = v
		}
	}
	return out
}

func disk(in map[string]any, f func(string) string) any {
	out := map[string]any{}
	var fss []any
	for _, m := range objects(in["filesystems"]) {
		e := pick(m, "fstype", "size_mb", "used_mb", "avail_mb", "used_pct")
		p, _ := m["path"].(string)
		if p == "" {
			// A snapshot that Sanitize wrote already has the label only.
			p, _ = m["mount"].(string)
		}
		e["mount"] = mountLabel(p)
		fss = append(fss, e)
	}
	if fss != nil {
		out["filesystems"] = fss
	}
	var bds []any
	for _, m := range objects(in["block_devices"]) {
		bds = append(bds, pick(m, "size_mb", "rotational", "scheduler", "driver", "model"))
	}
	if bds != nil {
		out["block_devices"] = bds
	}
	return out
}

func tmpfs(in map[string]any, f func(string) string) any {
	out := pick(in, "tmp_fstype", "dev_shm_mb")
	var ms []any
	for _, m := range objects(in["mounts"]) {
		ms = append(ms, pick(m, "size_mb"))
	}
	if ms != nil {
		out["mounts"] = ms
	}
	return out
}

func network(in map[string]any, f func(string) string) any {
	out := pick(in, "default_mtu", "ipv6_global_address", "ipv6_default_route", "resolv_ndots",
		"http_proxy_set", "https_proxy_set", "no_proxy_set")
	var ifs []any
	for _, m := range objects(in["interfaces"]) {
		ifs = append(ifs, pick(m, "mtu", "speed_mbps"))
	}
	if ifs != nil {
		out["interfaces"] = ifs
	}
	return out
}

func gpu(in map[string]any, f func(string) string) any {
	out := pick(in, "nvidia_smi", "macos_gpu", "dev_nvidia0", "dri_render_nodes")
	if l, ok := in["pci"].([]any); ok {
		out["pci"] = scrubValue(l, f)
	}
	return out
}

func probeInfo(in map[string]any, f func(string) string) any {
	out := pick(in, "total_ms", "redactions")
	if s, ok := in["section_ms"].(map[string]any); ok {
		cp := map[string]any{}
		for k, v := range s {
			if isNumber(v) {
				cp[k] = v
			}
		}
		out["section_ms"] = cp
	}
	if e, ok := in["errors"].(map[string]any); ok {
		cp := map[string]any{}
		for k := range e {
			cp[k] = "error"
		}
		out["errors"] = cp
	}
	return out
}
