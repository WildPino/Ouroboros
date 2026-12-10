# Ouroboros: Design

This document describes what Ouroboros does and how. It is the reference for
implementation: if code and this document disagree, one of them is a bug.

## 1. Goals and non-goals

### Goals

1. Keep versioned backups of configured folders and volumes on a dedicated
   partition, unattended.
2. Use the partition as fully as possible: maximum history that fits, while
   always leaving a configured free-space margin.
3. Delete history oldest-first, never below configured safety limits.
4. Never leave the repository in an inconsistent state, even on power loss,
   full disk or interrupted runs.
5. Keep backups readable with plain `restic`, without Ouroboros.

### Non-goals (v1)

- A new archive or compression format. Storage is delegated to restic.
- Cloud or remote repositories (planned later as mirroring).
- Linux and macOS support (the core is portable, platform code is not; planned later).

## 2. Architecture

Two builds of the same Go code: `ouroboros.exe`, the command line, and
`Ouroboros.exe`, the graphical interface and installer, which carries the
command line build and `restic.exe` inside it (§12). No other runtime
dependency: the interface uses WebView2, part of Windows 10 and 11.

```
cmd/ouroboros/            CLI entry point (subcommands)
cmd/ouroboros-app/        Ouroboros.exe entry point: window, setup, uninstaller
internal/payload/         files embedded in Ouroboros.exe, with their checksums
internal/config/          TOML parsing, defaults, validation, size/duration types
internal/backend/         Backend interface + shared types
internal/backend/restic/  restic implementation (process runner, JSON parsing)
internal/space/           free space, repo size, growth predictor, planner, ballast
internal/scheduler/       due-job computation, run orchestration
internal/state/           persistent state and history (atomic writes)
internal/lock/            single-instance lock (named mutex)
internal/secret/          repository password storage (DPAPI)
internal/platform/windows Task Scheduler, Event Log, disk APIs, privileges
internal/logging/         structured logs, rotation
internal/gui/             window, embedded web interface, bridge to the CLI
internal/setup/           installation into Program Files, uninstallation
```

### 2.1 Backend interface

All storage operations go through one interface so that other engines (Kopia,
Borg on Linux) can be added later without touching the planner.

```go
type Backend interface {
    Version(ctx context.Context) (string, error)
    Init(ctx context.Context) error
    Backup(ctx context.Context, job Job) (BackupResult, error)
    EstimateBackup(ctx context.Context, job Job) (uint64, error) // dry run
    Snapshots(ctx context.Context, filter SnapshotFilter) ([]Snapshot, error)
    Forget(ctx context.Context, ids []string) error
    Prune(ctx context.Context, opts PruneOptions) (PruneResult, error)
    Check(ctx context.Context, opts CheckOptions) error
    Restore(ctx context.Context, opts RestoreOptions) error
    Tag(ctx context.Context, id string, add, remove []string) error
}
```

`BackupResult` carries at least: snapshot ID, start/end time, files new/changed/
unmodified, bytes processed, bytes added (uncompressed) and bytes added (packed,
i.e. actual growth on disk).

### 2.2 restic backend

- Minimum restic version: 0.17. Checked by `doctor` and at startup.
- Every invocation uses `--json` where available and parses the output; no
  scraping of human-readable text.
- Password is supplied via `--password-command "ouroboros.exe internal password"`
  so it never appears in environment variables, command lines or logs.
- Repository created with format version 2 (compression support).
- Backup flags: `--compression <config>`, `--use-fs-snapshot` when `vss = true`,
  `--tag ouroboros --tag job:<name>`, `--host <hostname>`,
  `--iexclude` / `--iexclude-file` (case-insensitive, like Windows paths),
  `--read-concurrency` and `--pack-size` from the memory profile.
- Snapshots are attributed to jobs exclusively through the `job:<name>` tag.
- Pinned snapshots carry the tag `ouroboros:pinned`.
- Never use `--no-lock`. Never touch files inside the repository directly.
- A restic process killed by a crash or a power loss leaves its lock in the
  repository, and restic does not remove it by itself before exclusive
  operations (prune, check). When a command fails because the repository is
  locked, Ouroboros runs `restic unlock` without `--remove-all`, which removes
  only stale locks (process gone from this host, or not refreshed for 30
  minutes), and retries the command once. The lock of a running process is
  never removed.
- Exit codes are mapped to typed errors (wrong password, repository locked,
  repository missing, partial backup with unreadable files, fatal).
  restic exit code 3 (some source files unreadable, snapshot still created) is
  a warning, not a failure.

### 2.3 Process execution

- Child processes are started with a job object so they die with Ouroboros.
- Every call has a context with a timeout, configurable per operation in
  `[timeouts]` (`backup`, `prune`, `check`, `restore`, and `other` for init,
  snapshots, forget and tag). The defaults (3d, 1d, 2d, 3d, 15m) only stop a
  hung process; they do not limit normal work.
- stdout is streamed and parsed line by line; stderr is captured for logs.
- Process priority for backups: below normal (configurable), so the PC stays
  responsive.

## 3. Space management

This is the core of the project. All of it lives in `internal/space` and must
be pure, deterministic logic wherever possible, with I/O behind interfaces so
it can be unit tested exhaustively.

### 3.1 Measurements

- **Free space**: `GetDiskFreeSpaceExW` on the repository path (works for drive
  letters and mounted folders). Abstracted as `FreeSpaceProvider`.
- **Repository size**: sum of file sizes under the repository directory
  (fast directory walk), not `restic stats` (slow on large repos).
- **Ballast**: size of the ballast file, counted as reclaimable.

### 3.2 Targets

From config:

- `min_free`: absolute (`"50GB"`) or percentage of the partition (`"10%"`).
  The free space that must remain after every operation.
- `max_repo_size` (optional): hard cap on repository size even if the
  partition has more room.
- `keep_min_snapshots`: per job, the newest N snapshots are never deleted.
- `protect_newer_than`: snapshots younger than this are never deleted.
- Pinned snapshots are never deleted automatically.

### 3.3 Growth prediction

Before each backup the planner needs an estimate `G` of how much the repository
will grow.

- History available: `G = max(packed bytes added in the last 10 regular runs
  of this job) × growth_factor` (default 1.5). A regular run is a successful
  backup that is neither a first backup nor an unusual one (§3.10). With no
  regular run yet, `G = 0`: the margins of §3.4 still apply, and a backup
  that does not fit goes through §3.9.
- A first backup is the job's first successful backup, or the first one
  after its folders or excludes changed: each history line of a backup
  records a fingerprint of the job's paths, excludes and exclude file
  (order and letter case ignored). History lines written before
  fingerprints existed count as unchanged. A first backup reads everything
  new, so it says nothing about the usual growth.
