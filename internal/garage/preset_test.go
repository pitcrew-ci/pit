// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAllPresetsLoad(t *testing.T) {
	want := []string{"elasticsearch", "mariadb", "mongodb", "mysql", "opensearch", "postgres", "redis", "valkey"}
	got := Names()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("names: %v", got)
	}
	for _, n := range got {
		p, err := Get(n, "")
		if err != nil || p.Image == "" {
			t.Fatalf("%s: %v", n, err)
		}
		for _, f := range []string{"docker-args", "compose", "env"} {
			if _, err := Format(p, f); err != nil {
				t.Fatalf("%s %s: %v", n, f, err)
			}
		}
	}
}

func TestPostgresDockerArgs(t *testing.T) {
	p, _ := Get("postgres", "17")
	out, err := Format(p, "docker-args")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"-c fsync=off", "--tmpfs /var/lib/postgresql/data", "postgres:17", "POSTGRES_INITDB_ARGS=--no-sync"} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in %s", w, out)
		}
	}
}

func TestRedisEmptyArgQuoted(t *testing.T) {
	p, _ := Get("redis", "")
	out, _ := Format(p, "docker-args")
	if !strings.Contains(out, "--save '' --appendonly no") {
		t.Fatal(out)
	}
}

func TestComposeIsYAML(t *testing.T) {
	for _, n := range Names() {
		p, _ := Get(n, "")
		out, _ := Format(p, "compose")
		var m map[string]any
		if err := yaml.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if _, ok := m["services"].(map[string]any)[n]; !ok {
			t.Fatalf("%s: no service", n)
		}
	}
}

func TestUnknownPreset(t *testing.T) {
	_, err := Get("nope", "")
	if err == nil || !strings.Contains(err.Error(), "postgres") || !strings.Contains(err.Error(), "valkey") {
		t.Fatal(err)
	}
}

func TestProductionNote(t *testing.T) {
	for _, n := range Names() {
		p, _ := Get(n, "")
		found := false
		for _, note := range p.Notes {
			if note == "For CI only. Never use these settings in production." {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s lacks the note", n)
		}
	}
}

func TestJavaOptsVariable(t *testing.T) {
	os, _ := Get("opensearch", "")
	if _, ok := os.Env["OPENSEARCH_JAVA_OPTS"]; !ok {
		t.Fatal("opensearch needs OPENSEARCH_JAVA_OPTS")
	}
	if _, ok := os.Env["ES_JAVA_OPTS"]; ok {
		t.Fatal("opensearch must not use ES_JAVA_OPTS")
	}
	es, _ := Get("elasticsearch", "")
	if es.Env["ES_JAVA_OPTS"] != os.Env["OPENSEARCH_JAVA_OPTS"] {
		t.Fatal("elasticsearch keeps ES_JAVA_OPTS with the same value")
	}
}

func TestFormatArgs(t *testing.T) {
	p, _ := Get("postgres", "")
	out, err := Format(p, "args")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "-c fsync=off") || strings.Contains(out, "postgres") || strings.Count(out, "\n") != 1 {
		t.Fatalf("%q", out)
	}
	r, _ := Get("redis", "")
	if out, _ := Format(r, "args"); out != "--save '' --appendonly no\n" {
		t.Fatalf("redis: %q", out)
	}
}

func TestFormatConf(t *testing.T) {
	for name, want := range map[string]string{"postgres": "\nfsync = off\n", "redis": "\nsave \"\"\n", "mysql": "\n[mysqld]\n", "mongodb": "      cacheSizeGB: 0.5\n"} {
		p, _ := Get(name, "")
		out, err := Format(p, "conf")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out, "# ") || !strings.Contains(out, "# "+CINote+"\n") || !strings.Contains(out, want) {
			t.Fatalf("%s: %q", name, out)
		}
	}
	for _, n := range Names() {
		p, _ := Get(n, "")
		if _, err := Format(p, "conf"); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
}

