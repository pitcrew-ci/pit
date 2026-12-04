# X3 KEEP results in pit and in the action: design

Date: 2026-12-04. Status: a proposal. The operator decides.

Scope: eleven measured results of the X3 experiments with the verdict
KEEP. For each result this document decides the surface in `pit` or in
the action, the default, the risk, the revert and the bench check.

This document is a design. It holds no code. Section 9 lists the tasks
for an implementation plan.

## Method

The evidence is the three X3 result files in the bench repository
(`pitcrew-ci/bench`). They are on branches, not on `main`.

| Id | Branch | File | Full run |
| --- | --- | --- | --- |
| X3a | `exp/x3a-py-node` | `experiments/py-node/README.md` | 47319790401 |
| X3b | `exp/x3b-go-runner` | `experiments/go-runner/README.md` | 47314422004 |
| X3c | `exp/x3c-build-svc` | `experiments/build-svc/README.md` | 47317208702 |

The author read the `pit` code on `main` (commit dbf9961) and the
`action.yml` of the action. The author ran no experiment for this
document.

Each fact has one of three marks:

- `[M]`: measured in X3. The runner is `ubuntu-24.04` (x86_64, 4 vCPU,
  16 GB). The plan was 5 rounds in each of 3 jobs. The variants ran in
  turns in one job.
- `[C]`: read in the `pit` code or in a bench script.
- `[U]`: not measured and not verified. A bench check in section 6 must
  prove it before the release and before the docs state it.

Limits of X3 that apply to each feature:

- Each idea has one or two workloads. The gain depends on the workload.
- X3 measured nothing on macOS, on Windows, on `ubuntu-22.04`, or on a
  runner with more than 4 vCPU. Only two experiments ran on
  `ubuntu-24.04-arm`.
- X3 measured shell scripts. It did not measure a `pit` command. The
  cost of the `pit` form is `[U]` for each feature.

## 1. Rules for a surface

A result gets one of five surfaces.

| Surface | Use it when |
| --- | --- |
| `pit undercut` change | `pit` can make the change on the runner, and the job result stays the same |
| `pit garage` command or preset | The change is a setting of a service or of an image |
| `pit stewards lint` advice | The change is in the workflow file or in the build of the user. `pit` can see the pattern but must not make the change |
| Action input | The change must happen early in the job, or the user sets it one time for each job |
| Docs only | `pit` cannot see the pattern, or the user must write the change |

Three rules decide the default.

1. A change is on by default only when it cannot change the result of
   the job. A different log text is not a different result.
2. A change that can give a wrong result is opt-in, and its help text
   states the risk.
3. A change of the build of the user is advice. `pit` does not make it.
   This applies to uv, pytest-xdist, the node_modules cache, the native
   multi-arch build and the buildx driver.

## 2. Summary of the decisions

| # | Result | Gain `[M]` | Surface | Default | Check |
| --- | --- | --- | --- | --- | --- |
| 1 | Stable file times for the Go test cache | `go test` -57 % | `pit undercut stable-mtime`, action input `stable-mtime` | Opt-in | K1 |
| 2 | igzip for `tar -xzf` | -60 % (arm64 -27 %) | `pit undercut --igzip`, action input `igzip` | Opt-in | K2 |
| 3 | uv in place of `pip install` | install -87 % | Lint advice `pip-install` and docs | Advice | K3 |
| 4 | Cache of `node_modules` | -77 % | Lint advice `npm-cache-shape` and docs | Advice | K4 |
| 5 | npm quiet variables | warm -8 % to -38 %, cold -80 % | `pit undercut --npm-env`, action input `npm-env` | On | K5 |
| 6 | pytest-xdist | -49 % (one suite), 0 (one suite) | Docs, and lint advice `pytest-serial` | Advice | K6 |
| 7 | Pre-initialized data directory, MySQL and MariaDB | -66 %, -60 % | `pit garage preinit`, preset flag `--preinit-image` | Opt-in | K7 |
| 8 | Background pull of service images | -19 %, -20 % | `pit garage prepull`, action input `prepull` | Opt-in | K8 |
| 9 | Native arm64 runner in place of QEMU | -87 %, -89 % | Lint advice `qemu-multiarch` and docs | Advice | K9 |
| 10 | BuildKit cache mounts between jobs | total -28 % | `pit garage cache-mounts save` and `restore` | Opt-in | K10 |
| 11 | Default builder for `--load` | cold -38 % | Lint advice `buildx-load-driver` and docs | Advice | K11 |