- First run of a job (no successful backup at all): add up the sizes of the files the backup would read,
  from the folder listings alone, applying the job's exclude patterns as
  restic does and following no links or junctions; use that (uncompressed, an
  upper bound) × `first_run_factor` (default 1.0). If that is larger than what
  the partition can ever hold, fail early with a clear error instead of
  deleting history. `restic backup --dry-run` would give a closer figure but
  reads every file: on a large drive it takes as long as the backup, and is
  lost when the computer stops before the backup starts. With a negated
  pattern (`!...`) no pattern is applied, so the estimate stays an upper
  bound.

### 3.4 Required free space

```
need = G + min_free_bytes + prune_headroom
```

`prune_headroom` (default 2% of partition, minimum 1 GB) is the space prune
needs to write repacked data before deleting old packs.

If `max_repo_size` is set, also require `repo_size + G ≤ max_repo_size`.

### 3.5 Reclaim algorithm

Input: bytes to free `D`. Output: snapshots forgotten, bytes actually freed.

1. List all snapshots (all jobs, this host). Build the candidate list by
   removing: the newest `keep_min_snapshots` per job, snapshots newer than
   `protect_newer_than`, pinned snapshots.
2. Sort candidates oldest first (by snapshot time, tie-break by ID).
3. Batch size `b = 1`.
4. Loop:
   1. If no candidates left: stop, report `ErrCannotReclaim` with details
      (how much was freed, how much was still needed). The backup for this job
      is skipped. Protected snapshots are **never** deleted to make room.
   2. Take the oldest `b` candidates, `forget` them.
   3. `prune --max-unused 0` (under pressure all unused space is reclaimed).
      If free space is below `prune_headroom`, delete the ballast first.
   4. Measure free space again. If `free ≥ need`: stop, success.
   5. `b = min(b × 2, 16)`. Repeat.
5. Recreate the ballast if it was deleted and space allows.

Rationale: with deduplication, the space freed by deleting a snapshot cannot be
known in advance (most of its data may be shared with newer snapshots).
Measuring after each prune is the only reliable method. Exponential batching
keeps the number of slow prune runs logarithmic.

`ouroboros reclaim --dry-run` prints the candidate list and the order of
deletion without changing anything.

### 3.6 Normal-operation pruning

When there is no space pressure, restic `prune` runs at most once per
`prune_interval` (default 7 days) with `--max-unused 5%` to keep the repository
tidy without heavy repacking.

### 3.7 Optional time-based retention

`[retention]` (`keep_hourly`, `keep_daily`, `keep_weekly`, `keep_monthly`,
`keep_yearly`) uses the semantics of `restic forget --keep-*`, applied to each
job separately: walking from the newest snapshot, each rule keeps the newest
snapshot of each of the last N hours/days/weeks/months/years, in local time.
It runs before capacity checks. Empty by default: capacity alone decides.

The selection is computed by the space manager, not by restic, so that the
protections of §3.5 hold here too: the `keep_min_snapshots` newest of each
job, snapshots newer than `protect_newer_than` and pinned snapshots are never
forgotten, whatever the rules say. Retention only forgets; the following
space check prunes the forgotten data before deleting anything else.

### 3.8 Ballast file

A file of `reserve_file_size` (default 2 GB, `0` disables) on the repository
partition, next to the repository directory: `<repository path>.ballast`
(for `B:\ouroboros`, `B:\ouroboros.ballast`). For this reason the repository
cannot be the root of a drive or share. It guarantees that prune can run even if the disk is
completely full. Created by `init`, recreated after each reclaim.

### 3.9 Out-of-space during backup

A failed backup is treated as out of space when the free space measured right
after the failure is below `prune_headroom`. Measuring works in every Windows
language and does not depend on restic's error text.

restic does not fail at once when a write fails: it retries for about 15
minutes. While a backup runs, Ouroboros measures the free space on the
repository partition every 5 seconds. If it stays below two packs (twice the
resolved pack size, §7) for 60 seconds, restic is stopped and the backup is
treated as failed on a full disk. The lock restic leaves behind is stale and
is removed before the next operation (§2.2).

If a backup fails because the disk is full, it is first checked as in
§3.10: if it counts as unusual, the deletion hold starts, the ballast is
deleted and `prune` removes the interrupted backup's data, nothing is
forgotten, and the backup is not retried. Otherwise:

1. Delete the ballast.
2. Run `prune` (removes packs left by the interrupted backup).
3. Run the reclaim algorithm with `D` = previous prediction × 2.
4. Retry the backup once. If it fails again, report and stop.

### 3.10 Unusual growth

A backup is unusual when it is not a first backup (§3.3) and its packed bytes
added exceed `max(surge_factor × typical, surge_min)`, where `typical` is the
largest packed bytes added among the job's last 10 regular runs (0 when there
is none). Defaults: `surge_factor = 10`, `surge_min = "1%"` of the partition.
`surge_factor = 0` disables the check.

Damaged or encrypted files look like this, since nothing deduplicates against
the previous versions. A large legitimate change does too (a new folder of
photos), so the program cannot decide alone and asks.

When a backup is unusual:

1. Its snapshot is kept, marked unusual in the history, and never used by
   the prediction.
2. A deletion hold starts, recorded in `state.json` with the job, the time,
   the bytes added, the typical bytes and the snapshot ID. A hold already in
   force is kept: it dates the earliest suspicious backup.
3. It is reported as an error: log, Event Log, `status`, the window.

While the hold lasts, nothing is forgotten automatically:

- the reclaim algorithm (§3.5) forgets nothing; when the room is missing it
  reports `ErrOnHold` and the backup is skipped, like `ErrCannotReclaim`;
- the post-backup space check prunes only (unreferenced data), and may
  leave free space below `min_free`;
- time-based retention (§3.7) does not run;
- the full-disk recovery (§3.9) prunes the interrupted backup's data and
  does not retry.

Backups that fit in the free space go on, so new files are still protected.
Routine prune and `check` go on: they delete only unreferenced data.
Deleting a removed job's versions (`forget-job`) is a request by the user and
stays allowed.

A full disk during a backup is also checked: if the free space measured
before the backup minus the free space when it failed exceeds the threshold
above, the backup counts as unusual and the hold starts before the
recovery, so no old snapshot is forgotten to make room for it.

The hold ends only when an administrator releases it: the button in the
window (with the confirmation message box of §12.5) or `ouroboros
release-hold`, which takes the run lock. `release-hold --dry-run` shows the
hold and the snapshots a reclaim would forget now. It never ends by itself:
during an attack the damage keeps going, and a time limit would let it reach
the old versions.

### 3.11 Notifications

