#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Check the no-sync seccomp filter of pit end to end:
#
#   guard  Without the permit, pit undercut exec --seccomp starts the probe
#          with no filter and records skipped.
#   file   pit undercut --seccomp file writes the profile. A container with
#          --security-opt seccomp=$PIT_SECCOMP_PROFILE gets 0 from fsync.
#          Without the option, the container gets EBADF. The images are
#          alpine (musl) and debian (glibc).
#   exec   pit undercut exec --seccomp in the mode no_new_privs: the probe,
#          a child of the probe after execve, a filter inside a filter, and
#          go test -exec.
#   root   sudo pit undercut exec --seccomp in the mode root: sudo works
#          in the tree, and the probe gets 0.
#   summary  pit summary shows the rows seccomp and seccomp_profile.
#
# Usage: scripts/seccomp-e2e.sh PIT
# PIT is an absolute path. The host needs Linux on amd64 or arm64, Docker,
# Go, and sudo with no password. The probe module is testdata/seccomp-e2e.
set -euo pipefail

pit="$1"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'sudo rm -rf "$work" 2>/dev/null || rm -rf "$work"' EXIT

# The same environment on a workstation and in GitHub Actions: pit prints
# the variables as export lines, and the results go to a new folder.
# GITHUB_EVENT_NAME and GITHUB_EVENT_PATH go too: on a pull request from a
# fork, the fork guard sets the profile durable, and pit gives no permit.
unset GITHUB_ACTIONS GITHUB_ENV GITHUB_STEP_SUMMARY GITHUB_EVENT_NAME GITHUB_EVENT_PATH
unset PIT_SECCOMP PIT_SECCOMP_PROFILE
export PIT_DIR="$work/pit"
export PIT_RUNNER_EPHEMERAL=1

arch="$(uname -m)"
probe="$work/probe"

fail() {
	echo "seccomp-e2e: FAIL: $*" >&2
	exit 1
}

# need TEXT FILE: FILE must hold the line part TEXT.
need() {
	grep -qF -- "$1" "$2" || {
		cat "$2" >&2
		fail "no '$1' in the output"
	}
}

# count TEXT FILE: the number of lines of FILE that are equal to TEXT.
count() {
	grep -cxF -- "$1" "$2" || true
}

# nnp: the NoNewPrivs value of this shell (0 or 1).
nnp() {
	awk '/^NoNewPrivs:/ {print $2}' /proc/self/status
}

echo "== build the probe"
(cd "$root/testdata/seccomp-e2e" && CGO_ENABLED=0 go build -o "$probe" .)

echo "== guard: no permit"
"$pit" undercut exec --seccomp -- "$probe" >"$work/guard.out" 2>&1
cat "$work/guard.out"
need "skipped: seccomp: run pit undercut --seccomp file first" "$work/guard.out"
need "fsync_badfd=EBADF" "$work/guard.out"

echo "== undercut --seccomp file"
# The assignment keeps the exit code of pit for set -e; eval alone loses it.
vars="$("$pit" undercut --seccomp file --strict)"
eval "$vars"
[ "${PIT_SECCOMP:-}" = skip ] || fail "PIT_SECCOMP is '${PIT_SECCOMP:-}', not skip"
[ -n "${PIT_SECCOMP_PROFILE:-}" ] || fail "PIT_SECCOMP_PROFILE is not set"
[ -f "$PIT_SECCOMP_PROFILE" ] || fail "no file $PIT_SECCOMP_PROFILE"

echo "== file: containers"
for image in alpine:3.22 debian:13-slim; do
	out="$(docker run --rm -v "$probe:/probe:ro" "$image" /probe)"
	echo "$image, default profile: $out"
	[ "$out" = "fsync_badfd=EBADF" ] || fail "$image with the default profile: $out"
	out="$(docker run --rm --security-opt "seccomp=$PIT_SECCOMP_PROFILE" -v "$probe:/probe:ro" "$image" /probe)"
	echo "$image, pit profile: $out"
	[ "$out" = "fsync_badfd=0" ] || fail "$image with the pit profile: $out"
done

# Spec 4.3: the mode no_new_privs comes from the EACCES path (prctl, then
# a second seccomp call) only when NO_NEW_PRIVS is 0 before. The mode
# root needs the same.
[ "$(nnp)" = 0 ] || fail "NoNewPrivs is $(nnp) in this shell; the modes are not the ones that this script checks"

echo "== exec: mode no_new_privs"
"$pit" undercut exec --seccomp -- "$probe" child >"$work/exec.out" 2>&1
cat "$work/exec.out"
need "applied: seccomp filter, $arch, no_new_privs" "$work/exec.out"
n="$(count "fsync_badfd=0" "$work/exec.out")"
[ "$n" = 2 ] || fail "fsync_badfd=0 is in $n lines, not 2"

# Spec 4.6: in the mode no_new_privs, sudo fails in the tree.
if "$pit" undercut exec --seccomp -- sudo -n true >"$work/nnp-sudo.out" 2>&1; then
	cat "$work/nnp-sudo.out" >&2
	fail "sudo works in the mode no_new_privs"
fi
echo "sudo fails in the mode no_new_privs, as expected"

echo "== exec: a filter inside a filter"
# The inner pit runs under the filter of the outer pit. Both install a
# filter, and the probe starts.
"$pit" undercut exec --seccomp -- "$pit" undercut exec --seccomp -- "$probe" >"$work/nested.out" 2>&1
cat "$work/nested.out"
n="$(grep -cF -- "applied: seccomp filter, $arch, " "$work/nested.out" || true)"
[ "$n" = 2 ] || fail "the applied line of the filter is in $n lines, not 2"
need "fsync_badfd=0" "$work/nested.out"

echo "== exec: go test -exec"
(cd "$root/testdata/seccomp-e2e" && go test -count=1 -exec "$pit undercut exec --seccomp --" ./...)
if (cd "$root/testdata/seccomp-e2e" && go test -count=1 ./...) >"$work/nofilter.out" 2>&1; then
	cat "$work/nofilter.out" >&2
	fail "go test passes without the filter"
fi
echo "go test without the filter fails, as expected"

echo "== root: mode root"
# --preserve-env with a list keeps PIT_DIR and the permit. sudo-rs
# (ubuntu-26.04) ignores sudo -E; both sudo and sudo-rs accept the list. As root, sudo also works under
# NO_NEW_PRIVS. The word "root" in the applied line shows the mode root.
# shellcheck disable=SC2016,SC2024 # $1 expands in the inner shell; this user writes the output file.
sudo --preserve-env=PIT_DIR,PIT_NOSYNC_LIB,PIT_SECCOMP,PIT_SECCOMP_PROFILE,NOSYNC_MODE,NOSYNC_DIR,NOSYNC_INHERIT,LD_PRELOAD "$pit" undercut exec --seccomp -- sh -c 'sudo true && "$1"' sh "$probe" >"$work/root.out" 2>&1 ||
	{
		cat "$work/root.out" >&2
		fail "sudo pit undercut exec --seccomp did not exit with 0"
	}
cat "$work/root.out"
need "applied: seccomp filter, $arch, root" "$work/root.out"
need "fsync_badfd=0" "$work/root.out"

echo "== summary"
"$pit" summary >"$work/summary.out"
cat "$work/summary.out"
need "| seccomp | applied |" "$work/summary.out"
need "| seccomp_profile | applied |" "$work/summary.out"

echo "seccomp-e2e: PASS ($arch)"