One feature is on by default: the npm quiet variables. All other
features need a flag, an input or a change by the user.

## 3. Features in `pit undercut`

### 3.1 Item 1: stable file times for the Go test cache

Evidence `[M]`: `go test ./...` of cli/cli with a warm GOCACHE and a new
checkout fell from 9,884 ms to 4,255 ms (n = 15; 58, 57 and 54 % in the
three jobs). `go test` records the size and the modification time of
each file that a test opens. After a new checkout the times are new, so
38 of 267 packages ran again. With fixed times, 20 ran again. The
script set each file, folder and link to 2000-01-01 with
`find -exec touch -h`. That took 10 ms.

Decision 1a: the surface is a subcommand,
`pit undercut stable-mtime [DIR]`. It is not a flag of `pit undercut`.

- The change must come after the checkout. The action step and
  `pit undercut` often come before the checkout.
- The subcommand makes no host change. It needs no profile, no guard
  and no root.
- DIR is `GITHUB_WORKSPACE` by default, and the current folder when
  that variable is empty.

Decision 1b: the feature is opt-in. Rule 2 applies. The risk is a wrong
cache hit: a test data file changes, keeps its size and its time, and
`go test` reports the old result. Go source files and embedded files do
not have this risk, because the build hashes their content.

Decision 1c: two modes, `--time fixed` and `--time blob`.

| Mode | File time | State |
| --- | --- | --- |
| `fixed` | 2000-01-01T00:00:00Z for each file, folder and link | Measured `[M]`. Has the risk of decision 1b |
| `blob` | 2000-01-01 plus a number of seconds that `pit` makes from the git blob id of the file. Folders get the fixed time | `[U]`. A changed file gets a different time, so the risk of decision 1b is removed |

- `blob` reads the ids with one `git ls-files -s -z`. It reads no file
  content. A file that git does not track keeps its time.
- The default mode is `fixed` until check K1 passes for `blob`. If
  `blob` gives the same number of cached packages, `blob` becomes the
  default mode and the help text of `fixed` keeps the warning.
- `pit` does not go into a `.git` folder `[U]`. The bench script ran on
  an extracted archive.

Behavior:

- `pit` prints the count of files and the time that the change took.
  It writes one record to the results file.
- When DIR has no file, `pit` prints
  `stable-mtime skipped: DIR is empty; run this step after the checkout`
  and exits 0 (exit 1 with `--strict`).
- The command works on a persistent runner. It changes workspace files
  only.

Risk and revert:

- There is no revert. `pit` does not record the old times. A new
  checkout gives new times.
- A tool that compares file times can see a different state. Examples
  are `make` and the stat data in the git index. The cost of the next
  `git status` is `[U]` (check K1).
- The time of the last commit as the file time is not measured. It is
  not in this version.

Action: a new input `stable-mtime` (`''`, `fixed` or `blob`; default
`''`). The action runs the subcommand in its main step. The step must
come after `actions/checkout`. When the workspace is empty, the skip
line above tells the user.

### 3.2 Item 2: igzip for `tar -xzf`

Evidence `[M]`: `tar -xzf` of the Go 1.27.4 and Node 22.23.5 archives
fell from 2,288 ms to 914 ms (60 % on x64, 27 % on arm64). The gain is
1 to 2 s for each tool archive. The script installed the Ubuntu package
`isal` when `igzip` was absent, and put links `gzip` and `gunzip` to
`igzip` first in `PATH` `[C]`. The install time is not in the numbers.

Decision 2a: the surface is a flag, `pit undercut --igzip`. The feature
is opt-in in this version.

- The gain in seconds is small. One package install can cost more than
  the gain. Whether the runner image has `igzip` is `[U]`.
- The change puts a different program before a system program in
  `PATH`. The user must ask for that.