Backups that stop silently are found only when a restore is needed. Problems
that need the user are therefore shown as Windows notifications, even when
nobody opens the window.

Every run, and `install`, `pause`, `resume` and `release-hold`, computes the
alerts and writes them to `notices\alerts.json` in the configuration
directory:

| Alert | When |
|---|---|
| `hold` | a deletion hold is in force (§3.10) |
| `failing` | a job's last attempt failed and its last success, or its first attempt if it never succeeded, is more than 1 day old |
| `stale` | a job has no success for `max(3 × interval, 1 day)` without failing: the runs could not even try, as with the backup drive unplugged |
| `check_failed` | the last repository check found problems |

The file holds job names, times and kinds, and when `pause` paused the
automatic backups; no paths and no error text. Its folder is readable by
local users (`BUILTIN\Users`) and writable only by SYSTEM and
Administrators; the configuration directory around it stays closed, and
users reach the file by its full path. A run also writes it when it could
not open the repository, the case it must report. When the set of alerts
or the pause changes, the run writes event 100 (information) to the Event
Log.

A second scheduled task, `\Ouroboros\Notify`, runs
`bin\ouroboros-notify.exe --config PATH` for the group `BUILTIN\Users`, in
the session of each signed-in user, with that user's rights: 10 minutes
after sign-in, so that a computer that was off has run first; every day at
18:00, or as soon as possible after; and on event 100, so a new problem is
shown within a minute. `ouroboros-notify.exe` is a windowed program (no
console flash) with an `asInvoker` manifest. It reads the file and adds two
alerts of its own:

- `paused`: automatic backups paused for more than 7 days; while paused,
  `failing` and `stale` are expected and not shown;
- `silent`: no run has written the file for 2 days, and Windows has been
  on for more than 1 hour: the scheduled run does not run.

It shows one notification for the alerts not shown in the last 20 hours,
led by the most serious, and records what it showed in
`%LOCALAPPDATA%\Ouroboros\notified.json`. An alert no longer in force is
forgotten and shown again if it returns. The notifier never needs the
password or the repository.

Windows shows notifications only for a known application ID,
`SirProjects.Ouroboros`: the Start menu shortcut that setup creates carries
it. Without the shortcut, as after an installation from the command line,
the notifier registers the ID for the user
(`HKCU\Software\Classes\AppUserModelId`) with the display name. Windows
Settings turns the notifications off per application, so there is no
option for it.

A click on a notification opens Ouroboros. The shortcut alone does not do
it: Windows reports the click to the COM class named by the shortcut's
`System.AppUserModel.ToastActivatorCLSID`, `{4FDF17BB-E3F0-4586-AF93-11D9FFDB84B3}`.
Setup registers `bin\ouroboros-notify.exe` as its local server under
`HKLM\SOFTWARE\Classes\CLSID`, which only administrators can change, like
the file it names. Windows then starts the notifier with `-Embedding`; it
serves the class for up to 30 seconds and, on the click, starts
`Ouroboros.exe` from the folder above its own through the shell, which asks
for administrator rights. What the notification sends back is ignored. An
installation from the command line has no `Ouroboros.exe` to open, so it
registers no class and a click only closes the notification.

The notifications are shown through `git.sr.ht/~jackmordaunt/go-toast/v2`
(MIT or Unlicense, pure Go), with its COM path only: not its PowerShell
fallback, which writes a script to the temporary folder and runs it, and
not its activation registration, which writes per-user keys with its own
class ID shared by every program using the library. Its activation object
is used, with the class ID above.

## 4. Scheduling

- One Windows scheduled task, `\Ouroboros\Tick`, runs `ouroboros run` every
  15 minutes (configurable), as `SYSTEM`, with highest privileges, "run as soon
  as possible after a scheduled start is missed". With `run_on_battery = false`
  (default) the task does not start on battery power; a run already in
  progress is never stopped by unplugging, since restic would be killed and
  the work lost.
- A second task, `\Ouroboros\Notify`, shows notifications in the session of
  each signed-in user (§3.11). `install` registers both; `pause` and
  `resume` change only the first.
- `ouroboros run` acquires a global named mutex `Global\Ouroboros`; if already
  held, it exits immediately with code 0 (another run in progress). The
  mutex is created with access for SYSTEM and Administrators only, so that
  an administrator sees a run of the scheduled task; a mutex that exists
  but cannot be opened counts as held. While a run backs up a job, `status`
  shows that job as running rather than as a failed attempt.
- A job is due when `now ≥ last_success + interval`, or, if the last attempt
  failed, when `now ≥ last_attempt + retry_after` (default 30 min). After a
  failure only `retry_after` counts, so a failing job is retried every
  `retry_after` instead of on every tick. An attempt with no recorded outcome
  (the process was killed) counts as failed. A job that never ran is due
  immediately.
- If a recorded time lies more than 5 minutes in the future (the system clock
  was set back), the task is due: waiting for the clock to catch up could stop
  backups for an arbitrary time.
- Jobs run sequentially, in config order.
- Maintenance tasks (normal prune, `check`) run after jobs, when due. Their
  timestamps record the last success; a failure is recorded apart and
  retried after `retry_after`, like a failed job, so it is reported at that
  pace and not on every tick, and a new repository is not left unchecked
  for a whole interval. Right after `init` both are due.
- `run --job NAME` runs only that job (when due, or always with `--force`)
  and skips maintenance.

## 5. State

