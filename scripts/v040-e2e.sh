#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Check "pit undercut stable-mtime" and "pit garage prepull" with a real
# git checkout and real image pulls.
#
# Usage: scripts/v040-e2e.sh PIT REPO [PHASE]
#   PIT   the absolute path of the pit binary
#   REPO  a git checkout of this repository
#   PHASE all (default), stable-mtime, prepull-start or prepull-wait
#
# The phases prepull-start and prepull-wait run in two calls, for two steps
# of a job. They need the environment variable PIT_E2E_WORK: a folder that
# both calls use. The check in prepull-wait proves that the pull process
# stays alive after the step that started it ends: prepull-start records that
# the worker is alive at its end, and prepull-wait needs that record. The
# phase all (PIT_E2E_WORK is ignored there) runs the
# phases one after the other in one call.
#
# Linux only (GNU stat). The host needs git and, for the prepull checks,
# docker and a network.
set -euo pipefail

PIT="${1:?usage: v040-e2e.sh PIT REPO [PHASE]}"
REPO="${2:?usage: v040-e2e.sh PIT REPO [PHASE]}"
phase="${3:-all}"
BASE=946684800
# A multi-arch image of some 100 MB: the pull is still running when the step
# that starts it ends.
good=postgres:17.2-alpine
bad=registry.invalid/pit/none:1

case "$phase" in
all | stable-mtime | prepull-start | prepull-wait) ;;
*)
	echo "unknown phase: $phase" >&2
	exit 2
	;;
esac

if [ "$phase" = all ] || [ -z "${PIT_E2E_WORK:-}" ]; then
	if [ "$phase" = prepull-wait ] || [ "$phase" = prepull-start ]; then
		echo "phase $phase needs PIT_E2E_WORK" >&2
		exit 2
	fi
	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
else
	work="$PIT_E2E_WORK"
	mkdir -p "$work"
fi
export PIT_DIR="$work/pit"

ok() { echo "ok: $1"; }
fail() {
	echo "FAIL: $1" >&2
	exit 1
}

stable_mtime() {
	rm -rf "$work/src"
	git clone -q --no-hardlinks "$REPO" "$work/src"
	local src="$work/src" id t1 t2 t3

	# 1
	"$PIT" undercut stable-mtime "$src" 2> "$work/err.txt" || fail "stable-mtime exit code $?"
	grep -q "stable_mtime applied: blob: " "$work/err.txt" || {
		cat "$work/err.txt" >&2
		fail "no applied line"
	}
	ok "stable-mtime exits 0 and reports applied"

	# 2
	id=$(git -C "$src" ls-files -s go.mod | awk '{print $2}')
	t1=$(stat -c %Y "$src/go.mod")
	[ "$t1" = "$((BASE + 16#${id:0:7}))" ] || fail "go.mod time $t1, want $((BASE + 16#${id:0:7}))"
	ok "go.mod time comes from the blob id"

	# 3
	t2=$(stat -c %Y "$src/internal")
	[ "$t2" = "$BASE" ] || fail "internal time $t2, want $BASE"
	ok "a folder gets the base time"

	# 4
	[ -z "$(git -C "$src" status --porcelain)" ] || fail "git status is not clean"
	ok "git status is clean"

	# 5
	"$PIT" undercut stable-mtime "$src" 2> "$work/err.txt" || {
		cat "$work/err.txt" >&2
		fail "second run failed"
	}
	[ "$(stat -c %Y "$src/go.mod")" = "$t1" ] || fail "second run changed the go.mod time"
	ok "a second run gives the same time"

	# 6
	local g=(git -C "$src" -c user.name=e2e -c user.email=e2e@example.invalid)
	printf 'aa' > "$src/same-size.txt"
	"${g[@]}" add same-size.txt
	"${g[@]}" commit -q -m "add same-size.txt"
	"$PIT" undercut stable-mtime "$src" 2> /dev/null || fail "run before the change failed"
	t2=$(stat -c %Y "$src/same-size.txt")
	printf 'bb' > "$src/same-size.txt"
	"${g[@]}" commit -q -a -m "change same-size.txt"
	"$PIT" undercut stable-mtime "$src" 2> /dev/null || fail "run after the change failed"
	t3=$(stat -c %Y "$src/same-size.txt")
	[ "$t2" != "$t3" ] || fail "same-size.txt time did not change ($t2)"
	ok "new content with the same size gives a new time"

	# 7
	"$PIT" undercut stable-mtime --time fixed "$src" 2> "$work/err.txt" || fail "--time fixed exit code $?"
	grep -q "stable_mtime warning" "$work/err.txt" || fail "no warning with --time fixed"
	[ "$(stat -c %Y "$src/go.mod")" = "$BASE" ] || fail "go.mod time is not the base time with --time fixed"
	ok "--time fixed warns and sets the base time"

	# 8
	local empty rc=0
	empty=$(mktemp -d)
	"$PIT" undercut stable-mtime "$empty" 2> "$work/err.txt" || fail "empty folder: exit code $?"
	grep -q "is empty; run this step after the checkout" "$work/err.txt" || fail "no empty-folder message"
	"$PIT" undercut stable-mtime --strict "$empty" 2> /dev/null || rc=$?
	rmdir "$empty"
	[ "$rc" = 1 ] || fail "--strict on an empty folder: exit code $rc, want 1"
	ok "an empty folder skips, and --strict exits 1"

	# 9
	grep -q stable_mtime "$PIT_DIR/results.otlp.jsonl" || fail "no stable_mtime record in the results file"
	ok "the results file has a stable_mtime record"
}