- If check K2 shows a net gain in a real setup step, the operator can
  move the flag into the `fast` profile in a later version.

Decision 2b: the shim is `pit`, not a link to `igzip`.

- `pit` makes a folder `shim` in its temporary folder with the links
  `gzip` and `gunzip` to the `pit` program. It adds the folder to
  `GITHUB_PATH`.
- When `pit` starts with the name `gzip` or `gunzip`, it reads the
  arguments. For a plain decompression (`-d`, `-dc`, `gunzip` with no
  other option) it replaces itself with `igzip`. For all other
  arguments it replaces itself with the system `gzip`.
- Reason: `igzip` does not have all options of `gzip`, and its
  compressed output has a different size. With this rule, compression
  stays the same as before.
- The cost of the extra program start is `[U]` (check K2).

Decision 2c: `pit` installs no package.

- `pit` looks for `igzip` in `PATH`. When it is absent, the result line
  is `igzip skipped: igzip not found (Ubuntu package isal)`.
- With `--igzip=install`, `pit` runs `apt-get install -y isal` on a
  runner that is not persistent, and records the install time.
- An `igzip` program in the `pit` release is not in this version (open
  question 3).

Risk and revert:

- The shim applies to the later steps of the job only. `pit` writes the
  shim folder to the revert manifest. `--revert` deletes the folder. A
  `PATH` entry without a folder does no harm.
- On a persistent runner the shim is in the job environment only, as
  the nosync library is. `--igzip=install` is refused there.
- Linux only. On macOS and Windows the flag gives a skip line.

Action: a new input `igzip` (`'false'`, `'true'` or `'install'`;
default `'false'`).

### 3.3 Item 5: npm quiet variables

Evidence `[M]`: `npm ci` with a warm cache was 13 % faster for helmet
and 8 %, 38 % and 37 % faster for nest in the three jobs. With an empty
cache, helmet fell from 37.6 s to 8.2 s (-80 %). The cold gain is
mostly the time of the audit request. The variables were
`NPM_CONFIG_AUDIT=false`, `NPM_CONFIG_FUND=false`,
`NPM_CONFIG_UPDATE_NOTIFIER=false` and `NPM_CONFIG_PROGRESS=false`
`[C]`. `NPM_CONFIG_PREFER_OFFLINE` gave no more gain, so `pit` does not
set it.

Decision 5a: the surface is a flag, `pit undercut --npm-env quiet|off`.
The default is `quiet` in the two profiles.

- Rule 1 applies. The installed packages are the same. Only the log
  text changes: the install prints no audit summary and no funding
  line.
- `pit` writes the four variables to `GITHUB_ENV`. It makes no host
  change, so the persistent guard does not apply.
- `pit` does not write a variable that the job environment already
  has. A value from the user stays.

Risk and revert:

- An environment variable is stronger than the `.npmrc` of the
  project. A project that sets `audit=true` in `.npmrc` loses that
  setting in the install step. The docs state this, with the remedy
  `--npm-env off`.
- A job that reads the audit summary of `npm install` or `npm ci` gets
  no summary. A direct `npm audit` command must work as before `[U]`
  (check K5).
- The effect on pnpm and yarn is `[U]`. The docs do not promise a gain
  for them.
- Revert: `--npm-env off`, or the input below. `pit` cannot remove a
  variable from `GITHUB_ENV` in a running job. The record of each
  variable is in the results file.

Action: a new input `npm-env` (`quiet` or `off`; default `quiet`). The
action gives it to `pit undercut` when the `undercut` input is not
empty.

## 4. Features in `pit garage`

### 4.1 Item 7: pre-initialized data directory for MySQL and MariaDB

Evidence `[M]`: the time from `docker run` to ready fell from 5.6 s to
1.9 s for MySQL 8.4 (-66 %) and from 5.1 s to 2.0 s for MariaDB 11
(-60 %), n = 15. All variants had the `pit garage` preset. The variant
image holds an initialized data directory. Its entry script copies the
directory into the empty tmpfs and then starts the official entry
script, which skips the init step `[C]`. To skip only the time zone
tables gave no stable gain, so `pit` does not do it.