Stored in `%ProgramData%\Ouroboros\`:

| File | Content |
|---|---|
| `ouroboros.toml` | configuration |
| `secret.bin` | repository password, DPAPI machine scope; ACL: SYSTEM + Administrators only |
| `state.json` | per job: last attempt, last success, last error; maintenance timestamps; the deletion hold (§3.10), if any |
| `history.jsonl` | one line per backup/reclaim/prune/check with stats (used by the predictor and `status`) |
| `logs\` | rotated log files |
| `notices\alerts.json` | the alerts for notifications (§3.11); the only file local users can read |

All writes to `state.json` are atomic (write temp file, flush, rename).
`history.jsonl` is append-only; corrupted trailing lines are ignored on read.

## 6. Security

- Password stored with DPAPI (`CryptProtectData`, `CRYPTPROTECT_LOCAL_MACHINE`)
  plus a restrictive ACL. `init` reminds the user to record the password
  elsewhere.
- The password is never logged, printed, passed as an argument or placed in an
  environment variable.
- The scheduled task runs as SYSTEM; the config directory is writable only by
  Administrators so that a normal user cannot change what SYSTEM executes.
- `restic_path` in config must be an absolute path to a file writable only by
  Administrators; `doctor` warns otherwise.
- With `restic_path` empty, the task finds restic on the machine PATH, not on
  the PATH of the user who runs `install`. `install` refuses, and `doctor`
  fails, when restic is not on the machine PATH, and name the path to set in
  `restic_path`.

`init`:

- must run as Administrator, otherwise `secret.bin` could not be protected;
- requires a password of at least 8 characters that does not start or end
  with spaces (restic trims the output of the password command, so they would
  be lost);
- refuses to run when the repository directory exists and is not empty, or
  when `secret.bin` already exists; if creating the repository fails, the
  password it just stored is removed again;
- skips the ballast with a warning (exit code 3) when creating it would leave
  less than `min_free`.

## 7. Performance and memory

`[performance] memory_profile`:

| Profile | read concurrency | pack size | notes |
|---|---|---|---|
| `low` | 2 | 16 MiB | small machines |
| `auto` (default) | based on CPU count and free RAM | 32 MiB | |
| `high` | min(16, CPUs) | 64 MiB | large-RAM machines, fast disks |

`auto` reads with half the CPUs, between 2 and 8, and 32 MiB packs. restic
keeps about two packs per reader in memory, so readers are lowered, and then
the pack size to 16 MiB, until that stays within a quarter of the free RAM.
Below 1 GB of free RAM `auto` behaves like `low`. If the free RAM cannot be
read, it is not taken into account.

Explicit `read_concurrency` / `pack_size_mb` override the profile. Gains are
mostly for many small files and NVMe sources; compression ratio is not
affected.

`process_priority`: `idle`, `below_normal` (default), `normal`.

## 8. Integrity

- `check_interval` (default 7 days): `restic check`.
- `check_read_data_interval` (default 30 days): `restic check
  --read-data-subset=<check_read_data_percent>%` (default 5%), so over months
  all data gets read back.
- Failures are logged as errors and to the Windows Event Log.

## 9. Logging and reporting

- Structured logs (`log/slog`), text format in files, rotation by size and age.
- Errors and warnings also go to the Windows Event Log, source `Ouroboros`;
  event 100 (information) marks a change of the alerts to notify (§3.11).
- `ouroboros status` shows: per job last success/failure, next due time,
  snapshot count, oldest snapshot date (history depth), partition usage,
  repository size, predicted next growth, the deletion hold (§3.10).
- Exit codes: `0` ok, `1` error, `2` config error, `3` completed with warnings,
  `4` could not reclaim enough space, `5` deletions on hold after an unusual
  backup (§3.10). A failure outranks the hold, which outranks `4` and `3`.

## 10. Configuration reference

See `ouroboros.example.toml`. Sizes accept `B, KB, MB, GB, TB` (powers of
1024) or `%` where documented. Durations accept Go syntax plus `d` (days):
`"30m"`, `"6h"`, `"7d"`.

Validation rejects: overlapping job names, empty paths, relative paths,
a repository path inside a backed-up path, `min_free` ≥ partition size,
unknown keys. All problems are reported together.

Further rules:

- `repository.path` must be a folder, not the root of a drive or UNC share
  (the ballast file lives next to it, see §3.8).
- At least one `[[job]]` is required. Each job needs an `interval`; there is
  no default. `vss` defaults to `true` when omitted.
- Job names may contain only letters, digits, `.`, `_` and `-`, and must start
  with a letter or digit, because they become restic tags (`job:<name>`).
  Names are compared case-insensitively when checking for duplicates.
- `keep_min_snapshots` ≥ 1, so the newest snapshot of a job is never deleted.
- `growth_factor` ≥ 1.0; `first_run_factor` > 0.
- `surge_factor` is 0 or at least 2.
- `tick` ≥ 1 minute (the Task Scheduler minimum repetition interval).
- `pack_size_mb` is 0 (from profile) or between 4 and 128 (restic limits).
- Percentages are accepted only for `min_free`, `prune_headroom` and
  `surge_min`;
  `max_repo_size` and `reserve_file_size` must be absolute.
- The configuration file may be UTF-8 (with or without BOM) or UTF-16 with
  BOM, which is what Windows PowerShell 5.1 writes when redirecting output.

`config validate` exits with code 3 (warning) when the repository partition
cannot be reached, because the `min_free` check against the partition size is
then skipped.

## 11. Testing strategy

- **Unit**: planner, candidate selection, predictor, config parsing, restic JSON
  parsing (with recorded fixtures), state persistence. Fake `Backend` and fake
  `FreeSpaceProvider`.
- **Simulation**: a fake backend that models a repository with shared chunks
  and a fixed-size disk; run hundreds of simulated days with random data churn
  and assert invariants (see below).
- **Integration**: real restic on temporary directories (skipped if restic is
  not installed).
- **End to end (manual, documented)**: small VHDX mounted as a drive letter to
  test real disk-full behaviour.

Invariants that must hold in every test:

1. Free space after any completed run ≥ `min_free`, unless reclaim reported
   failure or a deletion hold is active.
2. Protected snapshots (min count, recent, pinned) are never deleted.
3. Deletion order is strictly oldest first among candidates.
4. No restic command runs concurrently with another on the same repository.
5. The repository passes `restic check` after any simulated interruption.
6. While a deletion hold is active, no snapshot is forgotten except by
   `forget-job`.

## 12. Graphical interface and installer

The goal is a program a non-technical user can download and use without a
terminal, a text editor or a separate restic installation.

Status: approved by the owner at the end of ROADMAP phase M8.0. The
questions in §12.8 are settled; changes follow the usual rule of an owner's
approval in the same commit.

### 12.1 What the user sees

1. They download one file, `Ouroboros.exe`, and double-click it. Windows asks
   for administrator rights (§12.3).
2. The first time, a guided setup asks three things:
   - where to store the backups: a list of drives with their free space, then
     a folder on the chosen one (default `<drive>:\Ouroboros`); the system
     drive is shown with a warning;
   - what to back up: Documents, Desktop and Pictures of the user who opened
     the program, preselected, plus any folder added with the Windows folder
     picker;
   - the repository password, twice, with the reminder to write it down.
3. Setup installs the program (§12.4), writes the configuration, creates the
   repository, installs the scheduled task and starts the first backup.
4. Later, double-clicking `Ouroboros.exe` or the Start menu entry opens the
   main window:
   - per job: last result, next run, number of snapshots, a "Back up now"
     button;
   - the backup partition: used, free, the `min_free` margin, history depth;
   - recent warnings and errors from the history;
   - automatic backups on or paused;
   - during a deletion hold (§3.10), a red box at the top: which backup
     changed, how much it added against the usual, the advice to restore
     from a version made before it if the change was not expected, a
     "Restore..." button and an "It was expected, continue" button that
     releases the hold after a native confirmation.
5. Jobs can be added, edited (folders, excludes, interval, VSS) and removed.
   Advanced settings (space margins, retention, performance) sit on a separate
   page with the defaults shown.
6. Restore: choose a job and a snapshot by date, browse its folders, tick
   files and folders, choose a target folder (default: a new folder on the
   desktop) and restore. Restoring over the original location needs an extra
   confirmation.
7. Uninstall from the window or from Windows "Installed apps".

The scheduled task keeps doing all the work; closing the window changes
nothing. The command line stays available for scripts and advanced users.

### 12.2 One download, two programs

A Windows executable is either a console or a windowed program. A console
program opens a terminal window when double-clicked; a windowed program
cannot be used properly from a terminal (the shell does not wait for it and
it cannot read a password from the console). Therefore:

- `ouroboros.exe` is the command line, a console program, as today. The
  scheduled task runs it.
- `Ouroboros.exe` is a windowed program: the window, the setup and the
  uninstaller. It embeds `ouroboros.exe`, `ouroboros-notify.exe` (§3.11) and
  `restic.exe` and writes them out
  during setup. It never runs restic itself: every action that touches the
  repository runs the installed `ouroboros.exe` with the same commands a user
  would type, with `--json` output for the window to read. One code path,
  already tested, does the work.

The release publishes `Ouroboros.exe` (the download for users) and the zip of
the command line alone, with SHA-256 checksums for both.

restic is the official release binary of a pinned version, downloaded by the
release workflow and checked against a SHA-256 recorded in the repository. Its
BSD-2-Clause license is installed next to it. A development build embeds no
restic and uses `restic_path` or `PATH` as today.

The licenses of everything compiled into the three programs (the Go
standard library, every linked module, the copy of go-webview2) ask for
their notices to travel with the binaries. `build.ps1` collects them from
the module cache into `THIRD-PARTY-NOTICES.txt` at every build, which setup
installs next to `LICENSE` and the zip of the command line includes. A
module without a license file stops the build, so a new dependency cannot
ship without its notice.

### 12.3 Privileges

`Ouroboros.exe` carries a manifest that requires administrator rights, so
Windows asks once when the window opens, as for disk and backup tools. The
password stays readable only by administrators and SYSTEM (§6). There is no
service and no communication channel to secure.

Microsoft recommends hosting WebView2 in a process that is not elevated,
because a page compromised by web content would run with the host's rights.
Ouroboros deviates from this on purpose and removes the way in instead:

- the page and everything it uses are embedded in the executable and served
  from one fixed origin; every other request and every navigation is
  cancelled, so no external content can ever load;
- developer tools, the default context menu and browser permissions
  (clipboard, notifications, downloads) are off;
- the page can reach Go only through the bound calls of the bridge contract
  (§12.8, question 7), each of which validates its arguments; there is no
  generic "run this command" call.

The browser itself does not run elevated: WebView2 starts it as the
desktop's account without administrator rights, whatever the host's rights
(§12.6). The elevated part is the Go side, reached only through the bridge.
A program the user runs without elevation can control that browser, so the
bridge is treated as reachable by such programs: no call may do more than
the window's screens let the user do, and none may change what the
scheduled task runs as SYSTEM.

Calls that remove what cannot be recovered (`app.uninstall`, and later
`jobs.delete` and a restore over the original files) also ask in a native
message box of the elevated window, which programs without elevation cannot
answer, after the page's own confirmation. So do the configuration changes
that stop backups or let the space manager delete more versions:
`config.removeJob`, and `config.saveSettings` when it raises the space kept
free, sets or lowers the largest size of the backups, lowers the versions
kept per backup or shortens the protection of recent versions. Changes to a
job's folders, exclusions, interval and shadow copies need no such
confirmation: they delete no version, the main window shows them, and a job
keeps at least one folder. `app.update` installs only the program file the
user started with administrator rights, and only when it is newer than the
installed one, as the first setup does.

Because the window runs elevated, "the user who opened the program" (§12.1)
is taken from the Explorer process of the session, not from the elevated
token, so that Documents and Desktop are the right ones when another
administrator account approved the prompt.

### 12.4 Installation

- Files: `C:\Program Files\Ouroboros\` keeps the inherited Program Files
  permissions, writable only by administrators. Windows file names ignore
  case, so `Ouroboros.exe` and `ouroboros.exe` cannot share a folder:

  ```
  C:\Program Files\Ouroboros\
    Ouroboros.exe              window, setup, uninstaller
    LICENSE
    THIRD-PARTY-NOTICES.txt    licenses of the Go code built in
    bin\ouroboros.exe          command line, on the machine PATH
    bin\ouroboros-notify.exe   notifications (§3.11)
    restic\restic.exe          not on PATH, so it never hides another restic
    restic\LICENSE
  ```
- Configuration, password, state and logs: `C:\ProgramData\Ouroboros\`, as
  today, with the folder restricted to SYSTEM and Administrators (§6) and
  owned by Administrators: any user may create a folder in ProgramData, and
  whoever created it first could otherwise, as its owner, give itself access
  again.
- The configuration sets `restic_path` to the installed `restic.exe`, so the
  task never depends on `PATH`.
- Start menu shortcut to `Ouroboros.exe`, and an entry in "Installed apps"
  (registry `Uninstall` key) whose uninstall command is
  `Ouroboros.exe uninstall`. The shortcut carries the notification
  application ID and activator class, whose local server is registered
  (§3.11).
- The `bin` folder is added to the machine `PATH`, so `ouroboros` works in a
  new terminal.
- Running a newer `Ouroboros.exe` updates the installed files and keeps the
  configuration and the repository. An older one refuses. The installed
  version is the `DisplayVersion` of the registry entry; a development build,
  whose version is not a release tag, can replace any version and be
  replaced by any.
- Setup sets `restic_path` only in a configuration that has none and that it
  may rewrite (§12.5). In a file edited by hand it changes nothing, and its
  final message names the line to add.
- An existing scheduled task is pointed at the installed command line by
  running `bin\ouroboros.exe install --config` with the configuration in
  `C:\ProgramData\Ouroboros`, which keeps a pause. If the task exists and that
  configuration does not, setup ends with an error naming the command to run,
  instead of leaving a task that starts a replaced file.
- A missing task is created the same way when the configuration and the
  stored password are both in `C:\ProgramData\Ouroboros`, as an uninstall
  that keeps them leaves the machine: installing again brings the automatic
  backups back, and the final message says so. If that fails, the program
  stays installed and the message names the command to run. Without the
  password the machine was never set up, and the first setup creates the
  task.
- Version 0.1.0, copied by hand to `C:\Program Files\Ouroboros\ouroboros.exe`,
  is the same file name as `Ouroboros.exe` for Windows: it is replaced like
  any update, and its task is pointed at `bin\ouroboros.exe` as above.
  `Ouroboros.exe` ends at once with exit code 2 and no window on arguments it
  does not know, such as the `run` that such a task may still pass.
- `Ouroboros.exe install` and `Ouroboros.exe uninstall` work without the
  window, asking and reporting with native message boxes.
- Uninstall removes the tasks, the Event Log source, the files, the
  shortcut, the `PATH` entry, the notification activator class and the
  registry key. If the task cannot be removed, it
  stops before touching anything else. The configuration and the password
  are removed only if the user ticks that option; the repository and its
  backups are never removed by uninstall. `C:\ProgramData\Ouroboros` is kept
  when the repository is inside it or the configuration cannot be read.

### 12.5 Editing the configuration

The window reads and writes `ouroboros.toml` through the `config` package,
validating before saving; an invalid change is not saved. Saving rewrites the
file in the format of `config init`, so comments written by hand are lost:
the window says so before saving a file that it did not write itself.

Removing a job leaves its snapshots in the repository. They are ordinary
deletion candidates (§3.5), except the newest `keep_min_snapshots` of the job,
which stay protected until the user deletes them.

"Delete this job's backups" is the one deletion outside the planner's
automatic decisions, allowed as an explicit exception:

- it exists only for a job tag that is no longer in the configuration;
- it first lists the snapshots that would go and the space expected back
  (the same `--dry-run` path as the command line);
- the user confirms by typing the job name;
- pinned snapshots are kept unless unpinned first; the protections for the
  newest and recent snapshots do not apply, because this is the user's
  explicit request;
- the deletion runs in `internal/space` through the same `forget` and
  `prune` code as the planner, under the run lock, and is logged and
  recorded in the history like a reclaim.

Pausing automatic backups disables the scheduled task; resuming enables it.

### 12.6 Technology

- Window: WebView2 through `github.com/jchv/go-webview2` (pure Go, no cgo),
  kept as a small modified copy in `third_party/go-webview2` with its MIT
  license and a note of the upstream commit and of each change. The library
  lacks what §12.3 needs, and the prototype showed it cannot be added from
  outside: without a `NewWindowRequested` handler `window.open` creates a
  second, unfiltered window. The copy adds:
  - `NavigationStarting` and `FrameNavigationStarting` handlers that cancel
    any navigation outside the fixed origin;
  - a `NewWindowRequested` handler that marks every popup handled without
    opening one, and a `DownloadStarting` handler that cancels every
    download;
  - a check of each web message's source document, dropping messages from
    any other origin;
  - every browser permission denied (upstream grants clipboard read);
  - settings off: developer tools, context menu, status bar, host objects,
    the browser's keyboard shortcuts (print, find, save), password saving,
    form autofill and swipe navigation;
  - a request that no handler answers gets 403 instead of going out;
  - errors returned instead of `log.Fatal`, and HRESULTs checked.
- The copy has no `WebView2Loader.dll`. Upstream looks for it in the DLL
  search path, which starts in the folder of the executable, a downloads
  folder for the first setup, where any file named so would run elevated;
  failing that it loads an embedded copy from memory, which antivirus
  programs treat as suspect. A loader written in Go does instead what that
  DLL does: it reads the folder of the machine-wide, stable Evergreen
  Runtime from `HKEY_LOCAL_MACHINE` (writable only by administrators; the
  per-user installation, preview channels and policy overrides are not
  used), refuses versions older than 110, loads `EmbeddedBrowserWebView.dll`
  from that folder with its dependencies searched only there and in
  System32, and calls its `CreateWebViewEnvironmentWithOptionsInternal`, the
  entry point the DLL itself calls. The `WEBVIEW2_*` environment variables,
  which a program that is not elevated can set for the user to add browser
  arguments such as a debugging port, are removed from the process first.
- Embedded assets are served from `https://app.ouroboros.invalid/` through a
  `WebResourceRequested` filter on every request; only `GET` of an embedded
  file succeeds, anything else gets 403, 404 or 405. Each response carries
  `Content-Security-Policy: default-src 'self'; base-uri 'none'; form-action
  'none'; frame-ancestors 'none'; object-src 'none'`, which also blocks
  inline scripts and any frame, so the page keeps its script in separate
  files; and `X-Content-Type-Options: nosniff`.
