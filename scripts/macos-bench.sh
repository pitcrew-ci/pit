#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
#
# Measurements of pit on a GitHub macOS runner (design section 9.3). Usage:
#
#   bash scripts/macos-bench.sh PIT RUNS
#
# Each case runs RUNS times. The cases of one workload run in an order that
# alternates them. The script prints one markdown table. A case that fails
# prints "failed" in its row, and the script continues. It needs Homebrew
# postgresql@17, fio and python3. Bash 3.2 and BSD tools only.
#
# The script changes the host (RAM disk, Spotlight). Run it on a runner that
# ends with the job.

set -uo pipefail

PIT="$1"
RUNS="${2:-10}"
tmp="${RUNNER_TEMP:?RUNNER_TEMP is not set}/pit-bench"
rm -rf "$tmp"
mkdir -p "$tmp"
res="$tmp/results.txt"
log="$tmp/bench.log"
: > "$res"

now_ms() { perl -MTime::HiRes=time -e 'printf "%d\n", time() * 1000'; }
add() { printf '%s|%s|%s\n' "$1" "$2" "$3" >> "$res"; }

# timed WORKLOAD CASE COMMAND...: one timed run in ms.
timed() {
	local wl="$1" cs="$2" t0 t1
	shift 2
	t0=$(now_ms)
	if "$@" >> "$log" 2>&1; then
		t1=$(now_ms)
		add "$wl" "$cs" $((t1 - t0))
	else
		add "$wl" "$cs" failed
	fi
}

# The library and a RAM disk. The values go to GITHUB_ENV; read them back.
"$PIT" undercut --profile fast --nosync skip --tmpfs /tmp/pit-ram:2g >> "$log" 2>&1 || true
envfile="${GITHUB_ENV:-/dev/null}"
envval() { sed -n "s/^$1=//p" "$envfile" | tail -n 1; }
PIT_NOSYNC_LIB="$(envval PIT_NOSYNC_LIB)"
NOSYNC_MODE="$(envval NOSYNC_MODE)"
NOSYNC_DIR="$(envval NOSYNC_DIR)"
export PIT_NOSYNC_LIB NOSYNC_MODE NOSYNC_DIR
ram=/private/tmp/pit-ram
[ -d "$ram" ] || ram=/tmp/pit-ram

# SQLite: 1000 autocommit inserts with synchronous=FULL.
PY="$(brew --prefix)/bin/python3"
cat > "$tmp/sqlite.py" <<'EOF'
import os, sqlite3, sys
path = sys.argv[1]
for p in (path, path + "-journal", path + "-wal"):
    if os.path.exists(p):
        os.remove(p)
db = sqlite3.connect(path, isolation_level=None)
db.execute("PRAGMA synchronous=FULL")
if sys.argv[2] == "on":
    db.execute("PRAGMA fullfsync=ON")
db.execute("CREATE TABLE t (v TEXT)")
for i in range(1000):
    db.execute("INSERT INTO t VALUES (?)", (str(i),))
db.close()
EOF
for _ in $(seq 1 "$RUNS"); do
	timed "SQLite 1000 inserts (ms)" "plain" "$PY" "$tmp/sqlite.py" "$tmp/s.db" off
	timed "SQLite 1000 inserts (ms)" "plain, exec" "$PIT" undercut exec --inherit -- "$PY" "$tmp/sqlite.py" "$tmp/s.db" off
	timed "SQLite 1000 inserts (ms)" "fullfsync=ON" "$PY" "$tmp/sqlite.py" "$tmp/s.db" on
	timed "SQLite 1000 inserts (ms)" "fullfsync=ON, exec" "$PIT" undercut exec --inherit -- "$PY" "$tmp/sqlite.py" "$tmp/s.db" on
done

# Go: 1000 small files with Sync.
mkdir -p "$tmp/gosync"
cat > "$tmp/gosync/main.go" <<'EOF'
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	dir := os.Args[1]
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	for i := 0; i < 1000; i++ {
		f, err := os.Create(filepath.Join(dir, fmt.Sprint(i)))
		if err != nil {
			panic(err)
		}
		f.WriteString("x")
		if err := f.Sync(); err != nil {
			panic(err)
		}
		f.Close()
	}
}
EOF
(cd "$tmp/gosync" && go mod init gosync >/dev/null 2>&1 && go build -o "$tmp/gosync.bin" .) >> "$log" 2>&1
for _ in $(seq 1 "$RUNS"); do
	timed "Go 1000 files with Sync (ms)" "plain" "$tmp/gosync.bin" "$tmp/gofiles"
	timed "Go 1000 files with Sync (ms)" "exec" "$PIT" undercut exec -- "$tmp/gosync.bin" "$tmp/gofiles"
done

