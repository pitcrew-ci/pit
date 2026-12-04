#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
#
# End-to-end checks of pit on a GitHub macOS runner. Usage:
#
#   bash scripts/macos-e2e.sh PIT
#
# Each check prints "ok - NAME" or "FAIL - NAME". A "DETAIL" block prints
# raw command output for the report (no pass or fail). The script exits 1
# at the end when a check failed. Bash 3.2 and BSD tools only.
#
# The script changes the host (RAM disk, Spotlight). Run it on a runner
# that ends with the job.

set -euo pipefail

PIT="$1"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp="${RUNNER_TEMP:?RUNNER_TEMP is not set}/pit-e2e"
envfile="${GITHUB_ENV:?GITHUB_ENV is not set}"
rm -rf "$tmp"
mkdir -p "$tmp"

fails=0
ok() { echo "ok - $1"; }
bad() {
	echo "FAIL - $1"
	if [ $# -gt 1 ]; then printf '%s\n' "$2" | sed 's/^/    /'; fi
	fails=$((fails + 1))
}
detail() {
	echo "--- DETAIL: $1"
	shift
	"$@" 2>&1 || echo "(exit $?)"
	echo "--- END"
}
# envval NAME: the last value of NAME in the GITHUB_ENV file.
envval() { sed -n "s/^$1=//p" "$envfile" | tail -n 1; }
recs() {
	local f
	for f in "$NOSYNC_DIR"/*.rec; do
		if [ -e "$f" ]; then basename "$f"; fi
	done | sort
}
newrecs() { recs | comm -13 "$1" -; }
now_ms() { perl -MTime::HiRes=time -e 'printf "%d\n", time() * 1000'; }

# 1b. The host.
detail "csrutil status" csrutil status
detail "sw_vers -productVersion" sw_vers -productVersion
detail "uname -m" uname -m
detail "sysctl -n hw.memsize" sysctl -n hw.memsize
detail "mdutil -s -a (before)" mdutil -s -a
detail "mdutil -s /System/Volumes/Data (before)" mdutil -s /System/Volumes/Data
spot_before="$(mdutil -s / 2>&1 || true)"

# 1. pit undercut.
t0=$(now_ms)
rc=0
out="$("$PIT" undercut --profile fast --nosync count --tmpfs /tmp/pit-ram:256m --hygiene --strict 2>&1)" || rc=$?
t1=$(now_ms)
echo "$out"
echo "pit undercut took $((t1 - t0)) ms"
if [ "$rc" -eq 0 ] && printf '%s\n' "$out" | grep -q 'nosync applied'; then
	ok "undercut exits 0 and the load self-test passed"
else
	bad "undercut exits 0 and the load self-test passed (exit $rc)" "$(printf '%s\n' "$out" | grep 'nosync' || true)"
fi
PIT_NOSYNC_LIB="$(envval PIT_NOSYNC_LIB)"
NOSYNC_MODE="$(envval NOSYNC_MODE)"
NOSYNC_DIR="$(envval NOSYNC_DIR)"
export PIT_NOSYNC_LIB NOSYNC_MODE NOSYNC_DIR
echo "PIT_NOSYNC_LIB=$PIT_NOSYNC_LIB NOSYNC_MODE=$NOSYNC_MODE NOSYNC_DIR=$NOSYNC_DIR"

# 2. The RAM disk.
detail "mount (pit-ram)" sh -c "mount | grep pit-ram"
pitdev="$(mount | awk '/ on (\/private)?\/tmp\/pit-ram \(/ { print $1; exit }')"
if [ -n "$pitdev" ]; then
	rawdev="/dev/r${pitdev#/dev/}"
	detail "HFS+ volume header of $rawdev (mounted, bytes 1024 to 1055)" sh -c "dd if=$rawdev bs=4096 count=1 2>/dev/null | od -A d -t x1 -j 1024 -N 32"
fi
detail "hdiutil info" hdiutil info
if mount | grep -Eq ' on (/private)?/tmp/pit-ram \(hfs'; then
	ok "RAM disk mounted with hfs"
else
	bad "RAM disk mounted with hfs" "$(mount)"
fi
ram_count() { hdiutil info | grep -c '^image-path *: *ram://' || true; }
n1=$(ram_count)
# Review item 13: a second call makes no second RAM disk.
rc=0
out="$("$PIT" undercut --profile fast --nosync off --tmpfs /tmp/pit-ram:256m --strict 2>&1)" || rc=$?
echo "$out"
n2=$(ram_count)
if [ "$rc" -eq 0 ] && [ "$n1" = "$n2" ] && printf '%s\n' "$out" | grep -q 'already a RAM disk'; then
	ok "second --tmpfs call makes no second RAM disk ($n1 RAM images)"
else
	bad "second --tmpfs call makes no second RAM disk (exit $rc, $n1 then $n2 RAM images)" "$out"
fi
detail "mount (pit-ram, after the second call)" sh -c "mount | grep pit-ram"

# Review items 10, 11, 12: the raw texts of the RAM disk commands, on a
# second RAM disk that pit does not own.
att="$(hdiutil attach -nomount ram://2048 2>&1 || true)"
echo "--- DETAIL: hdiutil attach -nomount ram://2048 (od -c)"
printf '%s' "$att" | od -c | head -n 5
echo "--- END"
dev="$(printf '%s\n' "$att" | awk 'NR == 1 { print $1 }')"
if printf '%s\n' "$dev" | grep -Eq '^/dev/disk[0-9]+$'; then
	detail "newfs_hfs without sudo" newfs_hfs -v pitcheck "$dev"
	mkdir -p "$tmp/m"
	if sudo -n mount -t hfs -o noatime,nobrowse "$dev" "$tmp/m"; then
		detail "hdiutil detach without sudo, mounted by root" hdiutil detach "$dev"
		# A RAM disk that pit did not make: pit must not take it (review I1).
		rc=0
		out="$("$PIT" undercut --profile fast --nosync off --tmpfs "$tmp/m:1m" --strict 2>&1)" || rc=$?
		if printf '%s\n' "$out" | grep -q 'already a mount point; pit does not mount on it'; then
			ok "pit refuses a RAM disk that it did not make"
		else
			bad "pit refuses a RAM disk that it did not make (exit $rc)" "$out"
		fi
		if mount | grep -q "^$dev on"; then
			sudo -n umount "$tmp/m" || true
			detail "hdiutil detach without sudo after sudo umount" hdiutil detach "$dev"
		fi
	fi
	if mount | grep -q "^$dev on"; then sudo -n umount "$tmp/m" || true; fi
	if hdiutil info | grep -q "^$dev"; then hdiutil detach "$dev" >/dev/null 2>&1 || sudo -n hdiutil detach "$dev" || true; fi
else
	bad "hdiutil attach prints a device first" "$att"
fi

# 3. Spotlight.
detail "mdutil -s -a (after)" mdutil -s -a
if mdutil -s / 2>&1 | grep -q 'Indexing enabled'; then
	bad "Spotlight indexing is off on /" "$(mdutil -s / 2>&1)"
else
	ok "Spotlight indexing is off on /"
fi
if mdutil -s -a 2>&1 | grep -q '^/System/Volumes/Preboot:'; then
	if mdutil -s /System/Volumes/Preboot 2>&1 | grep -q 'Indexing enabled'; then
		ok "hygiene leaves Spotlight indexing on /System/Volumes/Preboot"
	else
		bad "hygiene leaves Spotlight indexing on /System/Volumes/Preboot" "$(mdutil -s /System/Volumes/Preboot 2>&1)"
	fi
fi

# 4. No DYLD_ text in the env file.
if grep -q 'DYLD_' "$envfile"; then
	bad "GITHUB_ENV holds no DYLD_ text" "$(grep 'DYLD_' "$envfile")"
else
	ok "GITHUB_ENV holds no DYLD_ text"
fi

# 5. One program with the library.
clang -O2 -Wall -o "$tmp/synctest" "$root/testdata/macos/synctest.c"
recs > "$tmp/r0"
rc=0
out="$("$PIT" undercut exec -- "$tmp/synctest" all "$tmp/a.dat" 2>&1)" || rc=$?
echo "$out"
new="$(newrecs "$tmp/r0")"
if [ "$rc" -eq 0 ] && [ "$(printf '%s\n' "$new" | grep -c '\.rec$')" -eq 1 ] &&
	grep -Eq '^fullfsync 0*1 ' "$NOSYNC_DIR/$new"; then
	ok "exec synctest all gives one record with fullfsync 1"
else
	bad "exec synctest all gives one record with fullfsync 1 (exit $rc)" "$new $(cat "$NOSYNC_DIR/$new" 2>/dev/null || true)"
fi

# 6, 6b. System programs and scripts start without the library.
printf '#!/usr/bin/env bash\nexit 0\n' > "$tmp/envscript"
chmod 755 "$tmp/envscript"
check_skip() {
	rc=0
	out="$("$PIT" undercut exec -- "$@" 2>&1)" || rc=$?
	if [ "$rc" -eq 0 ] && printf '%s\n' "$out" | grep -q 'exec: skipped'; then
		ok "exec $* starts without the library"
	else
		bad "exec $* starts without the library (exit $rc)" "$out"
	fi
}
check_skip /bin/sync
check_skip /bin/sh -c 'exit 0'
check_skip /usr/bin/env true
check_skip "$tmp/envscript"

# 6c. The children of a wrapped program do not get the library.
recs > "$tmp/r1"
rc=0
out="$("$PIT" undercut exec -- "$tmp/synctest" spawn "$tmp/s.dat" 2>&1)" || rc=$?
echo "$out"
n="$(newrecs "$tmp/r1" | grep -c '\.rec$' || true)"
if [ "$rc" -eq 0 ] && printf '%s\n' "$out" | grep -q 'system=0 child=0' && [ "$n" -eq 1 ]; then
	ok "exec synctest spawn: children run and make no record"
else
	bad "exec synctest spawn: children run and make no record (exit $rc, $n new records)" "$out"
fi

# 6d. Nothing job-wide.
if bash -c env | grep -q '^DYLD_'; then
	bad "a new shell has no DYLD_ variable" "$(bash -c env | grep '^DYLD_')"
else
	ok "a new shell has no DYLD_ variable"
fi

# Review item 15: the exit code of the program passes through.
rc=0
"$PIT" undercut exec -- /bin/sh -c 'exit 7' >/dev/null 2>&1 || rc=$?
rc2=0
"$PIT" undercut exec -- "$tmp/synctest" >/dev/null 2>&1 || rc2=$?
if [ "$rc" -eq 7 ] && [ "$rc2" -eq 2 ]; then
	ok "exec passes the exit code through (7 without and 2 with the library)"
else
	bad "exec passes the exit code through" "sh: $rc (want 7), synctest: $rc2 (want 2)"
fi

# 6e. A launcher, with and without --inherit (review item 16).
py="$(command -v python3 || true)"
case "$py" in
"" | /usr/bin/* | /bin/*)
	echo "skip - 6e: no python3 outside the system folders ($py)"
	;;
*)
	detail "python3 resolved path (review item 7)" python3 -c 'import os, sys; print(os.path.realpath(sys.argv[1]))' "$py"
	code="import os, subprocess, sys
f = open(sys.argv[1], 'w'); f.write('x'); f.flush(); os.fsync(f.fileno()); f.close()
sys.exit(subprocess.call('exit 0', shell=True))"
	recs > "$tmp/r2"
	rc=0
	out="$("$PIT" undercut exec --inherit -- "$py" -c "$code" "$tmp/p1.dat" 2>&1)" || rc=$?
	n="$(newrecs "$tmp/r2" | grep -c '\.rec$' || true)"
	if [ "$rc" -eq 0 ] && [ "$n" -eq 1 ]; then
		ok "exec --inherit python3 gives one record"
	else
		bad "exec --inherit python3 gives one record (exit $rc, $n new records)" "$out"
	fi
	recs > "$tmp/r3"
	rc=0
	out="$("$PIT" undercut exec -- "$py" -c "$code" "$tmp/p2.dat" 2>&1)" || rc=$?
	n="$(newrecs "$tmp/r3" | grep -c '\.rec$' || true)"
	if [ "$rc" -eq 0 ] && [ "$n" -eq 0 ] && printf '%s\n' "$out" | grep -q 'is a launcher'; then
		ok "exec python3 without --inherit: no record and the launcher message"
	else
		bad "exec python3 without --inherit: no record and the launcher message (exit $rc, $n new records)" "$out"
	fi
	;;
esac

# Review item 8: go test -exec with a test binary in $TMPDIR.
mkdir -p "$tmp/gomod"
cat > "$tmp/gomod/go.mod" <<'EOF'
module pitcheck

go 1.21
EOF
cat > "$tmp/gomod/sync_test.go" <<'EOF'
package pitcheck

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSync(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("x")
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}
EOF
recs > "$tmp/r4"
rc=0
out="$(cd "$tmp/gomod" && go test -count=1 -exec "$PIT undercut exec --" ./... 2>&1)" || rc=$?
echo "$out"
n="$(newrecs "$tmp/r4" | grep -c '\.rec$' || true)"
# go test hides the stderr of a test binary that passes, so count records.
if [ "$rc" -eq 0 ] && [ "$n" -ge 1 ]; then
	ok "go test -exec: the test binary gets the library ($n records)"
else
	bad "go test -exec: the test binary gets the library (exit $rc, $n records)" "$out"
fi

# 7 and review items 1 to 6: raw texts for the parser fixtures.
gobin=""
if (cd "$tmp/gomod" && go test -c -o "$tmp/pitcheck.test" .) >/dev/null 2>&1; then gobin="$tmp/pitcheck.test"; fi
for p in "$(command -v node || true)" "$py" "$(command -v git || true)" "$(command -v postgres || true)" \
	"$(command -v go || true)" /Library/Developer/CommandLineTools/usr/bin/python3 /usr/bin/xcrun "$tmp/synctest"; do
	if [ -z "$p" ] || [ ! -e "$p" ]; then continue; fi
	detail "codesign -d --verbose=4 $p" sh -c "codesign -d --verbose=4 '$p' 2>&1 | head -n 20"
	detail "codesign -d --entitlements - --xml $p" codesign -d --entitlements - --xml "$p"
	detail "lipo -archs $p" lipo -archs "$p"
done
for p in /bin/sh /usr/bin/env /bin/bash $gobin; do
	detail "lipo -archs $p" lipo -archs "$p"
done
detail "pit inject check verdicts (review item 4)" "$PIT" undercut --profile fast --nosync count \
	--check-bin node --check-bin python3 --check-bin postgres --check-bin git --check-bin go \
	--check-bin /Library/Developer/CommandLineTools/usr/bin/python3 --check-bin /usr/bin/xcrun --check-bin bash

# Review item 5: a hardened program (node of the image) through exec.
if nodebin="$(command -v node)"; then
	recs > "$tmp/r5"
	detail "exec node (review item 5)" "$PIT" undercut exec -- "$nodebin" -e \
		"const fs=require('fs');const fd=fs.openSync(process.argv[1],'w');fs.writeSync(fd,'x');fs.fsyncSync(fd)" "$tmp/n.dat"
	echo "node: $(newrecs "$tmp/r5" | grep -c '\.rec$' || true) new records"
fi

# 8. pit telemetry.
rc=0
out="$("$PIT" telemetry --strict 2>&1)" || rc=$?
results="$RUNNER_TEMP/pitcrew/results.otlp.jsonl"
host="$(scutil --get LocalHostName 2>/dev/null || true)"
if [ "$rc" -eq 0 ] && grep -q '"macos' "$results" && grep -q 'sip_status' "$results" &&
	! grep -q '/Users/' "$results" && { [ -z "$host" ] || ! grep -q "$host" "$results"; }; then
	ok "telemetry: the macos section, no home path, no host name"
else
	bad "telemetry: the macos section, no home path, no host name (exit $rc)" "$out"
fi

# 9. pit summary.
rc=0
out="$(env -u GITHUB_STEP_SUMMARY "$PIT" summary 2>&1)" || rc=$?
echo "$out"
# The table has one row for each program, not for each call kind.
if [ "$rc" -eq 0 ] && printf '%s\n' "$out" | grep -q '^| synctest | '; then
	ok "summary shows the sync calls of synctest"
else
	bad "summary shows the sync calls of synctest (exit $rc)" "$out"
fi

# 10. Revert: the RAM disk goes, Spotlight comes back.
rc=0
out="$("$PIT" undercut --revert 2>&1)" || rc=$?
echo "$out"
if [ "$rc" -eq 0 ] && ! mount | grep -q 'pit-ram' && { [ -z "$pitdev" ] || ! hdiutil info | grep -q "^${pitdev}[[:space:]]"; }; then
	ok "revert unmounts and detaches the RAM disk ($pitdev)"
else
	bad "revert unmounts and detaches the RAM disk (exit $rc)" "$(mount | grep pit-ram || true)"
fi
detail "mdutil -s -a (after revert)" mdutil -s -a
if printf '%s\n' "$spot_before" | grep -q 'Indexing enabled'; then
	if mdutil -s / 2>&1 | grep -q 'Indexing enabled'; then
		ok "revert starts Spotlight indexing again on /"
	else
		bad "revert starts Spotlight indexing again on /" "$(mdutil -s / 2>&1)"
	fi
fi
rc=0
"$PIT" undercut --revert || rc=$?
if [ "$rc" -eq 0 ]; then ok "a second revert exits 0"; else bad "a second revert exits 0 (exit $rc)"; fi

if [ "$fails" -gt 0 ]; then
	echo "$fails check(s) failed"
	exit 1
fi
echo "all checks passed"