- Calls that show a native dialog run from the window's message loop
  (`Dispatch`), not inside the WebView2 event that received the call, and
  report their result to the page afterwards.
- Measured on the prototype (Windows 11): the page is ready 2.0 s after start
  the first time and about 1.5 s after that, elevated or not; the window
  executable is 3.3 MB; the user data folder grows to about 5 MB. The folder
  picker works elevated, for other drives and for the user's own folders.
- WebView2 never runs elevated: for an elevated window the runtime starts
  the browser processes through Explorer, as the account of the desktop
  and without administrator rights. Only the Go side of the window is
  elevated, and the bridge is the boundary between the two; a program the
  user runs without elevation can reach the browser, so it can make any
  call of the contract, and no call may give it more than the window's own
  screens do.
- WebView2 user data folder: `%LOCALAPPDATA%\Ouroboros\WebView2` of the
  account that runs the desktop shell, which is the account of the browser,
  also when the window was elevated with another account's credentials;
  never next to the executable in Program Files. A folder in
  `C:\ProgramData\Ouroboros`, writable only by Administrators, cannot be
  used: the browser cannot write it.
- The browser is created in the hidden window and starts hidden like it; it
  is made visible when the window is shown, hidden while the window is
  minimized, and the window test checks that it is visible and fills the
  window.