Limits of the evidence:

- X3c timed `docker run`. It did not time a `services:` entry. The
  runner reads the health status after about 2 s, 6 s, 14 s and 30 s
  (0.3.2 changelog), so the gain in a real job can be about 4 s or 0 s.
- The variant image is larger than the official image. The extra pull
  time is not in the numbers `[U]`.
- PostgreSQL and MongoDB are not measured. This feature is for mysql
  and mariadb only.

Decision 7a: `pit` builds the image on the machine of the user. A new
command `pit garage preinit NAME --tag REF [--version TAG] [--env K=V]`:

1. Starts the official image with the preset arguments, the preset env
   and each `--env`, with a tmpfs data directory.
2. Waits for the health command of the preset.
3. Stops the server with a clean shutdown and copies the data
   directory out.
4. Builds an image `REF` from the official image, the data directory
   and a small entry script. The image has the label
   `pit.garage.preinit=NAME`.

The user pushes `REF` to a registry that the user owns, for example in
a weekly workflow. `pit` pushes nothing.

Decision 7b: a new flag `--preinit-image REF` of
`pit garage preset mysql` and `mariadb`. The output then has `REF` as
the image. All other preset values stay. The flag is opt-in.

Decision 7c: `pit` does not publish ready images in this version (open
question 2).

Risk and revert:

- The init step reads the env one time. A different `MYSQL_DATABASE`,
  user or password in the job has no effect on a pre-initialized
  directory. `pit garage preset` prints a note for this.
- A secret in `--env` goes into the image. The help text says: for CI
  values only, never a real password.
- The data directory matches one server version. An image for another
  minor version can refuse to start. `pit garage preinit` puts the
  server version in a label, and the docs tell the user to build again
  when the tag changes.
- Revert: remove `--preinit-image`. The preset then uses the official
  image.

### 4.2 Item 8: background pull of service images

Evidence `[M]`: install step plus `docker compose up --wait` fell from
27.7 s to 22.4 s (postgres and redis, -19 %) and from 57.2 s to 45.5 s
(mysql and elasticsearch, -20 %), n = 15. The script started
`docker compose pull` in the background before the install step `[C]`.
The install step alone was 12 % slower. The sum was lower.

Limit: a `services:` entry gets no gain. The runner pulls those images
before the first step. The feature is for jobs that start containers in
a step (`docker compose up`, `docker run`, a test library that starts
containers).

Decision 8a: a new command `pit garage prepull`.

- `pit garage prepull IMAGE...` or `pit garage prepull --compose FILE`
  starts the pulls in a separate process and returns at once.
- `pit garage prepull --wait` waits for that process and prints one
  result line for each image. The docs do not make this call
  necessary: a later `docker compose up` waits for the same layers
  `[U]` (check K8).
- A failed background pull does not fail the job. The later start
  pulls again and reports the error. `pit` writes the log of the pull
  to its results folder.

Decision 8b: the feature is opt-in. `pit` cannot know the images of a
job. Action: a new input `prepull` (a multi-line list of images;
default empty). The action step is early in the job, so it is the
correct place to start the pull.

Risk and revert:

- The pull uses CPU and network during the install step (12 % slower
  `[M]`).
- The pull counts against the rate limit of the registry, as a normal
  pull does. It makes no extra pull when the job uses each image.
- `pit` refuses the command when there is no `docker` program (the
  present `no_docker` behavior of `pit garage apply`).
- Revert: remove the input or the command.

### 4.3 Item 10: BuildKit cache mounts between jobs

Evidence `[M]`: an image build with Go cache mounts after a `go.mod`
change fell from 60.7 s to 43.9 s in total (-28 %, n = 15). The build
alone took 12.0 s (-80 %). The other 33 s were the pack step (15.7 s),
the inject step (16.1 s) and the unpack step (1.6 s). The transfer to
the actions cache was 2.4 s and 2.6 s for 289 MB (n = 3). The script
used two helper builds: one copies a folder into the cache mounts, and
one copies the mounts out as a tar stream `[C]`.

Decision 10a: a new command pair.