func TestFormatBrewPostgres(t *testing.T) {
	p, _ := Get("postgres", "")
	out, err := Format(p, "brew")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"#!/bin/bash\n", "set -euo pipefail\n", "brew install postgresql@17\n", "initdb\" --no-sync", "\nfsync = off\n", "pg_ctl\"", `DATA="${PIT_GARAGE_DATA:-${RUNNER_TEMP:-/tmp}/pit-postgres}"`} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
	if !strings.HasPrefix(out, "#!/bin/bash\n") {
		t.Error("no #!/bin/bash line first")
	}
	p, _ = Get("postgres", "16")
	out, _ = Format(p, "brew")
	if !strings.Contains(out, "brew install postgresql@16\n") || strings.Contains(out, "@17") {
		t.Fatalf("version 16:\n%s", out)
	}
}

func TestFormatBrewUnknown(t *testing.T) {
	p, _ := Get("mongodb", "")
	_, err := Format(p, "brew")
	if err == nil || err.Error() != `preset "mongodb" has no brew format; use --format args or --format conf` {
		t.Fatalf("err %v", err)
	}
}

func TestBrewScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	n := 0
	for _, name := range Names() {
		p, _ := Get(name, "")
		if p.Brew == nil {
			continue
		}
		n++
		out, err := Format(p, "brew")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(out, "DYLD_") {
			t.Errorf("%s: the script holds DYLD_", name)
		}
		f := filepath.Join(t.TempDir(), name+".sh")
		os.WriteFile(f, []byte(out), 0o644)
		if b, err := exec.Command(bash, "-n", f).CombinedOutput(); err != nil {
			t.Errorf("%s: bash -n: %v\n%s\n%s", name, err, b, out)
		}
	}
	if n != 5 {
		t.Fatalf("%d presets with brew, want 5", n)
	}
}

func TestPostgresFormatsGolden(t *testing.T) {
	// The full text of three formats.
	want := map[string]string{
		"docker-args": "--tmpfs /var/lib/postgresql -e POSTGRES_INITDB_ARGS=--no-sync -e POSTGRES_PASSWORD=postgres postgres -c fsync=off -c synchronous_commit=off -c full_page_writes=off -c wal_level=minimal -c max_wal_senders=0 -c max_wal_size=512MB -c checkpoint_timeout=30min\n",
		"compose":     "# Run ANALYZE after seeding when autovacuum is off.\n# Template databases for tests: see pit garage pg-template.\n# For CI only. Never use these settings in production.\n# --health-start-interval needs Docker 25 or later (API 1.44). On an older Docker use --no-start-interval.\nservices:\n    postgres:\n        command:\n            - -c\n            - fsync=off\n            - -c\n            - synchronous_commit=off\n            - -c\n            - full_page_writes=off\n            - -c\n            - wal_level=minimal\n            - -c\n            - max_wal_senders=0\n            - -c\n            - max_wal_size=512MB\n            - -c\n            - checkpoint_timeout=30min\n        environment:\n            POSTGRES_INITDB_ARGS: --no-sync\n            POSTGRES_PASSWORD: postgres\n        healthcheck:\n            interval: 2s\n            retries: 30\n            start_interval: 200ms\n            start_period: 60s\n            test:\n                - CMD-SHELL\n                - pg_isready -U postgres -h 127.0.0.1\n            timeout: 5s\n        image: postgres\n        tmpfs:\n            - /var/lib/postgresql\n",
		"env":         "POSTGRES_INITDB_ARGS=--no-sync\nPOSTGRES_PASSWORD=postgres\n",
	}
	p, _ := Get("postgres", "")
	for f, w := range want {
		if got, _ := Format(p, f); got != w {
			t.Errorf("%s:\n%q\nwant\n%q", f, got, w)
		}
	}
}

// A registry other than Docker Hub can have no latest tag
// (docker.elastic.co has none). Such an image needs a default tag.
func TestPresetImageDefaultTag(t *testing.T) {
	es, err := Get("elasticsearch", "")
	if err != nil {
		t.Fatal(err)
	}
	if es.Image != "docker.elastic.co/elasticsearch/elasticsearch:8.19.26" {
		t.Fatalf("elasticsearch default image %q", es.Image)
	}
	es, _ = Get("elasticsearch", "9.5.7")
	if es.Image != "docker.elastic.co/elasticsearch/elasticsearch:9.5.7" {
		t.Fatalf("elasticsearch with --version: %q", es.Image)
	}
	for _, n := range Names() {
		p, _ := Get(n, "")
		first, _, _ := strings.Cut(p.Image, "/")
		if strings.ContainsAny(first, ".:") && imageTag(p.Image) == "" {
			t.Errorf("%s: image %q is not on Docker Hub and has no tag", n, p.Image)
		}
	}
}