- Runtime: part of Windows 11, and installed on almost all Windows 10
  machines by Microsoft. If it is missing, the window cannot be created and
  the program shows a native message with a link to Microsoft's WebView2
  Runtime download page; the command line keeps working.
- Interface: HTML, CSS and plain JavaScript embedded in the executable; no
  build step, no framework, no network access. The page talks to Go only
  through bound functions and loads nothing from outside the executable.
- Folder pickers and confirmations use the native Windows dialogs.

### 12.7 Testing

- The bridge between the page and the command line is plain Go and tested
  like the rest, with a fake command runner.
- Setup and uninstall take their target folders and registry root as
  parameters, so tests run them in temporary directories and a test registry
  key.
- The window's hardening has a test that opens the real window on a hostile
  page (popups, downloads, outside requests and navigations, frames,
  malformed and invalid calls) and checks that each is refused and that only
  valid calls reach the command line. It needs a desktop and the runtime, so
  it runs only when asked for (`docs/TESTING.md`).
- The UAC prompt and the real installation are checked by hand, with a
  procedure in `docs/TESTING.md`.

### 12.8 Settled questions

1. Distribution. Settled:
   - SmartScreen keys reputation to each file hash for unsigned files, so
     every new unsigned release starts with the "Windows protected your PC"
     warning, which the user can pass with "More info, Run anyway". Smart
     App Control, when enabled on Windows 11, blocks unsigned files without
     reputation and offers no way past. Signing lets reputation carry over
     between versions; EV certificates no longer skip the warning.
   - 0.2.0 ships unsigned. The README shows the SmartScreen warning and how
     to pass it, and says that Smart App Control blocks the program.
   - `Ouroboros.exe` and `ouroboros.exe` carry a manifest and version
     information; each release is submitted to Microsoft's false-positive
     portal.
   - SignPath Foundation, which signs open source releases for free,
     declined the first application (2026-11-30) because the project has no
     public following yet; it can be made again once it has one. Until then
     releases stay unsigned, and `build.ps1` keeps the separate steps that
     let each executable be signed before the next step embeds it.
   - A local Microsoft Defender scan found nothing in the prototype window nor
     in a build embedding `restic.exe` (40 MB, 14 MB zipped). A local scan
     does not reproduce a downloaded file's treatment, so the first published
     build is checked again after download.