- `pit garage cache-mounts restore --dir DIR --mount ID=TARGET...`
  fills the cache mounts from DIR with one helper build.
- `pit garage cache-mounts save --dir DIR --mount ID=TARGET...` copies
  the mounts to DIR with one helper build.
- `--builder NAME` selects the builder. The default is the current
  builder. The helper builds and the build of the user must use the
  same builder.
- The transfer of DIR between jobs stays with `actions/cache` in this
  version. `pit` does not use the cache service. The docs show the
  complete sequence: restore DIR, `pit ... restore`, build,
  `pit ... save`, save DIR.

Decision 10b: the feature is opt-in. `pit` cannot know the mount ids of
a Dockerfile. The README credits must name the public work that first
showed this method, when the operator approves the text.

Decision 10c: `pit` writes DIR as a plain folder, not as an archive.
`actions/cache` packs the folder with zstd itself. The measured form
packed the data two times. The gain of this change is `[U]` (check
K10).

Risk and revert:

- The overhead was 33 s `[M]`. A job with a small cache or with a rare
  dependency change can become slower. The docs give the measured
  numbers and tell the user to compare one run with and one without.
- A cache from a pull request of a fork can hold bad build output. The
  present lint rule `shared-cache` (PIT003) covers `actions/cache`
  keys. The docs tell the user to restore only, and not to save, in
  jobs for forks.
- The helper builds need one small base image. `pit` pins it by
  digest.
- Revert: remove the two commands from the workflow.

## 5. Advice: lint rules and docs

`pit stewards lint` gets five new rules. Each rule has the level
`note`. The rule ids are the next free ids when the implementation
starts (PIT012 is the first free id on `main` today `[C]`). The present
suppress comments apply.

Each message gives the measured gain, the workload and the limit, and a
link to the docs section. No rule has a `--fix` action in this version.

| Item | Rule name | Pattern in the workflow | Advice |
| --- | --- | --- | --- |
| 3 | `pip-install` | A `run:` line with `pip install` or `python -m pip install`, and no `uv` in the job | Try `uv pip install` |
| 4 | `npm-cache-shape` | `actions/setup-node` with `cache: npm`, and `npm ci` in the same job | Cache `node_modules`, and run `npm ci` only when the cache has no hit |
| 6 | `pytest-serial` | A `run:` line that starts `pytest` or `python -m pytest`, with no `-n` and no `--numprocesses` | Try `pytest -n auto` with pytest-xdist |
| 9 | `qemu-multiarch` | `docker/setup-qemu-action`, and a `docker/build-push-action` step with two or more entries in `platforms` | Build each platform on its own runner, and merge the manifests |
| 11 | `buildx-load-driver` | `docker/setup-buildx-action` with no `driver` input, and a build step with `load: true`, no `cache-from`, no `cache-to` and one platform | Use the default builder (`driver: docker`, or no setup step) |

### 5.1 Item 3: uv

Evidence `[M]`: the install of wagtail fell from 24.2 s to 3.1 s
(-87 %). Install and tests fell from 70.7 s to 52.5 s (-27 %). A second
requirements set fell from 5.2 s to 1.1 s (-80 %). The flag
`--compile-bytecode` gave no more gain.

Decision: advice only. Rule 3 applies. uv has its own resolver and its
own cache, so a set of versions can differ from pip. `pit` does not put
a `pip` shim in `PATH`. The docs recipe shows the change of one line
and the uv cache folder for `actions/cache`.

### 5.2 Item 4: cache of `node_modules`

Evidence `[M]`: restore of a `node_modules` cache with no `npm ci` took
3.7 s. Restore of `~/.npm` plus `npm ci` took 14.5 s (-77 %). The save
time has n = 1 for each job.

Decision: advice only. The job no longer runs `npm ci` on a cache hit,
so install scripts do not run. The docs recipe has these parts:

- The key holds the hash of the lock file, the Node version, the
  system and the CPU type.
- `npm ci` runs when the cache step reports no hit.
- A warning: a package that puts files outside `node_modules` in its
  install script (a browser download, for example) needs its own cache
  path. A workspace project needs each nested `node_modules` in the
  path list.

A `pit` cache command (`pit stop`) is not in this version.

