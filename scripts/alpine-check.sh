#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Check pit on Alpine (musl). The script needs a pit binary (the first
# argument), python3 and network access. It runs the count flow, the skip
# flow and the telemetry flow. It exits 1 when a check fails.
#
# The skip check uses fsync on a pipe. The kernel returns EINVAL for this
# call. In skip mode libnosync returns success without the call. The result
# does not depend on the speed of the disk.
set -eu

pit=${1:?usage: alpine-check.sh PIT_BINARY}
work=$(mktemp -d)
# The container ends with the job. Allow the nosync skip mode.
export PIT_RUNNER_EPHEMERAL=1
# In GitHub Actions, pit writes the variables to GITHUB_ENV and the summary to
# GITHUB_STEP_SUMMARY. This script tests the eval flow, which prints export
# lines. Do not use these files.
unset GITHUB_ENV GITHUB_PATH GITHUB_STEP_SUMMARY

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

# A dynamically linked musl program. It calls fsync 200 times on a file and
# one time on a pipe. It prints the result of the pipe call.
fsync_loop() {
  python3 -c '
import os
f = open(os.environ["FSYNC_FILE"], "w")
for i in range(199):
    f.write("x")
    f.flush()
    os.fsync(f.fileno())
r, w = os.pipe()
try:
    os.fsync(w)
    print("pipe-fsync: ok")
except OSError as e:
    print("pipe-fsync: errno", e.errno)
'
}

# check_mode MODE EXPECTED_PIPE_RESULT
check_mode() {
  mode=$1
  expect=$2
  echo "== $mode mode"
  # Use one fresh home folder and one fresh temp folder for each mode. pit
  # keeps the counters there. On GitHub, pit uses RUNNER_TEMP.
  HOME="$work/home-$mode"
  RUNNER_TEMP="$work/temp-$mode"
  export HOME RUNNER_TEMP
  mkdir -p "$HOME" "$RUNNER_TEMP"
  (
    eval "$("$pit" undercut --nosync "$mode")"
    case "${LD_PRELOAD:-}" in
      *libnosync-musl-*) ;;
      *) fail "$mode: LD_PRELOAD is not a musl library: ${LD_PRELOAD:-empty}" ;;
    esac
    FSYNC_FILE="$work/$mode.dat" fsync_loop > "$work/$mode.out"
    "$pit" summary > "$work/$mode.md"
  )
  cat "$work/$mode.out" "$work/$mode.md"
  grep -q "^pipe-fsync: $expect\$" "$work/$mode.out" || fail "$mode: expected pipe-fsync: $expect"
  grep -q "mode $mode," "$work/$mode.md" || fail "$mode: the summary does not show mode $mode"
  grep -q '^| python3 | 200 |' "$work/$mode.md" || fail "$mode: expected 200 python3 calls"
}

echo "libc loader of /bin/sh:"
ls -l /bin/sh
ls /lib/ld-musl-*.so.1

check_mode count "errno 22"
check_mode skip ok

echo "== telemetry without bash"
# The probe runs with /bin/sh (busybox ash). It needs no bash. The pinned
# probe tag decides whether the probe itself runs under ash. A probe older
# than the POSIX sh port needs bash. The check here is that pit does not ask
# for bash, and that it uses /bin/sh.
if command -v bash > /dev/null 2>&1; then
  echo "bash is present: skip this check"
else
  out=$("$pit" telemetry 2>&1 || true)
  echo "$out"
  case "$out" in
    *"needs bash"* | *"apk add bash"*) fail "telemetry without bash: pit still asks for bash" ;;
    *'executable file not found'*) fail "telemetry without bash: pit did not find a shell" ;;
  esac
fi

echo "== telemetry with bash"
apk add --no-cache bash > /dev/null
"$pit" telemetry --strict
echo "alpine checks passed"