2. WebView2. Settled: the window stays elevated, with the mitigations of
   §12.3 recorded as a deliberate deviation from Microsoft's guidance; user
   data folder, runtime detection and library gaps in §12.6. Not verified:
   whether Windows 10 LTSC editions ship the runtime; it is checked on such a
   machine if one is available, and the missing-runtime message covers it
   otherwise.
3. Packaging. Settled:
   - `github.com/tc-hib/go-winres`, pinned to v0.3.3 (0BSD-style license),
     run with `go run` from `build.ps1` and the release workflow. It turns a
     `winres/winres.json` per executable into `rsrc_windows_amd64.syso`
     files that `go build` links in: manifest (`requireAdministrator` for
     `Ouroboros.exe`, `asInvoker` for `ouroboros.exe` and
     `ouroboros-notify.exe`), icon, and version
     information with the release version. It is a build tool only and adds
     nothing to the program's dependencies. The generated `.syso` files are
     build output and are not committed.
   - `ouroboros.exe`, `ouroboros-notify.exe` and `restic.exe` are stored
     gzip-compressed (standard
     library) inside `Ouroboros.exe` and extracted only by install and
     update, each checked against its SHA-256 after extraction.
   - `build.ps1` stages the files to embed, with a manifest of their install
     paths, versions, sizes and SHA-256, in `internal/payload/files` (build
     output, not committed) and builds `Ouroboros.exe` with the `payload`
     build tag; without the tag, as in `go test`, nothing is embedded. The
     development build stages the command line and the license only; the
     release build adds restic, pinned in `third_party/restic/restic.json`
     (version, URL and SHA-256 of the official zip, whose `SHA256SUMS` is
     signed by the restic release key) next to its `LICENSE`.
   - `Ouroboros.exe --embedded-versions`, a hidden argument, checks every
     embedded file against the manifest and prints its version, size and
     SHA-256; the release workflow runs it on the built file.
   - Expected download: about 20 MB (restic 40 MB compresses to 14 MB; the
     command line and the window add about 6 MB).