### 5.3 Item 6: pytest-xdist

Evidence `[M]`: `-n 4` made the SQLAlchemy tests 49 % faster. The
wagtail tests gained 8 % in the passing runs, and 8 of 15 runs had
failed tests. The cause is not known.

Decision: a docs section, and the lint rule `pytest-serial`. The
message says "try", gives the two results, and says that a suite with
shared state (one database, fixed ports, fixed file names) can fail.
The operator can remove this rule before the release (open question
4): `pit` cannot know if a suite is safe, so the rule can be noise.

### 5.4 Item 9: native arm64 runner in place of QEMU

Evidence `[M]`: a two-platform build under QEMU took 259 s (Go) and
543 s (Python). The slower native leg took 29 s and 71 s, and the merge
took less than 0.1 s (-89 % and -87 %). The x64 legs have n = 9. The
start time of the extra jobs is not measured. A Go cross compile took
43.7 s and needs no arm64 runner.

Decision: advice only. The change replaces one job with a matrix and a
merge job. The docs recipe shows the matrix (`ubuntu-24.04` and
`ubuntu-24.04-arm`), the push by digest and the merge with
`docker buildx imagetools create`. The docs name the third way for Go:
a cross compile in the Dockerfile. The docs state that the price and
the queue time of the arm64 label are not measured.

### 5.5 Item 11: default builder for `--load`

Evidence `[M]`: a cold build with `--load` took 85.8 s with a
`docker-container` builder (with 4 s of builder setup) and 52.9 s with
the default builder (-38 %, n = 14 and 11). The warm gain was 0.9 s.

Decision: advice only. The default builder has no `gha` or registry
cache export and no multi-platform build, so the rule matches only
jobs that use none of them. The message names these two limits.

## 6. Bench checks

Each check is a script in the bench repository, in a new folder
`experiments/x3-keep/`, with a workflow that starts by hand. Each check
uses the released or the candidate `pit` binary and the real action,
not a shell copy of the feature. The plan is 5 rounds in each of 3
jobs, variants in turns, on `ubuntu-24.04` and `ubuntu-24.04-arm`.

Pass rule: the median gain is 10 % or more of the stated metric, in at
least 2 of 3 jobs, and each "must be true" line holds. A feature that
fails its check does not ship. The docs state only numbers from these
checks and from X3.

| Check | Item | Measure | Must be true |
| --- | --- | --- | --- |
| K1 | 1 | `go test ./...` of cli/cli and of one more Go project, warm GOCACHE from `actions/cache`, real `actions/checkout`: off, `fixed`, `blob`. Count of cached packages. Time of `pit undercut stable-mtime`. Time of the next `git status` | `blob` gives a cache miss for a test data file that changes and keeps its size. `fixed` gives a hit there (the documented risk). `git status` shows no change |
| K2 | 2 | A job with `actions/setup-go` and `actions/setup-node` for versions that are not in the image: time of the two steps, off and `--igzip`. `command -v igzip` on the two images. Time of `--igzip=install` | Net gain with the shim setup time in the sum. `tar -czf` output is the same bytes with and without the shim |
| K3 | 3 | Docs recipe on two projects: install time and test result, pip and uv | The tests pass with the two tools. The lint rule matches the pip job and not the uv job |
| K4 | 4 | Docs recipe on nest: restore plus install, `~/.npm` shape and `node_modules` shape, real `actions/cache`, save time with n = 15 | Build and tests pass after a cache hit. A changed lock file gives no hit |
| K5 | 5 | `npm ci` warm and cold on helmet and nest with `pit undercut` from the action: `--npm-env off` and default | `npm audit` as a direct command prints its report. A variable that the user set stays. One run with pnpm: record the effect only |
| K6 | 6 | No new timing. The lint rule on 20 public workflows that run pytest | The count of matches and the count of wrong matches are in the result file. The operator reads them (open question 4) |
| K7 | 7 | A real job with `services:` for mysql and mariadb: time of "Initialize containers" with the official image and with an image from `pit garage preinit` (pull time in the sum). Time of `pit garage preinit` | The first query works. A job env that differs from the image gives the documented behavior. Net gain with the pull time |
| K8 | 8 | The two X3c stacks with the `prepull` input of the action, then install, then `docker compose up --wait`: total time | A bad image name does not fail the job before the start step. `docker compose up` during a running pull does not pull a layer two times |
| K9 | 9 | Docs recipe as a real workflow (matrix and merge job): time from the start of the workflow to the merged manifest, against the QEMU job | The manifest has the two platforms. The lint rule matches the QEMU workflow |
| K10 | 10 | The X3c workload with `pit garage cache-mounts` and real `actions/cache`: total time of restore, build and save, against no cache. Folder form against archive form | The build compiles 0 packages after a restore with no change. Net gain for the `go.mod` change case |
| K11 | 11 | No new timing for the gain. The lint rule on workflows with and without cache export | The rule does not match a job with `cache-to`, `cache-from` or two platforms |