# PostgreSQL 17: initdb and pgbench -i -s 10 (ms), then pgbench -T 20 (tps).
PGBIN="$(brew --prefix postgresql@17)/bin"
pg_case() {
	local cs="$1" conf="$2" ondisk="$3" wrap="$4" d t0 t1 tps
	d="$tmp/pg"
	[ "$ondisk" = ram ] && d="$ram/pg"
	rm -rf "$d"
	t0=$(now_ms)
	if ! "$PGBIN/initdb" -D "$d" >> "$log" 2>&1; then
		add "PostgreSQL initdb + pgbench -i -s 10 (ms)" "$cs" failed
		return
	fi
	if [ "$conf" = yes ]; then
		"$PIT" garage preset postgres --format conf 2>/dev/null | grep -v '^#' >> "$d/postgresql.conf"
	fi
	if [ "$wrap" = yes ]; then
		"$PIT" undercut exec -- "$PGBIN/postgres" -D "$d" -k "$d" -c listen_addresses= >> "$log" 2>&1 &
	else
		"$PGBIN/pg_ctl" -D "$d" -o "-k $d -c listen_addresses=" -l "$tmp/pg.log" start >> "$log" 2>&1
	fi
	for _ in $(seq 1 30); do
		"$PGBIN/pg_isready" -h "$d" -q && break
		sleep 1
	done
	if "$PGBIN/pgbench" -h "$d" -i -s 10 postgres >> "$log" 2>&1; then
		t1=$(now_ms)
		add "PostgreSQL initdb + pgbench -i -s 10 (ms)" "$cs" $((t1 - t0))
		tps="$("$PGBIN/pgbench" -h "$d" -T 20 postgres 2>>"$log" | sed -n 's/^tps = \([0-9.]*\).*/\1/p' | head -n 1)"
		add "PostgreSQL pgbench -T 20 (tps)" "$cs" "${tps:-failed}"
	else
		add "PostgreSQL initdb + pgbench -i -s 10 (ms)" "$cs" failed
		add "PostgreSQL pgbench -T 20 (tps)" "$cs" failed
	fi
	"$PGBIN/pg_ctl" -D "$d" -m fast stop >> "$log" 2>&1 || true
	wait 2>/dev/null || true
	rm -rf "$d"
}
for _ in $(seq 1 "$RUNS"); do
	pg_case "default" no disk no
	pg_case "garage conf" yes disk no
	pg_case "exec postgres" no disk yes
	pg_case "RAM disk" no ram no
	pg_case "garage conf + RAM disk" yes ram no
done

# RAM disk: HFS+ (pit), APFS, and the disk of the runner: fio, 256 MiB.
apfs=""
adev="$(hdiutil attach -nomount ram://524288 2>>"$log" | awk 'NR == 1 { print $1 }')"
if [ -n "$adev" ] && diskutil erasevolume APFS pitapfs "$adev" >> "$log" 2>&1; then
	apfs=/Volumes/pitapfs
fi
fio_run() {
	rm -rf "$1/fio"
	mkdir -p "$1/fio"
	fio --name=w --directory="$1/fio" --size=256m --bs=4k --rw=randwrite --ioengine=sync --fsync=32 >> "$log" 2>&1
}
for _ in $(seq 1 "$RUNS"); do
	timed "fio 256 MiB random write, fsync each 32 (ms)" "RUNNER_TEMP" fio_run "$tmp"
	timed "fio 256 MiB random write, fsync each 32 (ms)" "RAM disk HFS+" fio_run "$ram"
	if [ -n "$apfs" ]; then
		timed "fio 256 MiB random write, fsync each 32 (ms)" "RAM disk APFS" fio_run "$apfs"
	fi
done
if [ -n "$adev" ]; then hdiutil detach "$adev" >> "$log" 2>&1 || true; fi

# Hygiene: the time of one sudo mdutil -a -i off (one run only).
timed "sudo mdutil -a -i off, one run (ms)" "hygiene" sudo -n mdutil -a -i off

"$PIT" undercut --revert >> "$log" 2>&1 || true
# The log file belongs to the user; only mdutil runs as root.
# shellcheck disable=SC2024
sudo -n mdutil -a -i on >> "$log" 2>&1 || true

# The table.
echo "| Workload | Case | p50 | p95 | Runs |"
echo "| --- | --- | ---: | ---: | ---: |"
cut -d'|' -f1,2 "$res" | awk '!seen[$0]++' | while IFS='|' read -r wl cs; do
	vals="$(awk -F'|' -v w="$wl" -v c="$cs" '$1 == w && $2 == c { print $3 }' "$res")"
	n="$(printf '%s\n' "$vals" | grep -c . || true)"
	if printf '%s\n' "$vals" | grep -q failed; then
		echo "| $wl | $cs | failed | failed | $n |"
		continue
	fi
	sorted="$(printf '%s\n' "$vals" | sort -n)"
	p50="$(printf '%s\n' "$sorted" | awk -v n="$n" 'NR == int((n + 1) / 2) { print }')"
	i95=$(( (n * 95 + 99) / 100 ))
	p95="$(printf '%s\n' "$sorted" | awk -v i="$i95" 'NR == i { print }')"
	echo "| $wl | $cs | $p50 | $p95 | $n |"
done
echo
echo "With 10 runs, p95 is the largest value. A tps row: a larger value is better."
echo "The log of the commands is in the log of the job step (stderr)."
tail -n 300 "$log" >&2
