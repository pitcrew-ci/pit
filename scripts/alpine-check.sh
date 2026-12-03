#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Check pit on Alpine (musl). The script needs a pit binary (the first
# argument), python3 and network access. It runs the count flow and the skip
# flow, then the telemetry flow. It exits 1 when a check fails.
set -eu

pit=${1:?usage: alpine-check.sh PIT_BINARY}
work=$(mktemp -d)
export HOME="$work/home"
mkdir -p "$HOME"
# The container ends with the job. Allow the nosync skip mode.
export PIT_RUNNER_EPHEMERAL=1
# In GitHub Actions, pit writes the variables to GITHUB_ENV. This script
# tests the eval flow, which prints export lines. Do not use GITHUB_ENV.
unset GITHUB_ENV GITHUB_PATH

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

# A dynamically linked musl program that calls fsync 200 times.
fsync_loop() {
  python3 -c '
import os
f = open(os.environ["FSYNC_FILE"], "w")
for i in range(200):
    f.write("x")
    f.flush()
    os.fsync(f.fileno())
'
}

echo "libc loader of /bin/sh:"
ls -l /bin/sh
ls /lib/ld-musl-*.so.1

echo "== count mode"
(
  eval "$("$pit" undercut --nosync count)"
  [ -n "${LD_PRELOAD:-}" ] || fail "LD_PRELOAD is empty"
  case "$LD_PRELOAD" in
    *libnosync-musl-*) ;;
    *) fail "LD_PRELOAD is not a musl library: $LD_PRELOAD" ;;
  esac
  FSYNC_FILE="$work/count.dat" fsync_loop
  "$pit" summary > "$work/count.md"
)
cat "$work/count.md"
grep -q '^| python3 | 200 |' "$work/count.md" || fail "count mode: expected 200 python3 calls"

echo "== skip mode"
(
  eval "$("$pit" undercut --nosync skip)"
  FSYNC_FILE="$work/skip.dat" fsync_loop
  "$pit" summary > "$work/skip.md"
)
cat "$work/skip.md"
grep -q 'mode skip' "$work/skip.md" || fail "skip mode: the summary does not show mode skip"
grep -q '^| python3 | 200 |' "$work/skip.md" || fail "skip mode: expected 200 python3 calls"

echo "== telemetry without bash"
if command -v bash > /dev/null 2>&1; then
  echo "bash is present: skip this check"
else
  out=$("$pit" telemetry 2>&1 || true)
  echo "$out"
  case "$out" in
    *bash*) ;;
    *) fail "telemetry without bash: the message does not name bash" ;;
  esac
fi

echo "== telemetry with bash"
apk add --no-cache bash > /dev/null
"$pit" telemetry --strict
echo "alpine checks passed"
