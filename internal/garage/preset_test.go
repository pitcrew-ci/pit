// SPDX-License-Identifier: Apache-2.0

package garage

import (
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
