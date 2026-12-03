// SPDX-License-Identifier: Apache-2.0

package garage

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestIntegrationPostgres17 runs a real postgres:17 container.
// It runs only when PIT_GARAGE_DOCKER_TEST=1. Run it through p1-slot.
func TestIntegrationPostgres17(t *testing.T) {
	if os.Getenv("PIT_GARAGE_DOCKER_TEST") != "1" {
		t.Skip("set PIT_GARAGE_DOCKER_TEST=1 to run the docker test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	r := OSRunner{}
	name := "pit-garage-it-" + strings.ReplaceAll(time.Now().Format("150405.000"), ".", "")
	// The label is the one that the services format sets.
	if _, err := r.Docker(ctx, "run", "-d", "--name", name, "--label", LabelKey+"=postgres",
		"-e", "POSTGRES_PASSWORD=postgres", "postgres:17"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Docker(context.Background(), "rm", "-f", name) })

	o := ApplyOptions{Container: name, Wait: 90 * time.Second, Sleep: time.Sleep}
	if err := waitReady(ctx, r, o, "pg_isready", "-U", "postgres"); err != nil {
		t.Fatal(err)
	}
	// The postgres image starts a temporary server first, so a short
	// pause and a second check avoid a race with the real server.
	time.Sleep(3 * time.Second)
	if err := waitReady(ctx, r, o, "pg_isready", "-U", "postgres"); err != nil {
		t.Fatal(err)
	}

	p, _ := Get("postgres", "17")
	id, err := FindContainer(ctx, r, p)
	if err != nil || id == "" {
		t.Fatalf("find: %q %v", id, err)
	}
	res, err := Apply(ctx, r, p, ApplyOptions{Restart: true, Wait: 90 * time.Second})
	if err != nil {
		t.Fatalf("%v %v", res, err)
	}
	m := byName(res)
	if m["fsync"].Result != Applied || m["fsync"].Reason != "reload" {
		t.Fatalf("%v", res)
	}
	if m["wal_level"].Result != Applied || m["wal_level"].Reason != "restart" {
		t.Fatalf("%v", res)
	}
	for k, want := range map[string]string{"fsync": "off", "wal_level": "minimal", "max_wal_senders": "0", "synchronous_commit": "off"} {
		out, err := psql(ctx, r, ApplyOptions{Container: name, DBUser: "postgres"}, "SHOW "+k)
		if err != nil || strings.TrimSpace(out) != want {
			t.Fatalf("SHOW %s = %q (%v), want %s", k, out, err, want)
		}
	}
}
