// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type svcDoc struct {
	Services map[string]struct {
		Image   string            `yaml:"image"`
		Env     map[string]string `yaml:"env"`
		Ports   []string          `yaml:"ports"`
		Options string            `yaml:"options"`
	} `yaml:"services"`
}

func services(t *testing.T, name, version string, o ServicesOptions) (string, svcDoc) {
	t.Helper()
	p, err := Get(name, version)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Services(p, o)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var d svcDoc
	if err := yaml.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%s: not YAML: %v\n%s", name, err, out)
	}
	if _, ok := d.Services[name]; !ok {
		t.Fatalf("%s: no entry\n%s", name, out)
	}
	return out, d
}

func TestServicesAllPresetsAreYAML(t *testing.T) {
	for _, n := range Names() {
		out, d := services(t, n, "", ServicesOptions{})
		s := d.Services[n]
		if s.Image == "" || len(s.Ports) != 1 || !strings.Contains(s.Options, "--health-cmd") || !strings.Contains(s.Options, "--label pit.garage="+n) {
			t.Fatalf("%s:\n%s", n, out)
		}
	}
}

func TestServicesPostgres(t *testing.T) {
	out, d := services(t, "postgres", "17", ServicesOptions{TmpfsSize: "512m", NoCommand: true})
	s := d.Services["postgres"]
	if s.Image != "postgres:17" || s.Env["POSTGRES_INITDB_ARGS"] != "--no-sync" || s.Env["POSTGRES_PASSWORD"] == "" {
		t.Fatal(out)
	}
	if !strings.Contains(s.Options, "--tmpfs /var/lib/postgresql/data:rw,size=512m") {
		t.Fatal(s.Options)
	}
	if !strings.Contains(s.Options, `--health-cmd "pg_isready -U postgres -h 127.0.0.1"`) {
		t.Fatal(s.Options)
	}
	if !strings.Contains(out, "pit garage apply postgres") || !strings.Contains(out, "fsync=off") {
		t.Fatal("no apply comment:\n" + out)
	}
	if strings.Contains(out, "\n    command:") {
		t.Fatal("--no-command must leave out the command key")
	}
}

func TestServicesPostgres18TmpfsPath(t *testing.T) {
	for _, v := range []string{"18", "18.1", "", "latest"} {
		_, d := services(t, "postgres", v, ServicesOptions{})
		if !strings.Contains(d.Services["postgres"].Options, "--tmpfs /var/lib/postgresql:rw") {
			t.Fatalf("version %q: %s", v, d.Services["postgres"].Options)
		}
	}
	_, d := services(t, "postgres", "16", ServicesOptions{})
	if !strings.Contains(d.Services["postgres"].Options, "/var/lib/postgresql/data:rw") {
		t.Fatal(d.Services["postgres"].Options)
	}
}

func TestServicesNoTmpfsAndBadSize(t *testing.T) {
	_, d := services(t, "postgres", "17", ServicesOptions{NoTmpfs: true})
	if strings.Contains(d.Services["postgres"].Options, "--tmpfs") {
		t.Fatal("tmpfs present")
	}
	p, _ := Get("postgres", "17")
	for _, bad := range []string{"1x", "-1g", "0", "1g --privileged", "abc"} {
		if _, err := Services(p, ServicesOptions{TmpfsSize: bad}); err == nil {
			t.Fatalf("size %q accepted", bad)
		}
	}
}

func TestServicesRedisAllViaApply(t *testing.T) {
	out, d := services(t, "redis", "7", ServicesOptions{NoCommand: true})
	if strings.Contains(d.Services["redis"].Options, "--tmpfs") {
		t.Fatal("redis has no tmpfs")
	}
	if !strings.Contains(out, "pit garage apply redis") {
		t.Fatal(out)
	}
}

func TestServicesMongoNoApply(t *testing.T) {
	out, _ := services(t, "mongodb", "", ServicesOptions{NoCommand: true})
	if !strings.Contains(out, "does not support mongodb") {
		t.Fatal(out)
	}
}

func TestFormatServicesDefault(t *testing.T) {
	p, _ := Get("mysql", "8")
	out, err := Format(p, "services")
	if err != nil || !strings.Contains(out, "size=1g") {
		t.Fatal(out, err)
	}
}

func TestTmpfsDirsByVersion(t *testing.T) {
	old, new18 := "/var/lib/postgresql/data", "/var/lib/postgresql"
	for v, want := range map[string]string{
		"16": old, "17": old, "17.6-bookworm": old, "9.6": old,
		"18": new18, "": new18, "latest": new18, "18-alpine": new18, "19": new18, "alpine": new18,
	} {
		p, _ := Get("postgres", v)
		got := TmpfsDirs(p)
		if len(got) != 1 || got[0] != want {
			t.Fatalf("version %q: %v, want %s", v, got, want)
		}
	}
	m, _ := Get("mysql", "8")
	if d := TmpfsDirs(m); len(d) != 1 || d[0] != "/var/lib/mysql" {
		t.Fatal(d)
	}
}