K1, K2, K5, K7, K8 and K10 are release gates for their features. K3,
K4, K9 and K11 are gates for the docs recipes and the lint rules. K6 is
input for a decision.

## 7. Not in this version

These X3 results have the verdict MAYBE, or they are KEEP results with
no setting. `pit` gets no feature for them in this version.

| Result | Gain `[M]` | Reason |
| --- | --- | --- |
| zlib-ng with `LD_PRELOAD` | pip install -27 %, git clone -11 % | A different libz for the whole job is a larger risk than a `gzip` shim. It needs its own safety checks |
| Lean `apt-get update` | -33 % (0, 34 and 14 % in the jobs) | No gain in one of three jobs. A package from a removed source is not found |
| THP `always` | Go build -13 %, cargo -8.5 % | The loss for databases is not measured. `pit telemetry` reports `thp_always` as a warning today |
| arm64 runner for a plain build | hugo -17 % (4 to 38 %), ripgrep +2 % | Not a paired comparison. The gain depends on the x64 host |
| `go test -vet=off` | build part -12.5 % | It removes a check. It is safe only when another job runs `go vet` |
| `PIP_COMPILE=0` | install -30 %, install and tests -8 % | The first import is slower. uv gives more |
| Parallel jobs for node-gyp | -52 %, -6 % and 0 % | A gain for one of three projects |
| ccache for native builds | -93 % to -98 % | An upper bound: all hits, and no restore or save time |
| `COVERAGE_CORE=sysmon` on Python 3.12 | line coverage -64 % | Branch coverage failed in each run. Python 3.13 is not measured |
| Coverage on Python 3.14 | The default core is 64 % faster than ctrace | KEEP, and no setting is necessary. One line in the docs |
| python-build-standalone interpreter | -19 %, -14 % | The interpreters differ in more than one property. The download time is not counted |
| Host Go caches in the image build | total about -36 % | It needs the same flags in the host build and in the image build |
| `COPY --link` | rebase -86 %, cold -3 % | A gain only when a base layer changes |
| `gha` layer cache, `mode=min` | no change -98 %, source change +8 % | A gain only for a tree with no change. Other modes are slower |
| Default builder, warm build | -29 % (0.9 s) | The gain in seconds is small. Item 11 covers the cold case |

Results with the verdict NO are in the three result files. This
document does not repeat them.

## 8. Docs changes

- README of `pit`: sections for `pit undercut stable-mtime`,
  `--igzip`, `--npm-env`, `pit garage preinit`, `pit garage prepull`
  and `pit garage cache-mounts`. Each section has the measured number,
  the workload and the limit.
- A new docs page "Speed recipes" with the five advice items (uv,
  `node_modules` cache, pytest-xdist, native multi-arch, default
  builder). Each lint message links to its section.
- README of the action: the inputs `stable-mtime`, `igzip`, `npm-env`
  and `prepull`.
- CHANGELOG: one entry for each feature. The entry for `--npm-env`
  states the change of the default and the way to set it off.
- The "Safety" section of the README: the wrong-hit risk of
  `stable-mtime fixed`, and the rule for secrets in
  `pit garage preinit`.

## 9. Task list for the implementation plan

Each task starts with its bench check script (measure before you
build). The order puts the smallest risk first.