4. Update and uninstall. Settled. Windows refuses to delete or overwrite a
   running executable but allows renaming it, and the renamed file can be
   deleted once the process ends (checked on Windows 11).
   - Setup and uninstall first take the same named lock as `run` (§4), so a
     scheduled run never starts while files change; if a run is in progress
     they wait for it, showing that a backup is finishing. A second window of
     `Ouroboros.exe` is asked to close: `Ouroboros.exe install` and
     `uninstall` close an open window first, and an `Ouroboros.exe` started
     from another file than the open window's, such as a newer download,
     closes it and opens its own instead of bringing it to the front. The
     window does not wait for a run: its setup, update and uninstall report
     that a backup is running and can be tried again.
   - An `Ouroboros.exe` newer than the installed one, opened on a machine
     that is set up, shows the update screen (WIREFRAMES §7.1); an older
     one shows the message of WIREFRAMES §8 and does not open its window.
     `Ouroboros.exe uninstall`, as "Installed apps" runs it, opens the
     window on the uninstall screen, and asks with message boxes only when
     the window cannot open.
   - After an uninstall from the window, the WebView2 user data folder
     (§12.6) and that user's `notified.json` (§3.11) are deleted when
     the window closes. The browser processes of an elevated window end
     up to some 20 seconds later, so the deletion retries for 45 seconds;
     what they still hold then is marked for deletion at the next restart,
     with the folders that contain it.
   - Each file is replaced in four steps: write `NAME.new` and check its
     SHA-256; rename the current file to `NAME.old` (allowed even while it
     runs); rename `NAME.new` to `NAME`; delete `NAME.old`, or, if it is
     still running, mark it for deletion at the next restart with
     `MoveFileEx(MOVEFILE_DELAY_UNTIL_REBOOT)`. Both programs also delete
     leftover `NAME.old` files in their folder when they start, only when
     they run from the installed program folder or its `bin` folder, so a
     user's file of the same name elsewhere is never touched. An interruption
     at any step leaves either the old or the new file under `NAME`.
   - Uninstall removes everything else, then marks the running
     `Ouroboros.exe` and the then empty program folder for deletion at the
     next restart, and says so. No helper copy is started from a temporary
     folder. An installation before that restart removes those marks
     from `PendingFileRenameOperations`, and only those, or stops before
     replacing any file if it cannot. Windows 11 writes these entries with
     an undocumented `*1` before the `\??\` path; both are ignored when
     comparing.
5. The interactive user's known folders. Settled: when a standard user
   approves the UAC prompt with an administrator's credentials, the window
   runs as that administrator, and its own known folders are the
   administrator's. The window therefore finds the desktop shell
   (`GetShellWindow`), opens its process token with query and impersonate
   rights, and passes it to `SHGetKnownFolderPath` for the profile,
   Documents, Desktop and Pictures shown as suggested folders; the folder
   picker starts in that profile. Checked on the prototype for the same
   account; the different-account case is part of the owner's manual test
   in M8.5. If the shell is not running, the window falls back to its own
   folders and says so. The WebView2 user data folder belongs to the
   account of the shell too, since the browser runs as that account
   (§12.6).
6. Interface language. Settled: English only in 0.2.0. Every string the
   page shows lives in one table, so a translation can be added later
   without touching the screens.
7. The bridge contract. Settled; it is the whole surface the page can reach
   (§12.3).
   - Mechanics: each call is a bound function returning a promise. Go runs
     it on its own goroutine, never on the window's message loop, and
     resolves the promise through `Dispatch`. Arguments are decoded into
     fixed Go structs; unknown fields, wrong types or values outside the
     allowed set reject the call with `invalid_argument` before anything
     runs. Go sends events to the page with `PostWebMessageAsJson`.
   - Every repository action runs the installed `ouroboros.exe` with fixed
     arguments built by Go, never text from the page, and reads its `--json`
     output. Configuration edits go through the `config` package in process
     and are validated before writing (§12.5).
   - The password crosses the bridge only in `setup.run`; Go passes it to
     `ouroboros init --password-stdin` on standard input and keeps no copy.
     It never appears in arguments, environment, logs or events.
   - Folders: following §12.3, a call that takes a folder to back up or to
     write to accepts only folders the window itself offered (the suggested
     folders, `<drive>:\Ouroboros` of a listed drive) or that the user chose
     in this window's folder picker. The picker belongs to the elevated
     process, which programs without elevation cannot drive, so a folder it
     returned was chosen by the user. `config.saveJob` also accepts the
     folders the job already has in the configuration, even when they are
     missing at the moment, as on a disconnected drive.
   - Configuration calls never change the repository path, `restic_path`,
     the timeouts, logging, integrity checks or the tuning factors; a job's
     `exclude_file` is kept as it is. A file that differs from what
     Ouroboros would write is rewritten only when the call says the user
     agreed (`overwriteHandEdited`); otherwise the call fails with
     `hand_edited` and the window shows the warning of WIREFRAMES §3.
   - `setup.run` runs only while the first setup is needed: no
     configuration, or one that Ouroboros wrote, with no stored password,
     as a setup that stopped before creating the repository leaves it. Once
     the machine is set up, changes go through the configuration screens.
     Within one window, a failed `setup.run` can be called again: the steps
     already done are skipped, the answers cannot change once the
     configuration is written, and the password is left out once the
     repository exists. Invalid answers are rejected with `validation` and
     field errors named `repository`, `sources` and `password`, before
     anything runs.

   | Call | Arguments | Result | Runs |
   |---|---|---|---|
   | `app.info` | none | version, installed version, setup needed, update available, opened to uninstall | in process |
   | `app.update` | none | done, restart needed, notes; only when an update is available | install (§12.4) |
   | `setup.drives` | none | letter, label, size, free, system, removable | in process |
   | `setup.suggestedFolders` | none | name and path of profile folders (question 5) | in process |
   | `dialog.pickFolder` | start folder or none | path, or empty if cancelled | native dialog |
   | `setup.run` | repository folder, sources, password (left out on a retry once the repository exists) | started, or error; events `setup` per step, `backup` when the first backup ends | install (§12.4), `config` package, `init`, `install` task, first `run` |
   | `status.get` | `withSnapshots` | as `status --json` | `status --json` |
   | `job.backupNow` | job name | started, or `locked` | `run --job NAME --force`, detached |
   | `task.pause`, `task.resume` | none | done | `pause`, `resume` |
   | `hold.release` | none | released or not; `locked` during a run; `cancelled` without the native confirmation | `release-hold --json` |
   | `config.get` | none | settings and their defaults, jobs, repository path, `handEdited` | in process |
   | `config.saveJob` | job (new or changed), `isNew`, `overwriteHandEdited` | saved, or field errors | in process |
   | `config.removeJob` | job name, `overwriteHandEdited` | saved, or `cancelled` without the native confirmation | in process |
   | `config.saveSettings` | the settings of WIREFRAMES §5, `overwriteHandEdited` | saved, field errors, or `cancelled` without the native confirmation | in process |
   | `jobs.removed` | none | tags not in the configuration, snapshot count, newest time | `snapshots --json` |
   | `jobs.deletePreview` | removed job name | snapshots to go, pinned kept, space back | `forget-job NAME --dry-run --json` |
   | `jobs.delete` | removed job name, typed confirmation | done; events `delete`; `cancelled` without the native confirmation | `forget-job NAME --confirm NAME --json` |
   | `snapshots.list` | job name | id, time, size, pinned | `snapshots --job NAME --json` |
   | `snapshots.ls` | snapshot id, folder | entries: name, type, size, time | `ls ID PATH --json` |
   | `restore.run` | snapshot id, paths, target (empty for a new folder on the desktop), `overOriginal` | files restored; events `restore`; `cancelled` when stopped or without the native confirmation | `restore ID --target DIR --include PATH... --json`, or `--original` |
   | `restore.cancel` | none | stopped or not | stops the restore process |
   | `restore.openFolder` | none | opened | shows the folder of the window's last restore in Explorer, as the signed-in user |
   | `app.uninstall` | `removeConfig` | done, restart needed, notes; `cancelled` if the native confirmation is refused | uninstall (question 4) |

   Errors are `{code, message}` with `code` one of `invalid_argument`,
   `locked` (another process holds the run lock), `not_installed`,
   `wrong_password`, `repository_unavailable`, `validation` (with field
   errors), `hand_edited`, `cancelled`, `failed`. `message` is the command line's English
   text. Names not in the table do not exist on the page.
8. Progress and concurrency. Settled:
   - `run` writes `progress.json` next to `state.json` while it works (job,
     phase, files and bytes done and expected, start time), replacing it
     atomically at most every 2 seconds and removing it at the end. The
     window shows the progress of any run from this file, whether the
     scheduled task or "Back up now" started it, so no channel between the
     processes is needed.
   - `status --json` reports whether the run lock is held. While it is,
     "Back up now", job deletion and setup changes that need the lock are
     disabled with "A backup is running"; configuration edits stay allowed
     and apply to the next run.
   - "Back up now" starts `ouroboros run` detached from the window, so
     closing the window does not stop it. If the lock was taken in between,
     the command reports `locked` and the window says so.
   - While visible, the window refreshes `status --json` without snapshots
     every 5 seconds and with snapshots when it opens, after each action it
     started, and when a run ends.
   - A restore goes to a new folder named after the day on the signed-in
     user's desktop, to a folder chosen in the picker, or, with
     `overOriginal`, back where each chosen file or folder was:
     `restore --original` restores each one from the snapshot's copy of the
     folder holding it into that folder, so folders above it keep their
     attributes and other files there are left alone. Closing the window
     stops a running restore like "Stop".
   - Restore and deletion are started by the window and report progress
     through their own `--json` events. Only restore can be cancelled; a
     cancelled restore leaves the files restored so far, and the window says
     so. One repository action at a time is started from the window.
9. Deleting a removed job's snapshots. Settled: allowed as the explicit
   exception described in §12.5.
10. Wireframes of every screen: in `docs/WIREFRAMES.md`, approved by the
    owner before the interface is built.