func TestAllFormatsUseVersionAwareTmpfs(t *testing.T) {
	for v, want := range map[string]string{"17": "/var/lib/postgresql/data", "18": "/var/lib/postgresql"} {
		p, _ := Get("postgres", v)
		for _, f := range []string{"docker-args", "compose", "services"} {
			out, err := Format(p, f)
			if err != nil || !strings.Contains(out, want) {
				t.Fatalf("%s %s: %v\n%s", v, f, err, out)
			}
			if v == "18" && strings.Contains(out, "/var/lib/postgresql/data") {
				t.Fatalf("%s %s uses the old path:\n%s", v, f, out)
			}
		}
	}
}

func TestVersionValidation(t *testing.T) {
	for _, bad := range []string{"17 --privileged", "17;x", "-x", ".1", strings.Repeat("a", 129), "a:b", "a/b"} {
		if _, err := Get("postgres", bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"17", "17.6-bookworm", "18-alpine", "v1_2", strings.Repeat("a", 128)} {
		if _, err := Get("postgres", ok); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
}

func TestServicesHostPort(t *testing.T) {
	_, d := services(t, "postgres", "17", ServicesOptions{HostPort: 15432})
	if d.Services["postgres"].Ports[0] != "15432:5432" {
		t.Fatal(d.Services["postgres"].Ports)
	}
	out, d := services(t, "postgres", "17", ServicesOptions{NoPorts: true})
	if len(d.Services["postgres"].Ports) != 0 || strings.Contains(out, "ports:") {
		t.Fatal(out)
	}
	p, _ := Get("postgres", "17")
	if _, err := Services(p, ServicesOptions{HostPort: 70000}); err == nil {
		t.Fatal("bad port accepted")
	}
}

func TestServicesDBUser(t *testing.T) {
	_, d := services(t, "postgres", "17", ServicesOptions{DBUser: "app"})
	s := d.Services["postgres"]
	if s.Env["POSTGRES_USER"] != "app" || !strings.Contains(s.Options, `"pg_isready -U app -h 127.0.0.1"`) {
		t.Fatalf("%+v", s)
	}
	_, d = services(t, "postgres", "17", ServicesOptions{})
	if _, ok := d.Services["postgres"].Env["POSTGRES_USER"]; ok {
		t.Fatal("POSTGRES_USER set for the default user")
	}
	p, _ := Get("postgres", "17")
	if _, err := Services(p, ServicesOptions{DBUser: "a b; x"}); err == nil {
		t.Fatal("bad user accepted")
	}
}

func TestServicesCommandKey(t *testing.T) {
	type entry struct {
		Services map[string]struct {
			Command string `yaml:"command"`
		} `yaml:"services"`
	}
	want := map[string]string{
		"postgres": "-c fsync=off -c synchronous_commit=off",
		"mysql":    "--skip-log-bin --innodb-flush-log-at-trx-commit=0",
		"redis":    `--save "" --appendonly no`,
		"mongodb":  "--wiredTigerCacheSizeGB 0.5",
	}
	for n, w := range want {
		out, _ := services(t, n, "", ServicesOptions{})
		var e entry
		if err := yaml.Unmarshal([]byte(out), &e); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(e.Services[n].Command, w) {
			t.Fatalf("%s: command %q\n%s", n, e.Services[n].Command, out)
		}
		if strings.Contains(out, "pit garage apply") {
			t.Fatalf("%s: apply hint with a command key:\n%s", n, out)
		}
		if !strings.Contains(out, "--no-command") {
			t.Fatalf("%s: no GHES hint:\n%s", n, out)
		}
	}
	// ES and OpenSearch have no server flags: no command key.
	out, _ := services(t, "elasticsearch", "", ServicesOptions{})
	if strings.Contains(out, "    command:") {
		t.Fatal(out)
	}
}

// The health command runs in a shell, so the brackets of the mongosh
// expression must be in quotes.
func TestServicesMongoHealthQuoted(t *testing.T) {
	p, err := Get("mongodb", "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := Services(p, ServicesOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `--health-cmd "mongosh --quiet --eval 'db.hello().ok'"`) {
		t.Fatalf("mongodb health command is not quoted:\n%s", out)
	}
}

// OpenSearch 2.19 stops at start when it gets the Elasticsearch setting
// ingest.geoip.downloader.enabled.
func TestOpensearchNoGeoipSetting(t *testing.T) {
	p, err := Get("opensearch", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Env["ingest.geoip.downloader.enabled"]; ok {
		t.Fatal("opensearch preset must not set ingest.geoip.downloader.enabled")
	}
}