// Each format that starts a container has the env that the image needs to
// start, the same env as the services format.
func TestStartEnvInEveryFormat(t *testing.T) {
	need := map[string][]string{
		"postgres":      {"POSTGRES_PASSWORD=postgres"},
		"mysql":         {"MYSQL_ALLOW_EMPTY_PASSWORD=yes"},
		"mariadb":       {"MARIADB_ALLOW_EMPTY_ROOT_PASSWORD=1"},
		"elasticsearch": {"xpack.security.enabled=false", "discovery.type=single-node"},
		"opensearch":    {"DISABLE_SECURITY_PLUGIN=true", "DISABLE_INSTALL_DEMO_CONFIG=true", "discovery.type=single-node"},
	}
	for _, n := range Names() {
		p, _ := Get(n, "")
		_, d := services(t, n, "", ServicesOptions{})
		svcEnv := d.Services[n].Env
		for _, kv := range need[n] {
			k, v, _ := strings.Cut(kv, "=")
			if svcEnv[k] != v {
				t.Errorf("%s services: %s=%q", n, k, svcEnv[k])
			}
		}
		args, _ := Format(p, "docker-args")
		env, _ := Format(p, "env")
		comp, _ := Format(p, "compose")
		var c struct {
			Services map[string]struct {
				Environment map[string]string `yaml:"environment"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal([]byte(comp), &c); err != nil {
			t.Fatal(err)
		}
		for k, v := range svcEnv {
			if !strings.Contains(args, "-e "+quote(k+"="+v)+" ") {
				t.Errorf("%s docker-args: no %s=%s in %s", n, k, v, args)
			}
			if !strings.Contains(env, k+"="+v+"\n") {
				t.Errorf("%s env: no %s=%s", n, k, v)
			}
			if c.Services[n].Environment[k] != v {
				t.Errorf("%s compose: no %s=%s", n, k, v)
			}
		}
	}
}

type composeHealth struct {
	Services map[string]struct {
		Environment map[string]string `yaml:"environment"`
		Healthcheck map[string]any    `yaml:"healthcheck"`
	} `yaml:"services"`
}

func compose(t *testing.T, name string, o FormatOptions) (string, composeHealth) {
	t.Helper()
	p, err := Get(name, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := FormatWith(p, "compose", o)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var c composeHealth
	if err := yaml.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	return out, c
}

// The compose format has a healthcheck key with the command of the
// services format, so docker compose up --wait has a status to wait for.
func TestComposeHealthcheck(t *testing.T) {
	for _, n := range Names() {
		p, _ := Get(n, "")
		cmd := HealthCmd(p, "")
		if cmd == "" {
			t.Fatalf("%s: no health command", n)
		}
		_, d := services(t, n, "", ServicesOptions{})
		if !strings.Contains(d.Services[n].Options, "--health-cmd "+optArg(cmd)+" ") {
			t.Errorf("%s: services has another command: %s", n, d.Services[n].Options)
		}
		out, c := compose(t, n, FormatOptions{})
		h := c.Services[n].Healthcheck
		test, _ := h["test"].([]any)
		if len(test) != 2 || test[0] != "CMD-SHELL" || test[1] != cmd {
			t.Errorf("%s: test %v\n%s", n, h["test"], out)
		}
		if h["interval"] != "2s" || h["timeout"] != "5s" || h["retries"] != 30 {
			t.Errorf("%s: healthcheck %v", n, h)
		}
	}
}

// docker-args has no health options by default: the shell splits the
// output of $(...) at each space. --health adds them for eval.
func TestDockerArgsHealth(t *testing.T) {
	for _, n := range Names() {
		p, _ := Get(n, "")
		plain, _ := Format(p, "docker-args")
		if strings.Contains(plain, "--health") {
			t.Errorf("%s: health options without --health: %s", n, plain)
		}
		out, err := FormatWith(p, "docker-args", FormatOptions{Health: true})
		if err != nil {
			t.Fatal(err)
		}
		want := "--health-cmd " + quote(HealthCmd(p, "")) + " --health-interval 2s --health-timeout 5s --health-retries 30"
		i := strings.Index(out, want)
		if i < 0 || i > strings.Index(out, " "+quote(p.Image)) {
			t.Errorf("%s: no %q before the image in %s", n, want, out)
		}
	}
}

func TestDBUserInComposeAndDockerArgs(t *testing.T) {
	_, c := compose(t, "postgres", FormatOptions{DBUser: "app"})
	s := c.Services["postgres"]
	if s.Environment["POSTGRES_USER"] != "app" || !strings.Contains(s.Healthcheck["test"].([]any)[1].(string), "-U app") {
		t.Fatalf("%+v", s)
	}
	p, _ := Get("postgres", "")
	out, _ := FormatWith(p, "docker-args", FormatOptions{Health: true, DBUser: "app"})
	if !strings.Contains(out, "-e POSTGRES_USER=app ") || !strings.Contains(out, "-U app") {
		t.Fatal(out)
	}
	if _, err := FormatWith(p, "compose", FormatOptions{DBUser: "a b"}); err == nil {
		t.Fatal("bad user accepted")
	}
}

// The socket form of pg_isready can report ready during the init step of
// the image (bench check X2 K3: 56 of 60 false "healthy" on arm64). Every
// format uses TCP.
func TestPostgresHealthUsesTCP(t *testing.T) {
	for _, user := range []string{"", "app"} {
		u := user
		if u == "" {
			u = "postgres"
		}
		want := "pg_isready -U " + u + " -h 127.0.0.1"
		p, _ := Get("postgres", "17")
		if got := HealthCmd(p, user); got != want {
			t.Errorf("HealthCmd: %q", got)
		}
		_, d := services(t, "postgres", "17", ServicesOptions{DBUser: user})
		if !strings.Contains(d.Services["postgres"].Options, `--health-cmd "`+want+`"`) {
			t.Errorf("services: %s", d.Services["postgres"].Options)
		}
		_, c := compose(t, "postgres", FormatOptions{DBUser: user})
		if c.Services["postgres"].Healthcheck["test"].([]any)[1] != want {
			t.Errorf("compose: %v", c.Services["postgres"].Healthcheck)
		}
		out, _ := FormatWith(p, "docker-args", FormatOptions{Health: true, DBUser: user})
		if !strings.Contains(out, "--health-cmd '"+want+"'") {
			t.Errorf("docker-args: %s", out)
		}
	}
}

// Start values from bench check X2 K2 (spec 3.2). elasticsearch and
// opensearch get none: no gain and twice the probes.
var wantStart = map[string][2]string{
	"postgres": {"60s", "200ms"}, "redis": {"60s", "200ms"}, "valkey": {"60s", "200ms"},
	"mongodb": {"60s", "500ms"}, "mysql": {"120s", "500ms"}, "mariadb": {"120s", "500ms"},
	"elasticsearch": {"", ""}, "opensearch": {"", ""},
}

func TestHealthStartInterval(t *testing.T) {
	if len(wantStart) != len(Names()) {
		t.Fatalf("the table does not cover %v", Names())
	}
	for n, v := range wantStart {
		p, _ := Get(n, "")
		period, interval := v[0], v[1]
		svc, d := services(t, n, "", ServicesOptions{})
		opts := d.Services[n].Options
		comp, c := compose(t, n, FormatOptions{})
		h := c.Services[n].Healthcheck
		args, _ := FormatWith(p, "docker-args", FormatOptions{Health: true})
		for _, out := range []string{opts, args} {
			if !strings.Contains(out, "--health-interval 2s --health-timeout 5s --health-retries 30") {
				t.Errorf("%s: %s", n, out)
			}
		}
		if period == "" {
			if strings.Contains(svc+comp+args, "start") {
				t.Errorf("%s: start values:\n%s\n%s\n%s", n, svc, comp, args)
			}
			continue
		}
		want := "--health-start-period " + period + " --health-start-interval " + interval
		if !strings.Contains(opts, want) || !strings.Contains(args, want) {
			t.Errorf("%s: no %q:\n%s\n%s", n, want, opts, args)
		}
		if h["start_period"] != period || h["start_interval"] != interval {
			t.Errorf("%s: compose %v", n, h)
		}
		for _, out := range []string{svc, comp} {
			if !strings.Contains(out, "# "+StartIntervalNote+"\n") {
				t.Errorf("%s: no note:\n%s", n, out)
			}
		}
		// --no-start-interval drops the start keys and the note.
		svc, _ = services(t, n, "", ServicesOptions{NoStartInterval: true})
		comp, _ = compose(t, n, FormatOptions{NoStartInterval: true})
		args, _ = FormatWith(p, "docker-args", FormatOptions{Health: true, NoStartInterval: true})
		if strings.Contains(svc+comp+args, "start") || !strings.Contains(svc+comp+args, "--health-cmd") {
			t.Errorf("%s: --no-start-interval:\n%s\n%s\n%s", n, svc, comp, args)
		}
	}
}

// OpenSearch 2.19 refuses ingest.geoip.downloader.* with "unknown setting".
func TestOpenSearchNoGeoIPDownloader(t *testing.T) {
	p, _ := Get("opensearch", "")
	for _, l := range p.Conf {
		if strings.HasPrefix(strings.TrimSpace(l), "ingest.geoip.downloader") {
			t.Errorf("conf: %q", l)
		}
	}
	for k := range p.Env {
		if strings.HasPrefix(k, "ingest.geoip.downloader") {
			t.Errorf("env: %q", k)
		}
	}
}

// The conf format of a search engine holds every setting that the env sets.
// A container that starts from the conf file alone must start too.
func TestSearchConfMirrorsEnv(t *testing.T) {
	extra := map[string][]string{
		"elasticsearch": {"xpack.security.enabled: false"},
		// DISABLE_SECURITY_PLUGIN=true sets this setting in the image.
		"opensearch": {"plugins.security.disabled: true"},
	}
	for _, n := range []string{"elasticsearch", "opensearch"} {
		p, _ := Get(n, "")
		conf := map[string]bool{}
		for _, l := range p.Conf {
			conf[l] = true
		}
		for k, v := range p.Env {
			if strings.Contains(k, ".") && !conf[k+": "+v] {
				t.Errorf("%s conf: no %q", n, k+": "+v)
			}
		}
		for _, l := range extra[n] {
			if !conf[l] {
				t.Errorf("%s conf: no %q", n, l)
			}
		}
	}
}

// --db-user sets POSTGRES_USER in the env format too.
func TestEnvFormatDBUser(t *testing.T) {
	p, _ := Get("postgres", "")
	out, err := FormatWith(p, "env", FormatOptions{DBUser: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "POSTGRES_USER=app\n") {
		t.Fatalf("no POSTGRES_USER: %s", out)
	}
	if out, _ := Format(p, "env"); strings.Contains(out, "POSTGRES_USER") {
		t.Fatalf("POSTGRES_USER without --db-user: %s", out)
	}
}

func TestPostgresPassword(t *testing.T) {
	p, _ := Get("postgres", "17")
	for _, f := range []string{"docker-args", "compose", "env", "services"} {
		def, err := FormatWith(p, f, FormatOptions{})
		if err != nil || !strings.Contains(def, "postgres") {
			t.Fatalf("%s default: %v %q", f, err, def)
		}
		same, _ := FormatWith(p, f, FormatOptions{Password: "postgres"})
		if same != def {
			t.Fatalf("%s: explicit default differs", f)
		}
		out, err := FormatWith(p, f, FormatOptions{Password: "gorm"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "gorm") || strings.Contains(out, "PASSWORD=postgres") || strings.Contains(out, "PASSWORD: postgres") {
			t.Fatalf("%s: %q", f, out)
		}
	}
}

func TestPasswordErrors(t *testing.T) {
	for _, n := range []string{"mysql", "mariadb", "redis", "opensearch"} {
		p, _ := Get(n, "")
		if _, err := FormatWith(p, "env", FormatOptions{Password: "x"}); err == nil {
			t.Fatalf("%s: want an error", n)
		}
		if _, err := Services(p, ServicesOptions{Password: "x"}); err == nil {
			t.Fatalf("%s services: want an error", n)
		}
	}
	p, _ := Get("postgres", "")
	if _, err := FormatWith(p, "env", FormatOptions{Password: "a\nb"}); err == nil {
		t.Fatal("want an error for a line break")
	}
}