1. Bench: the folder `experiments/x3-keep/`, the workflow and the
   scripts K1 to K11 that can run against a `pit` binary from a branch.
2. `--npm-env` in `pit undercut`, and the action input. Run K5.
3. `pit undercut stable-mtime` with the two modes, and the action
   input. Run K1. Decide the default mode.
4. `--igzip` with the `pit` shim, and the action input. Run K2.
5. `pit garage prepull`, and the action input. Run K8.
6. `pit garage preinit` and `--preinit-image`. Run K7.
7. `pit garage cache-mounts`. Run K10.
8. The five lint rules with test workflows. Run K3, K4, K6, K9, K11.
9. Docs, the speed recipes page, CHANGELOG.
10. Release: `pit` first, then the action with the new default
    version.

Tasks 2 to 8 do not depend on each other. Each is one pull request.

## 10. Risks, and what `pit` refuses

| Risk | Rule in `pit` |
| --- | --- |
| A wrong `go test` cache hit | `stable-mtime` is opt-in. The `fixed` mode prints one warning line. `blob` becomes the default only after K1 |
| A different `gzip` breaks a tool | The shim uses `igzip` for plain decompression only. All other calls go to the system `gzip` |
| A package install on a persistent runner | `--igzip=install` is refused there |
| The user depends on the audit summary | `--npm-env off`, and a CHANGELOG entry |
| A secret in a pre-initialized image | `pit garage preinit` prints a warning for each `--env`. `pit` pushes nothing |
| A background pull hides an error | The pull never fails the job. The log is in the results folder |
| A bad build cache from a fork | Docs rule: restore only in jobs for forks. `pit` does not save to the cache service |
| Advice that is wrong for a project | Each rule has the level `note`, a "try" text and the limit of the measurement |

`pit` does not do these things in this version: replace `pip`, add
flags to `pytest`, change the workflow file, change the builder of
Docker, publish images, or talk to the cache service.

## 11. Open questions for the operator

1. npm quiet variables on by default: is a change of the log text for
   each present user acceptable in a minor version? The other choice
   is opt-in for one version.
2. Pre-initialized images: must `pit` publish ready images for mysql
   and mariadb in the registry of the organization? This gives the
   gain with no build step for the user. It adds a weekly build, a
   license review for the redistribution of the database images, and a
   new thing that users must trust.
3. igzip: when the runner image has no `igzip`, must the `pit` release
   hold an `igzip` program (built from ISA-L, with checksums)? The
   other choice is the package install, or no feature.
4. The `pytest-serial` rule: keep it as a note, or keep pytest-xdist in
   the docs only? K6 gives the count of wrong matches.
5. `pit garage cache-mounts`: is `garage` the correct command group?
   The other choice is to wait for a `pit stop` cache command and to
   ship a docs recipe now.
6. Version: do all features go in one release (0.4.0), or does each
   feature ship when its check passes?
7. The X3 result files are on three branches of the bench repository
   and are not merged. This document and the future docs cite them.
   Does the operator merge them first?
8. The tags `x3c-*` in the bench cache registry are still there. The
   token on the build host cannot delete them. This is not a part of
   this design, but K10 must not add more tags.

## Coordinator rulings (2026-12-04)

These rulings answer the open questions. The operator can change them.

1. npm quiet variables are opt-in for v0.4.0. A later version can make them the default after K5.
2. PitCrew does not publish preinit images. `pit garage preinit` builds the image in the user's own job or registry. K7 decides if the feature ships at all.
3. If the runner image has no `igzip`, pit installs `isal` with apt. K2 measures the net gain with the install time included. If the net gain is 0 or less, the feature does not ship.
4. pytest-xdist stays in the docs only. There is no `pytest-serial` lint rule.
5. `cache-mounts` ships as a docs recipe now. A pit command waits for a later cache design.
6. v0.4.0 contains each feature whose bench check passes. A feature with a failed check waits for a later version.
7. The X3 results are merged on bench main (bench#5, #6, #7).
8. Registry clean-up of `x3c-*` tags is an operator item.
9. The credit text for the cache-mount method waits for operator approval. The docs recipe does not ship before that.
