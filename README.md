<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/brand/banner-dark.svg">
  <img src=".github/brand/banner.svg" alt="PitCrew pit" width="100%">
</picture>

# pit

pit makes CI jobs faster and records what it did. It is one static binary. It works in any CI system or shell. See
[Other CI systems](https://pitcrew-ci.dev/start/other-ci/).
It writes all results as OpenTelemetry (OTLP) data.

pit is part of PitCrew. Docs: <https://pitcrew-ci.dev>.

## Install

Use one of these ways.

- Download a release archive from
  <https://github.com/pitcrew-ci/pit/releases>. The names are
  `pit_<version>_<linux|darwin|windows>_<amd64|arm64>.tar.gz` (`.zip` for
  Windows). The file `checksums.txt` has the SHA-256 sums.
- Run `brew install --cask pitcrew-ci/tap/pit` (macOS and Linux).
- Run `go install github.com/pitcrew-ci/pit/cmd/pit@latest`.
- Use the image `ghcr.io/pitcrew-ci/pit:<version>` (or `:latest`). It
  supports `linux/amd64` and `linux/arm64`.

## macOS

On macOS, pit makes these changes:

- `pit undercut` downloads the macOS libnosync and runs a load self-test. It
  writes `PIT_NOSYNC_LIB`, `NOSYNC_MODE` and `NOSYNC_DIR`. It never writes
  `DYLD_INSERT_LIBRARIES` for the job, because some system programs stop with
  it on Apple silicon.
- `pit undercut exec -- COMMAND` starts one program with the library, for
  example `postgres` or a Go test binary
  (`go test -exec "pit undercut exec --" ./...`). The programs that it starts
  do not get the library.
- `--tmpfs DIR:SIZE` makes a RAM disk. `--hygiene` stops Spotlight indexing.
- `pit garage preset NAME --format brew` starts a database with Homebrew,
  with the CI settings in its config file.

### Limits on macOS

1. No job-wide mode. pit does not set `DYLD_INSERT_LIBRARIES` for the job.
   Only a program that you start with `pit undercut exec` gets the library.
2. System programs and `arm64e` programs do not get the library. pit starts
   a program in `/usr`, `/bin`, `/sbin` or `/System`, and a script with such
   an interpreter, without the library. The reason: on Apple silicon some of
   these programs stop with exit code 134 when they get the library
   (`/bin/sync` and `/usr/bin/env`; `/bin/sh` on macOS 15). They are `arm64e`
   programs, and the library has no `arm64e` part. This is the probable
   cause, not a proved one. A Mac with System Integrity Protection on is not
   tested.
3. The hardened runtime. A program with the hardened runtime gets the library
   only when its entitlements have both
   `com.apple.security.cs.allow-dyld-environment-variables` and
   `com.apple.security.cs.disable-library-validation`. Else pit starts the
   program without the library. An example is the Go toolchain of
   `actions/setup-go`.
4. Launchers. A launcher, for example the Homebrew `python3`, starts the real
   program. The real program gets the library only with `--inherit`.
   `--inherit` keeps the library for one more program only.
5. The library leaves the children. The library removes itself when it loads,
   so the programs that the program starts do not get it. A forked child
   keeps it.

Measured on GitHub-hosted runners on 2026-12-04 with `macos-bench.yml`
(10 runs of each case, the cases in alternating order, p50 values).
Runs: 47249374625 (`macos-15`, arm64), 47249379129 (`macos-26`, arm64),
47249384326 (`macos-15-intel`).

| Workload | Without pit | With pit | macos-15 | macos-26 | macos-15-intel |
| --- | --- | --- | ---: | ---: | ---: |
| Go, 1000 files with `Sync` | plain | `pit undercut exec` | 1280 → 193 ms | 1353 → 221 ms | 4260 → 568 ms |
| SQLite, 1000 inserts, `fullfsync=ON` | plain | `pit undercut exec` | 3064 → 480 ms | 3511 → 459 ms | 10312 → 927 ms |
| SQLite, 1000 inserts | plain | `pit undercut exec` | 762 → 388 ms | 700 → 490 ms | 1646 → 921 ms |
| PostgreSQL, initdb + `pgbench -i -s 10` | default | `garage` conf | 3105 → 1896 ms | 3500 → 1964 ms | 7661 → 3773 ms |
| PostgreSQL, `pgbench -T 20` | default | `garage` conf | 2281 → 3474 tps | 2056 → 3142 tps | 645 → 886 tps |
| fio, 256 MiB random write, fsync each 32 | `RUNNER_TEMP` | RAM disk (HFS+) | 5754 → 2285 ms | 11436 → 3714 ms | 27856 → 3481 ms |

The RAM disk alone gave a small change for PostgreSQL (for example
3105 → 3052 ms on `macos-15`). The garage settings gave most of the gain.
`sudo mdutil` for each volume took 0.4 s to 1.7 s, one run each. The p95
values are in the job logs. These numbers come from one day; the bench
campaign repeats them on other days.

## Commands

### pit undercut

Makes the job faster. It never asks for input. All root actions use `sudo -n`.

```sh
pit undercut --profile fast --nosync skip --tmpfs /var/lib/postgresql/data:2g --hygiene
```

- `--profile fast|durable`. `fast` is the default. `durable` changes nothing.
- `--nosync skip|count|off`. Downloads libnosync and sets `LD_PRELOAD`,
  `NOSYNC_MODE`, `NOSYNC_DIR` and `PIT_NOSYNC_LIB` (the path of the
  library). In GitHub Actions, pit writes them to
  `GITHUB_ENV`. Elsewhere, pit prints `export` lines for the shell.
  In the mode `count`, `pit summary` adds the line "fsync skip saves at most N s."
  It is the counted calls times the measured time of one call. It is also
  recorded as the event `pitcrew.nosync.verdict` with the attribute
  `pitcrew.nosync.saving_max`. Under 1 s, the line advises to leave nosync off.
  libnosync does not time the writes of files that are open with `O_SYNC` or `O_DSYNC`. When the job opens such files, the line says that the limit is unknown and gives no advice.
  `pit summary` reads the records from `$NOSYNC_DIR`. When the variable is
  not set, it reads the folder `nosync` in the results folder, which is the
  value that `pit undercut` exports. pit expands a leading `~` and makes
  each path absolute, because a job can run its processes in any folder.
  A value of `XDG_STATE_HOME` that is not an absolute path is ignored, as the
  XDG specification says. A leading `~` in it is expanded with `HOME`.
- Outside GitHub Actions, the results file lives after the job, and each
  `pit undercut` call adds to it. Each call writes a run id
  (`pitcrew.undercut.run`). `pit summary` shows only the Undercut rows of the
  latest call, and only the sync data from after that call. In GitHub
  Actions, one job has one results folder, so there is no run id and
  `pit summary` shows all rows.
  A relative `NOSYNC_DIR` that you set yourself is resolved against the folder of
  the process that reads it, so use an absolute path. A new `pit undercut` call
  outside GitHub Actions removes the old record files (`PID-number.rec`) and
  `.last-convert` in its nosync folder. `pit undercut --revert` writes no run id.
- `--seccomp off|file`. `off` is the default. `file` is Linux only. It writes
  the profile file `seccomp-nosync.json` in the results folder, for
  containers, and gives the permit for `pit undercut exec --seccomp`. See
  "Seccomp no-sync filter" below. It needs `--nosync skip`.
- `--seccomp-default FILE` uses a Docker default seccomp profile that you give,
  in place of the profile that pit embeds. It needs `--seccomp file`.
- `--npm-env off|quiet`. `off` is the default, and then pit writes nothing.
  `quiet` sets four npm variables to `false` for the later steps. See "npm
  quiet variables" below.
- `--tmpfs DIR:SIZE` (repeat for more). The size is required, for example `2g` or `512m`.
  On macOS, pit makes a RAM disk with `hdiutil`, makes an HFS+ file system on it
  and mounts it with `sudo -n`. The action name is `ramdisk`. pit refuses a size
  larger than 50 % of the memory. When DIR is already a RAM disk that pit
  made, pit makes no second one. The revert manifest must record the device,
  and the device must have the recorded size and the recorded create date in
  its HFS+ volume header.
  A call with another size keeps the old size and says so. When DIR is
  another mount point, also a RAM disk that pit did not make, pit refuses it.
  The result shows the device, for example `/dev/disk4`. `pit undercut --revert`
  removes the RAM disk. To remove it by hand, run `sudo umount DIR`, then
  `hdiutil detach DEVICE`.
- `--hygiene` stops and masks background units such as `apt-daily.timer`.
  On macOS, it stops Spotlight indexing (`sudo -n mdutil -i off VOLUME`) on `/`
  and `/System/Volumes/Data` when `mdutil -s -a` shows that indexing is on.
  pit leaves the other volumes, for example `/System/Volumes/Preboot`, as they
  are, because they hold no project files. The result names them. This setting stays
  after a reboot. `pit undercut --revert` starts indexing again on these
  volumes only.
- `--check-bin NAME` (repeat for more). Warns when the program is a static
  binary, because `LD_PRELOAD` has no effect on it. Default: `go` and `docker`.
  On macOS, the inject check warns when pit does not insert the library into
  the program: a system program, a script with a system interpreter, an
  `arm64e` program, or a program with the hardened runtime that does not have
  the two entitlements (see "Limits on macOS"). It also warns for
  a launcher. The check reads files and runs `codesign -d`. It does not start
  the program. Default on macOS: `postgres`, `mysqld`, `redis-server`,
  `python3`, `node` and `go`.
- `--allow-fork` keeps `fast` for pull requests from forks.
- `--strict` exits with 1 when an action fails, or when an action that you asked for is skipped. The static-binary warning and the inject check never fail a strict run.
- `--allow-persistent` allows host changes on a persistent runner (see below).
- `--revert` undoes the host changes that pit recorded. It is safe to run it more than once. It does not combine with `--tmpfs`, `--hygiene` or `--allow-persistent`.

Exit codes: 0 for success, 1 for a failure (also a failed revert step), 2 for a usage error.

#### npm quiet variables

`pit undercut --npm-env quiet` sets `NPM_CONFIG_AUDIT`, `NPM_CONFIG_FUND`,
`NPM_CONFIG_UPDATE_NOTIFIER` and `NPM_CONFIG_PROGRESS` to `false` for the
later steps. Then `npm ci` and `npm install` send no audit request. They
print no audit summary, no funding line and no progress bar.

- The default is `off`. With `off`, pit writes nothing.
- pit does not change a variable that the job already has. It ignores the
  letter case of the name, and an empty value counts as not set. The result
  for that variable is `skipped`. `--strict` does not fail on this result.
- An environment variable is stronger than the `.npmrc` file of the project.
  A project with `audit=true` in `.npmrc` loses that setting. Use
  `--npm-env off` for such a project. A direct `npm audit` command still runs.
  The bench found the same content in the report. The order of the entries can
  differ (diagnosis run 47391874365).
- The bench measured it in run 47377255656 on `ubuntu-24.04`. The cold
  `npm ci` of helmet took 78 % less time, and the cold `npm ci` of nest took
  28 % less time. The warm `npm ci` took 13.6 % less time (helmet) and 6.6 %
  less time (nest). The gain depends on the project. pnpm and yarn are not
  measured.
- It changes only the environment. It works on a persistent runner, in the
  two profiles, on macOS and on Windows. Outside GitHub Actions on Windows,
  the printed lines are POSIX shell lines, as for the other variables.
- `pit undercut --revert` clears each variable that pit set, but only when it
  still has the value `false`. See "Persistent runners".
- Warning: do not set `PIT_NPM_ENV_TOKEN` in your workflow, for example in
  `env:`. pit uses a token that is already set, so all matrix legs then share
  one token. Let pit write the token to `GITHUB_ENV`.

#### Seccomp no-sync filter

`pit undercut --seccomp file` sets up a filter that makes `fsync`,
`fdatasync`, `syncfs`, `sync`, `sync_file_range` and `msync` return 0 with no
work. It has two targets:

- A container that a step starts. pit writes a Docker seccomp profile.
- A host program and its children, for example `go test`. See
  "pit undercut exec".

The command makes two actions and two variables:

| Action | Meaning | Variable |
| --- | --- | --- |
| `seccomp` | The permit for the host filter | `PIT_SECCOMP=skip` |
| `seccomp_profile` | The profile file for containers | `PIT_SECCOMP_PROFILE=PATH` |

pit writes the variables to `GITHUB_ENV`, or prints `export` lines, as it does
for `PIT_NOSYNC_LIB`. The action `seccomp` does not need Docker. A host
without Docker gets `seccomp applied` and `seccomp_profile skipped`. When
`seccomp` is not `applied`, pit gives both variables an empty value, so that
an old permit does not stay. `--strict` treats a skipped or failed seccomp
action as it treats `--tmpfs`.

The action `seccomp` is `skipped` in four cases. The system is not Linux.
The architecture is not amd64 or arm64. You gave `--nosync off`. The nosync
mode is `count`. The mode `count` measures the times of the sync calls, and
the filter changes them. With the profile `durable`, pit makes no record. On a
persistent runner, pit uses the mode `count` unless you give
`--allow-persistent`. Thus a persistent runner gets no permit and no profile
file without `--allow-persistent`.

Use the profile file with `docker run`:

```sh
# Earlier step:
pit undercut --seccomp file
# Later step:
docker run --security-opt "seccomp=$PIT_SECCOMP_PROFILE" IMAGE
```

Use it with Docker Compose:

```yaml
services:
  db:
    image: IMAGE
    security_opt: ["seccomp=${PIT_SECCOMP_PROFILE}"]
```

Compose 2.38.2 fails when `PIT_SECCOMP_PROFILE` is not set. It prints a
warning and then a panic text. It exits with code 2 and starts no container
(bench run 47308322077). Run `pit undercut --seccomp file` first, in an earlier
step of the same job.

In GitHub Actions, pit writes the variables to `GITHUB_ENV`. They reach later
steps only. Outside GitHub Actions, run `eval "$(pit undercut --seccomp file)"`
to set them in your shell. When both commands share one `run:` step, the
variables are empty. Then `docker run` gets `seccomp=` with no path, and Compose
fails.

The profile is a copy of the Docker default profile of the Docker server
version, with one change. The six calls return 0 in place of the default
action. pit reads the version with `docker version`. A Docker line that the
embedded table does not hold gives `seccomp_profile skipped`. Then use
`--seccomp-default FILE`. A Docker package of a Linux distribution can carry a
changed default profile. Pit cannot read the built-in profile of a daemon.
Only Docker 28.0 has a measurement.

Use the profile only on throwaway CI machines. See "Safety".

Not covered:

- Only containers that a step starts get the profile. `services:` and
  `container:` of a workflow start before the first step, so no step can write
  the file first.
- Testcontainers has no variable for a security option. The bench did not measure this.
- A container with `--privileged` or with its own seccomp option.
- The `pit garage` presets. They already have the gain: on top of a preset,
  the profile changed the time by -1 to +3 % (elasticsearch and opensearch: 6
  to 13 % faster) in bench run 47308322077.

The bench measured containers on `ubuntu-24.04` and `ubuntu-24.04-arm` with
Docker 28.0.4 (bench runs 47286913485, 47293266165 and 47308322077). The
results:

- postgres with `fsync=on` and pgbench: +37 % tps on x64 and +84 % on arm.
  `pgbench -i` time: -60 % on x64 and -55 % on arm.
- sqlite3 on musl, 1,000 inserts: -81 % on x64 and -90 % on arm.
- A static Go program with 2,000 `fsync` calls: -99 % on x64 and on arm.

#### pit undercut exec

```sh
pit undercut exec -- postgres -D "$PGDATA"
go test -exec "pit undercut exec --" ./...
```

`pit undercut exec -- COMMAND [ARGUMENT...]` starts one program with the
library of `PIT_NOSYNC_LIB`. On Linux it sets `LD_PRELOAD`. On macOS it sets
`DYLD_INSERT_LIBRARIES`. It sets `NOSYNC_MODE=skip` and `NOSYNC_DIR` only when
they are not set. Then pit replaces itself with the program.

- When `PIT_NOSYNC_LIB` is not set (the `durable` profile, a pull request from
  a fork), pit starts the program without the library.
- On macOS, pit runs the inject check first. pit does not insert the library
  into a system program, a script with a system interpreter, an `arm64e`
  program or a program with the hardened runtime that does not have the two
  entitlements. The library removes itself
  when it loads, so the programs that the program starts do not get it. A
  forked child keeps it.
- `--inherit` (macOS) sets `NOSYNC_INHERIT=1`: the library stays for one more
  program. Use it for a launcher, for example the Homebrew `python3`.
- pit never writes `DYLD_INSERT_LIBRARIES` to `GITHUB_ENV`.
- `--seccomp` (Linux) installs the no-sync seccomp filter for the program and
  its children. See below.

Exit codes: the exit code of the program, 127 when the program is not found,
126 when pit cannot start it, 2 when there is no command.

##### pit undercut exec --seccomp

```sh
# Earlier step (outside GitHub Actions: eval "$(pit undercut --seccomp file)"):
pit undercut --seccomp file
# Later step:
go test -exec "pit undercut exec --seccomp --" ./...
pit undercut exec --seccomp -- ./integration-tests
```

`pit undercut exec --seccomp -- COMMAND` runs COMMAND under a seccomp filter.
The filter makes `fsync`, `fdatasync`, `syncfs`, `sync`, `sync_file_range` and
`msync` return 0 with no work. pit prints one result line, for example
`applied: seccomp filter, x86_64, no_new_privs`. The architecture is `x86_64`
or `aarch64`. The last word is the mode.

- Permit. pit installs the filter only when `PIT_SECCOMP=skip` is set. Run
  `pit undercut --seccomp file` first. Without the permit, pit starts the
  command with no filter and prints
  `skipped: seccomp: run pit undercut --seccomp file first`.
- Children. The command and each child of it keep the filter, also after
  `exec`. No process can remove it. This is why the filter reaches a test
  binary that `go test` starts. A program that the tree only talks to, such
  as the Docker daemon and its containers, is outside the filter. A
  `docker run` in the tree gives a container without the filter. Use
  `PIT_SECCOMP_PROFILE` for the container.
- Wrap the test command only. Do not put the filter around a whole job step.
- Mode `no_new_privs`. When pit runs as a user, it sets `NO_NEW_PRIVS`
  before it installs the filter. Then `sudo`, `su` and other set-user-ID
  programs in the tree fail. `sudo` prints
  `The "no new privileges" flag is set, which prevents sudo from running as
  root.` (bench run 47412630087).
- Mode `root`. When pit runs as root, the filter needs no `NO_NEW_PRIVS`, and
  `sudo` works in the tree. Run
  `sudo --preserve-env=PIT_DIR,PIT_NOSYNC_LIB,PIT_SECCOMP,PIT_SECCOMP_PROFILE,NOSYNC_MODE,NOSYNC_DIR,NOSYNC_INHERIT,LD_PRELOAD pit undercut exec --seccomp -- COMMAND`
  to get this mode. Do not use `sudo -E`: sudo-rs (ubuntu-26.04) ignores it.
  When a
  parent set `NO_NEW_PRIVS` before, the mode is `no_new_privs` also for root.
- When the kernel refuses the filter, pit starts the command without it.
  Then pit prints `skipped: seccomp: the kernel refused the filter: ERROR`.
  pit cannot clear `NO_NEW_PRIVS`. When the flag is set after the refusal,
  pit adds `; NO_NEW_PRIVS is set: set-user-ID programs fail` to the line.
  When the filter is installed but `fsync(-1)` does not return 0, pit does not
  start the command. It exits with 126.
- The library of `PIT_NOSYNC_LIB` and the filter work together.
- Use the filter only on throwaway CI machines. See "Safety".

Measured on `ubuntu-24.04` and `ubuntu-24.04-arm` in bench run 47412630087
(`pitcrew-ci/bench`, `experiments/seccomp-exec`, n = 15 for each variant). The
run timed a Go prototype of the same filter, not `pit undercut exec --seccomp`:

| Workload | Label | Without the filter | With the filter |
| --- | --- | --- | --- |
| `go test` with 2,000 `fsync` calls | `ubuntu-24.04` | 425 ms | 122 ms (-71 %) |
| `go test` with 2,000 `fsync` calls | `ubuntu-24.04-arm` | 1081 ms | 151 ms (-86 %) |

`go build` and `npm ci` of two pinned public projects changed by -2.9 % to
+0.8 % in the same run. The run cannot tell this from noise.

Limits:

- A real test suite gains less than the loop of 2,000 `fsync` calls. The bench
  did not measure this gain.
- The mode `no_new_privs` stops `sudo` (see above).
- The bench did not measure a browser sandbox (Chrome) on arm64. The check on
  `ubuntu-24.04-arm` used Firefox, and its sandbox did not run in full. On
  `ubuntu-24.04`, Chrome with its sandbox exited with 0 (run 47412630087).
- The filter lists the native calls of x86_64 and aarch64 only. A program that
  uses another architecture mode runs without the filter. This includes 32-bit
  ARM programs. The calls `sync_file_range2` and `arm_sync_file_range` exist
  only for 32-bit ARM and ppc64le programs. Native arm64 has no
  `sync_file_range2`. Its number 84 is `sync_file_range`, and the filter stops
  it. The container profile keeps the two calls allowed. A 32-bit ARM or
  ppc64le program that uses them can still flush data. The bench did not
  measure this.

#### pit undercut stable-mtime

Sets a stable modification time on each file of a checkout. `go test` then
uses its cache after a new checkout.

```sh
pit undercut stable-mtime            # the folder GITHUB_WORKSPACE, mode blob
pit undercut stable-mtime --time fixed ./src
```

`go test` records the size and the modification time of each file that a
test opens. A new checkout gives each file a new time, so `go test` runs the
packages again. Run this command after the checkout and before `go test`.
The job must also restore the Go build cache (`GOCACHE`).

- `--time blob` (default). Each file that git tracks gets 2000-01-01 plus a
  number of seconds from its git blob id. A file with new content gets a new
  time. A file that git does not track keeps its time. pit reads the ids
  with one `git ls-files -s -z` call. It reads no file content. The time
  comes from the committed content, so run the command directly after the
  checkout, before a step changes tracked files.
- `--time fixed`. Each file gets 2000-01-01. `go test` can report an old
  result when a test data file changes and keeps its size. pit prints a
  warning line in this mode.
- Each folder gets 2000-01-01. pit does not go into a `.git` folder.
- `DIR` is `GITHUB_WORKSPACE` by default, and the current folder when that
  variable is empty.
- When `DIR` is empty, or when git cannot read the index in the mode `blob`,
  pit prints a skip line and exits with 0. `--strict` makes that exit 1.
- The command makes no host change and needs no root. It works on a
  persistent runner. There is no revert: a new checkout gives new times.

Measured with a warm `GOCACHE` and a new checkout on `ubuntu-24.04`:
`go test ./...` of cli/cli took 87 % less time, and of gotify/server 61 %
less. The command took 35 to 45 ms. `git status` showed no change after it.
The gain depends on the project. A project with no test that reads a file
gets no gain.

Limits: a tool that compares file times (`make`, for example) sees the new
times. Files in a git submodule keep their times in the mode `blob`. The
command is not measured on macOS and on Windows. On Windows, pit does not
change a link.

#### Persistent runners

Host changes stay after the job: on Linux the `--tmpfs` mounts and the `--hygiene` stop and mask of units, on macOS the RAM disks and the Spotlight setting. On a runner that lives after the job, they change all later jobs.
pit treats a runner as persistent when it is not in GitHub Actions, or when `RUNNER_ENVIRONMENT` is not `github-hosted`. When the variable is unset, pit also treats the runner as persistent.

On a persistent runner and without `--allow-persistent`:

- pit skips `--tmpfs` and `--hygiene` and records a skipped action with the reason.
- pit uses the `--nosync` mode `count` in place of `skip`. A crash with skip mode can leave a bad local cache. The nosync library changes only the environment of the job, so it stays on.
- pit gives no seccomp permit and writes no seccomp profile file. The nosync mode `count` skips the action `seccomp`. This holds also for `--seccomp file`. Give `--allow-persistent` to get them.

pit records each host change and each npm variable in `undercut-revert.json` before it makes the change. On a persistent runner the file is in the state folder (`$XDG_STATE_HOME/pitcrew`, else `~/.local/state/pitcrew`), because the runner empties `RUNNER_TEMP` after each job. On other runners it is in the results folder. A mask is a runtime mask (`systemctl mask --runtime`), so a reboot removes it. On macOS, the Spotlight setting stays after a reboot. A RAM disk does not, but its manifest entry stays until `pit undercut --revert` drops it.

Run `pit undercut --revert` at the end of the job, or by hand, to unmount the tmpfs directories and to unmask and start the units again. On macOS, revert unmounts and detaches the RAM disks, and starts Spotlight indexing again on the volumes where pit stopped it. It does not combine with other options. Revert undoes only what pit can have made:

- A unit must be in the list of `--hygiene`.
- A macOS RAM disk must be a device of a `ram://` image in `hdiutil info`, with the recorded size, no partitions and the recorded HFS+ create date. It must be mounted on the recorded directory, or not mounted.
- A macOS Spotlight volume must be in the output of `mdutil -s -a` with indexing off. When `sudo -n mdutil -i on VOLUME` exits with an error, revert reads `mdutil -s VOLUME` again, up to 3 times 1 s apart. When indexing is on, the result is `applied`.
- A directory must hold a tmpfs with the source name `pit-undercut` (pit checks `/proc/self/mountinfo`).
- pit refuses a manifest that has another owner, that group or others can write, or that has no `"version": 1`.
- A directory to remove must be a folder of the calling user that pit recorded as made by pit. It must have no mount and no file. The sudo probe `sudo -n true` must work, so a sudoers rule for `mount` only is not enough.
- An npm variable must be a name of `--npm-env quiet`, it must still have the value `false` that pit set, and in GitHub Actions the entry must belong to the same job (run id, run attempt and job name). Matrix legs of one run have the same job name. Thus the apply also writes a random token to `PIT_NPM_ENV_TOKEN` in `GITHUB_ENV`, and each entry holds this token. Each leg has its own `GITHUB_ENV`, so a leg sees only its own token. pit drops the entry of another job or another leg, because `GITHUB_ENV` does not live after the job. A revert in the same step as the apply does not have the token yet, so it also drops the entries. Outside GitHub Actions there is no job, so pit cannot tell a value of the user from the value of pit. In GitHub Actions, revert writes an empty value to `GITHUB_ENV`, because a step cannot remove a variable there, and npm ignores an empty value. Outside GitHub Actions, revert prints `unset` lines: use `eval "$(pit undercut --revert)"`.
- pit drops an entry that fails these checks. A failed command stays in the manifest for the next run.

pit makes each missing `--tmpfs` directory as the calling user. When the user has no write access to a parent folder, pit makes the directory with `sudo -n mkdir -p`. Revert never removes such a directory. It mounts the tmpfs with the calling user as owner and mode 1777 (as before), so a service that runs as another user can still write. Revert removes each directory that the user made through pit, the deepest first, and only when it is empty. It never removes a directory that existed before. On a runner that ends with the job (for example an ARC pod), use `--ephemeral` or `PIT_RUNNER_EPHEMERAL=1` in place of `--allow-persistent`.

### pit telemetry

Runs the runner probe and records the runner facts. Then it checks the facts for known slow settings. Requires: a POSIX sh. pit runs the probe with `/bin/sh`, and with bash only when `/bin/sh` is missing.

```sh
pit telemetry --net --budget 120
```

Options: `--disk-test`, `--net`, `--budget N`, `--strict`. When the download or the probe fails, pit writes an ERROR log record and exits 0. With `--strict` it exits 1. The checks are
`thp_always`, `apt_timers`, `docker_json_log`, `dns_ndots` and `cpu_quota`.
On Linux there are also the host-fact checks `root_mount_options`, `root_discard`,
`dpkg_unsafe_io`, `docker_store` and `docker_api_old`. They only read and report. They change nothing.
`docker_api_old` reports a Docker server older than 25.0 (API 1.44). Such a server
refuses the health start interval of `pit garage preset`: use `--no-start-interval`.
On macOS there are also `spotlight_on`, `memory_pressure`, `rosetta`, `sip_off`
and `no_docker`.

### pit garage start

Starts a PostgreSQL container with the garage preset in the background.

```sh
pit garage start postgres:19   # first step: returns at once
npm ci                         # the image pull and the server start run during this step
pit garage start --wait        # before the tests: waits until the database is healthy
npm test                       # postgres://postgres:postgres@localhost:5432/postgres
```

- `--wait` is necessary. It exits with 1 and prints the reason and the last
  log lines when the database does not start or is not healthy in time
  (`--timeout`, default 5 minutes).
- `--db-user`, `--password` and `--host-port` change the defaults. A second
  database needs `--name` and `--host-port`.
- The image can have a digest: `postgres:19@sha256:...`.
- `pit garage start --stop` removes the containers that this command started.
  Use it at the end of a job on a self-hosted runner. A GitHub-hosted runner
  does not need it.
- Bench run 53166880408 (PostgreSQL 19, `ubuntu-26.04`, n = 12 for each case):
  the median job time was 45 % shorter on x64 and 48 % shorter on arm than
  with a default `services:` entry. Against `docker run` with the same preset
  in a later step, the job was 2.5 s [1.2, 3.4] shorter on arm. On x64 the
  difference is not proven: 2.6 s [-4.1, 6.1] shorter.
- Only `postgres` is supported. In bench run 51311157344, a prototype with
  MySQL 9.7 showed no clear gain on x64 over a start in a later step, and
  was 1.6 s [0.3, 3.5] slower on arm. For MySQL, use the
  [recipe](https://pitcrew-ci.dev/recipes/service-containers-in-step/).
- For CI only. The data is not durable.

### pit garage

Prints CI-only settings for databases and services.

```sh
pit garage list
pit garage preset postgres --version 17 --format docker-args
pit garage preset postgres --version 17 --format services
pit garage apply postgres
pit garage prepull postgres:17 redis:8
pit garage start postgres:19
```

Formats: `docker-args`, `compose`, `env`, `services`, `args`, `conf`,
`brew`. The `services` format prints a GitHub `services:` entry with a
`command` key (`--no-command` for GitHub Enterprise Server). `pit garage
apply` sets the server flags in a running container: postgres, mysql, mariadb,
redis and valkey. Presets:
postgres, mysql, mariadb, redis, valkey, mongodb, elasticsearch, opensearch.

Three formats do not need Docker:

- `args`: the server arguments on one line, for example
  `postgres -D data $(pit garage preset postgres --format args)`.
- `conf`: lines for the config file of the service (`postgresql.conf`,
  `my.cnf`, `redis.conf`).
- `brew` (macOS): a Bash script that installs the Homebrew formula, writes the
  config lines and starts the service. It exists for postgres, mysql, mariadb,
  redis and valkey. `--version` selects the formula version, for example
  `postgresql@16`. Set `PIT_GARAGE_DATA` to choose the data folder. The script
  does not insert the no-sync library.

The `docker-args`, `compose`, `env` and `services` formats hold every variable
that the image needs to start, for example `POSTGRES_PASSWORD` and
`xpack.security.enabled=false`. The elasticsearch image has the default tag
`8.19.26`, because `docker.elastic.co` has no `latest` tag. `--version` replaces
the default tag.

#### Health checks

The `services` and `compose` formats have a health check. The `docker-args`
format has a health check only with `--health`. That output holds a command in
quotes, so use `eval`:

```sh
eval "docker run -d --name pg $(pit garage preset postgres --format docker-args --health)"
```

The health check runs the command each 2 s, with a timeout of 5 s and 30
retries. The postgres command is `pg_isready -U USER -h 127.0.0.1`. It uses TCP,
because the temporary server of the image init step listens on the Unix socket
only. In bench run 47308322077 on `ubuntu-24.04-arm`, the socket form gave a
refused first query after "healthy" in 56 of 60 starts. The TCP form gave 0 of 60.
`--db-user` sets the postgres user of the command and `POSTGRES_USER`.

#### Password

The postgres preset sets `POSTGRES_PASSWORD=postgres`. Use `--password VALUE`
to set another value in the `docker-args`, `compose`, `env` and `services`
formats. This is useful when you layer the output over a compose file that
has its own password. Only postgres has a password variable. The mysql and
mariadb presets allow an empty password, and the elasticsearch and opensearch
presets turn security off. For these presets, and for an empty value, `--password` is
an error.

Six presets also get a start period and a start interval. In the start
period, Docker runs the command each start interval, and a failure does not
count as a retry.

| Preset | Start period | Start interval |
| --- | --- | --- |
| postgres, redis, valkey | 60s | 200ms |
| mongodb | 60s | 500ms |
| mysql, mariadb | 120s | 500ms |
| elasticsearch, opensearch | none | none |

elasticsearch and opensearch get no start values: the bench measured no gain
and twice the probes. The start interval needs Docker 25 or later (API 1.44).
The output has a comment line about it. On an older Docker, or on GitHub
Enterprise Server with an unknown Docker version, use `--no-start-interval`.
That flag removes the start period and the start interval.

Measured gain in a real job with `services:` (bench run 47308322077, wait time
of the "Initialize containers" step, median of 5 jobs, `ubuntu-24.04` and
`ubuntu-24.04-arm`):

| Preset | Gain |
| --- | --- |
| mongodb | -66 % to -68 % (about 6 s to 2 s) |
| mysql on x64 | -58 % (13.6 s to 5.7 s) |
| mysql on arm64, mariadb | -6 % to +4 %, below the noise |
| postgres, redis, valkey | 0 % |

The runner reads the health status after about 2 s, 6 s, 14 s and 30 s. A
service that is healthy before the first read gets no gain in the job. Docker
itself reports healthy earlier. For postgres, Docker reported healthy after
about 2.2 s before the change. After the change, it was 1.5 s on x64 and
0.9 s on arm64. The runner hides that gain. A gain shows only when "healthy"
moves to an earlier read. Cost: a container that never becomes healthy fails
later, after the start period plus about 60 s. For postgres the bench measured
about 61 s before and 119 s with the start values.

### pit garage pg-template

Makes one migrated PostgreSQL template database and a fast clone of it for each test file or test worker. For CI only.

```sh
pit garage pg-template create --template app_tpl --migrate 'npm run migrate' --fingerprint-files 'migrations/*.sql'
pit garage pg-template clone  --template app_tpl --count 4 --format env
pit garage pg-template drop   --template app_tpl
pit garage pg-template helper jest
```

The connection comes from `--dsn`, then `DATABASE_URL`, then the libpq variables. `pit` connects over TCP or a Unix socket and never runs `docker exec`. `--strategy auto` reads `SHOW fsync` and picks `legacy` before PostgreSQL 15, `file_copy` when fsync is off, and `wal_log` when fsync is on. `clone` (PostgreSQL 18) only with `--strategy clone`: it was not faster than `file_copy` in our measurement. The server refuses a strategy: `pit` retries one time without the clause and logs a warning. The `url` and `env` outputs hold the password: keep them out of the job log. The measured times are in the docs page. Helper files: `jest`, `pytest`, `go`.

### pit garage prepull

Pulls container images in the background, before the step that starts them.

```sh
pit garage prepull postgres:17 redis:8    # returns at once
pit garage prepull --compose compose.yaml # the images of a Compose file
npm ci                                    # the pulls run during this step
docker compose up -d --wait               # waits for the same layers
pit garage prepull --wait                 # optional: one result line for each image
```

- The command starts a separate process and returns at once. The job goes on.
- A later `docker compose up` or `docker run` waits for the layers of a
  running pull. Bench run 47377255656 measured the same network bytes for
  `up` alone and for `up` during a running pull: 194 MB for the postgres and
  redis stack, 940 MB for the mysql and elasticsearch stack. This
  holds for the default Docker image store only. The containerd image store
  is not measured.
- A failed pull does not fail the job. The later start pulls the image again
  and reports the error. `pit garage prepull --wait` prints the result of
  each image of each call that it has not reported yet, also of a call that
  is finished. The log of each pull is in the folder `prepull` of the results
  folder. No later call deletes a log.
- `docker compose config --images` also lists the image name of a service
  with `build:`. The pull of that name can fail, and `--wait` then prints a
  `failed` line.
- When a Compose file cannot be read, pit prints a skip line and exits
  with 0.
- When there is no `docker` program, the command exits with 1, as
  `pit garage apply` does.

Use it for a job that starts containers in a step: `docker compose up`,
`docker run`, or a test library that starts containers. A `services:` entry
gets no gain, because the runner pulls those images before the first step.

Measured on `ubuntu-24.04` with two stacks (postgres with redis, and mysql
with elasticsearch): the total time of the install step plus
`docker compose up --wait` fell by 24 % and by 13 %. The pull uses CPU and
network during the install step, so that step alone can be slower (12 % in
one experiment). The pull counts against the rate limit of the registry, as
each pull does. The command does not work on Windows.

### pit summary

Converts the nosync records to metrics (once). Then it writes a Markdown
summary. In GitHub Actions the summary goes to `GITHUB_STEP_SUMMARY`.
Elsewhere it goes to stdout.

```sh
pit summary
```

### pit export

Writes the results as JSON, or sends them to an OTLP endpoint.

```sh
pit export --format json --out results.json
pit export --format otlp-json
pit export --endpoint http://localhost:4318
pit export --endpoint=http://localhost:4318
pit export --endpoint
```

The URL can follow `--endpoint` after a space or after `=`. With no URL, pit
reads `OTEL_EXPORTER_OTLP_ENDPOINT`. The results file and `--format otlp-json`
use the OTLP/JSON form (integer enums, hex trace and span IDs). An export
error exits with 1.

### pit stewards lint

Reads the workflow files in `.github/workflows` and reports risky and slow
patterns. The command is static. It never runs a workflow, never calls an API
and never reads a secret.

```sh
pit stewards lint
pit stewards lint /path/to/repo --public true --fail-on warning
pit stewards lint --sarif pit.sarif
pit stewards lint --format json --disable PIT006 --trusted-owner my-org
```

Options: `--public auto|true|false`, `--fail-on error|warning|note|never`,
`--sarif FILE`, `--format text|json`, `--disable ID`, `--trusted-owner NAME`
and `--no-record`. Exit codes: 0 when no finding reaches the `--fail-on`
level, 1 when a finding reaches it or a file cannot be parsed, 2 for a usage
error.

| ID | Name | Level |
| --- | --- | --- |
| `PIT000` | `parse-error` | error |
| `PIT001` | `privileged-container` | error when public and the runner is not GitHub-hosted, else warning |
| `PIT002` | `docker-socket` | error when public and the runner is not GitHub-hosted, else warning |
| `PIT003` | `shared-cache` | warning |
| `PIT004` | `pr-target-checkout` | error |
| `PIT005` | `unpinned-action` | warning |
| `PIT006` | `missing-timeout` | note |
| `PIT007` | `missing-concurrency` | note |
| `PIT008` | `duplicate-run` | note |
| `PIT009` | `missing-path-filter` | note |
| `PIT010` | `full-matrix` | note |
| `PIT011` | `workflow-run-artifact` | warning |

Write `# pit-ignore: PIT005` after the text on the line of a finding to hide
it. A comment alone on a line hides the findings of that line and of the next
line. The findings go to the results file as OTLP log
records, and `pit summary` shows them in a "Stewards" section.

### pit version

Prints `pit <version>`.

### pit sectors

Runs one step and records where its time goes. It samples CPU, pressure
(PSI), disk and memory counters on Linux. It writes a step span, phase
spans and metrics to the results file.

```sh
pit sectors --name build -- make -j4
pit sectors --mark test    # inside the command: start the phase "test"
```

The exit code of `pit sectors` is the exit code of the command. A signal
that ends the command gives 128 plus the signal number. A command that is
not found gives 127. A command that cannot start gives 126. A usage error
of `pit sectors` gives 2, so a command can also give 2. A failure of the
sampling or of the results file does not change the exit code. `pit` does
not record the arguments or the environment of the command.

### pit laps

Reads the step spans of many runs and calculates p50 and p95 for each step.
It marks the steps of the recent run that are slower than the baseline. A
regression needs three conditions: the ratio to the baseline (`--threshold`,
20 percent), the smallest time difference (`--min-delta`, 1 s), and the
smallest baseline size (`--min-runs`, 5 runs).

Local example, with results files in a folder:

```sh
pit laps --from ./results --min-runs 3
```

Workflow example. The earlier runs upload their results. The last step of the
job compares this job with the history of the `main` branch:

```yaml
permissions:
  actions: read
steps:
  # ... the steps of the job, then the upload of the results ...
  - run: pit laps --github --current --branch main --fail-on-regression
    env:
      GITHUB_TOKEN: ${{ github.token }}
```

The command writes a Markdown table to the job summary. Exit codes: 0 for no
regression, or for regressions without `--fail-on-regression`; 1 for a
regression with the flag, for no readable input, or for an API failure; 2 for
a usage error. The token goes only to the GitHub API host. With `--fail-on-regression` and no
`--branch`, pit uses the default branch of the repository. Without a branch
filter, the runs of pull requests are in the baseline. The runs are
filtered by the event `push` by default; change it with `--event`. The default artifact
prefix is `pitcrew-results-`. Set `--artifact-prefix` when the action has
another `results-name`.

## Results file and OTLP settings

pit appends results to `results.otlp.jsonl` in the results folder. The
folder is, in this order: `$PIT_DIR`, `$RUNNER_TEMP/pitcrew`,
`$XDG_STATE_HOME/pitcrew`, `~/.local/state/pitcrew`. Each line is one OTLP
export request in JSON. Every resource has the schema URL
`https://opentelemetry.io/schemas/1.45.0`, `service.name=pit` and the pit version.

The export uses these variables:

- `OTEL_EXPORTER_OTLP_ENDPOINT`
- `OTEL_EXPORTER_OTLP_HEADERS`
- `OTEL_EXPORTER_OTLP_PROTOCOL`: `http/protobuf` (default) or `http/json`.
  pit does not support gRPC.

The attributes that pit defines are in [docs/attributes.md](docs/attributes.md).

Exit codes: 0 for success (also when an optional action was skipped), 1 for
a failure with `--strict` or a failure of `export`, 2 for a usage error.

## Safety

- `fast` and `durable`. `fast` trades safety of data for speed. `durable`
  changes nothing. Use `fast` only for work that you can run again.
- Fork guard. For a pull request from a fork, `fast` becomes `durable`,
  and pit writes a WARN log record. Use `--allow-fork` to change this.
- CI only. Never use the settings of `pit garage` or `pit undercut` in production.
- `pit undercut stable-mtime --time fixed` can make `go test` report an old
  result when a test data file changes and keeps its size. The default mode
  `blob` does not have this risk for files that git tracks, if you run it
  directly after the checkout, before a step changes tracked files. The time
  comes from the committed content.
- `--seccomp file` and `pit undercut exec --seccomp` change durability. A sync
  call returns 0, and the data that the call would flush is not safe on a
  crash. Use them only on throwaway CI machines. The filter is not a security
  sandbox.
  - An error that the kernel reports through `fsync` (EIO, ENOSPC) is hidden.
    `fsync` on a bad file descriptor returns 0, not EBADF (bench run
    47308322077).
  - A program crash or a container stop loses no data. A kernel stop or a VM
    stop before the write-back loses data.
  - The filter cannot count calls. `pit summary` shows no saving for it.
  - A fork pull request and a persistent runner get no permit (see
    "Persistent runners").
  - Write methods and the filter, from bench run 47308322077
    (`ubuntu-24.04` and `ubuntu-24.04-arm`):

    | Method | Does the filter stop it? |
    | --- | --- |
    | `fsync` | Yes |
    | `fdatasync` | Yes |
    | `syncfs` | Yes |
    | `msync` | Yes |
    | `sync_file_range` | Yes |
    | `O_SYNC` | No |
    | `O_DSYNC` | No |
    | `RWF_SYNC` | No |
    | `RWF_DSYNC` | No |
    | `O_DIRECT` | No |
    | io_uring `fsync` | No on the host. In a container, `io_uring_setup` fails with EPERM. The Docker 28.0.4 default profile refuses it |

    The host rows came from a Python libseccomp wrapper with the same six
    calls, not from the `pit` filter. The bench did not measure the `pit` filter for them.
- Downloads are pinned by tag and checked against `SHA256SUMS`. If a sum
  does not match, pit deletes the file, never loads it, and writes an ERROR log record.
- pit never writes `/etc/ld.so.preload`. It never records secrets, host
  names or user names.

## Development

```sh
go test ./...
bash scripts/semconv.sh check      # needs Docker
bash scripts/semconv.sh generate   # writes internal/semconv and docs/attributes.md
bash scripts/seccomp-profiles.sh check   # needs network access; compares the embedded Docker profiles with Moby
```

## Credits

- [libeatmydata](https://github.com/stewartsmith/libeatmydata) by Stewart
  Smith is the idea behind libnosync.
- [Moby](https://github.com/moby/moby): pit embeds copies of its default seccomp profile (Apache-2.0). See NOTICE.
- [OpenTelemetry](https://opentelemetry.io): OTLP, semantic conventions and Weaver.
- Related repositories: `pitcrew-ci/libnosync` and `pitcrew-ci/runner-probe`.

License: Apache-2.0.