prepull_start() {
	command -v docker > /dev/null || fail "docker is not available"
	local start took pidfile pid
	# 10
	docker rmi -f "$good" > /dev/null 2>&1 || true
	if docker image inspect "$good" > /dev/null 2>&1; then
		fail "$good is still in the local cache"
	fi
	ok "the test image is not in the local cache"

	# 11: no redirect, as in a step of a user. The worker must not keep the
	# stdout and stderr of this step.
	start=$(date +%s)
	"$PIT" garage prepull "$good" "$bad" || fail "prepull exit code $?"
	took=$(($(date +%s) - start))
	[ "$took" -lt 5 ] || fail "prepull took $took s, want less than 5 s"
	ok "prepull returns after $took s"

	# 11b: the worker is alive now, so the pull is still running when this
	# step ends. The later step proves that the worker outlives the step.
	pidfile=$(find "$PIT_DIR/prepull" -name '*.pid' | head -n 1)
	[ -n "$pidfile" ] || fail "no pid file of the worker in $PIT_DIR/prepull"
	pid=$(tr -d '[:space:]' < "$pidfile")
	kill -0 "$pid" 2> /dev/null || fail "the worker (pid $pid) is not alive at the end of the start phase"
	[ ! -e "${pidfile%.pid}.done" ] || fail "the worker finished before the end of the start phase"
	echo "$pid" > "$work/worker-alive-at-start"
	ok "the worker (pid $pid) is alive at the end of the start phase"
}

prepull_wait() {
	command -v docker > /dev/null || fail "docker is not available"
	# 12
	[ -s "$work/worker-alive-at-start" ] || fail "prepull-start did not record a live worker"
	"$PIT" garage prepull --wait 2>&1 | tee "$work/wait.log" || fail "prepull --wait exit code $?"
	grep -q "pit garage: $good applied: " "$work/wait.log" || fail "no applied line for $good"
	grep -q "pit garage: $bad failed: " "$work/wait.log" || fail "no failed line for $bad"
	ok "prepull --wait reports one result for each image"

	# 13
	docker image inspect "$good" > /dev/null || fail "$good is not in the local cache"
	ok "the pulled image is in the local cache"

	# 14
	local n
	n=$(find "$PIT_DIR/prepull" -name '*.log' | wc -l)
	[ "$n" = 2 ] || fail "$n pull logs, want 2"
	ok "there is one pull log for each image"

	# 15
	"$PIT" garage prepull --compose "$work/none.yaml" 2> "$work/err.txt" || fail "--compose exit code $?"
	grep -q "prepull skipped: cannot read the images" "$work/err.txt" || fail "no skip line for a missing compose file"
	ok "a missing compose file skips"
}

case "$phase" in
all)
	stable_mtime
	prepull_start
	prepull_wait
	;;
stable-mtime) stable_mtime ;;
prepull-start) prepull_start ;;
prepull-wait) prepull_wait ;;
esac
