# Machine-readable output

Commands that support `--json` write [JSON Lines](https://jsonlines.org/) to
standard output instead of text: one JSON object per line. The graphical
interface reads only this output; scripts can use it too. Commands without
`--json` support refuse the flag.

## Protocol

Every line has these fields:

| Field | Meaning |
|---|---|
| `type` | `event`, `result` or `error` |
| `command` | the command, such as `status` or `config validate` |
| `time` | when the line was written, RFC 3339 in UTC |

A command writes any number of `event` lines, then exactly one final line,
`result` or `error`, and nothing after it.

- `event` lines carry `event` (its name) and `data`. They report progress;
  a reader may ignore those it does not know.
- `result` carries `data`, described per command below.
- `error` carries `error` with `code` and `message`. `message` is the same
  English text the command prints without `--json`.

Warnings and logs still go to standard error. The exit codes do not change
(`0` ok, `1` error, `2` configuration error, `3` completed with warnings,
`4` backup skipped for lack of space, `5` automatic deletion on hold after
an unusual backup): a `result` line can come with exit code `3`, and its
data then lists the problems.

### Error codes

| Code | Meaning |
|---|---|
| `config_invalid` | the configuration file is missing or invalid |
| `locked` | another Ouroboros process holds the run lock |
| `not_elevated` | the command needs administrator rights |
| `task_not_installed` | `pause` or `resume` without the scheduled task |
| `job_configured` | `forget-job` named a job still in the configuration |
| `no_snapshots` | `forget-job` named a job with no snapshots |
| `not_confirmed` | `forget-job` without `--dry-run` and without `--confirm NAME` |
| `wrong_password` | the stored password does not open the repository |
| `repository_unavailable` | the repository does not exist at its path |
| `repository_locked` | restic found the repository locked |
| `nothing_matched` | a restore selection matched nothing in the snapshot |
| `path_not_found` | `ls` was given a folder the snapshot does not have |
| `cannot_reclaim` | not enough space could be freed for a backup |
| `on_hold` | a backup needed room while automatic deletion is on hold |
| `unusual_growth` | a backup filled the disk after writing far more than usual, and was stopped |
| `backup_too_large` | a backup can never fit in the partition |
| `timeout` | restic exceeded its configured timeout |
| `check_failed` | the repository check found problems |
| `cancelled` | the command was interrupted |
| `failed` | any other error |

New codes may be added; a reader treats unknown codes as `failed`.

### Values

- Sizes are bytes, in fields ending with `_bytes`.
- Times are RFC 3339 in UTC.
- `null` means unknown or never, never zero: a job that never ran has
  `"last_success": null`.

## version

```json
{"type":"result","command":"version","time":"2026-11-25T18:00:00Z","data":{"version":"0.2.0"}}
```

## status

`status --json [--no-snapshots]`. `--no-snapshots` skips reading the
repository, which takes a few seconds; the snapshot fields are then `null`.
Without administrator rights the snapshot fields are also `null` and
`problems` says why.

```json
{
  "repository": {"path": "E:\\Ouroboros", "size_bytes": 59055800320, "max_repo_size_bytes": null},
  "partition": {
    "total_bytes": 107374182400, "free_bytes": 42949672960,
    "min_free_bytes": 10737418240, "prune_headroom_bytes": 2147483648,
    "required_free_bytes": 12884901888
  },
  "snapshots": {"count": 2, "oldest": "2026-04-02T10:00:00Z"},
  "task": {"installed": true, "paused": false, "tick": "15m"},
  "running": false,
  "progress": null,
  "maintenance": {"last_prune": "2026-04-29T10:00:00Z", "last_check": null, "last_read_data_check": null,
                  "prune_failed": null, "check_failed": "2026-05-02T09:15:00Z"},
  "hold": null,
  "jobs": [
    {
      "name": "docs",
      "paths": ["D:\\Projects"],
      "last_success": "2026-05-02T08:00:00Z",
      "last_attempt": "2026-05-02T09:00:00Z",
      "failed": true,
      "last_error": "backup: source missing",
      "next_run": "2026-05-02T09:30:00Z",
      "due": true,
      "snapshots": 2,
      "predicted_growth_bytes": 157286400,
      "last_backup_warnings": 0
    }
  ],
  "recent_problems": [
    {"time": "2026-05-02T09:00:00Z", "kind": "backup", "job": "docs", "ok": false, "error": "source missing"}
  ],
  "problems": []
}
```

The example shows the `data` field of the result line.

| Field | Meaning |
|---|---|
| `partition` | `null` if the partition could not be measured; `required_free_bytes` is `min_free` plus the prune headroom |
| `snapshots` | all Ouroboros snapshots of this host; `oldest` is the history depth |
| `task.installed` | `null` if the scheduled task could not be queried |
| `task.paused` | automatic backups are paused with `pause`; `null` as above |
| `running` | whether a run holds the lock now; `null` if unknown |
| `progress` | while `running`, what the run is doing (see `run` below); otherwise `null` |
| `maintenance` | the last successful prune and checks; `prune_failed` and `check_failed` are the time of a failure since then, retried after `retry_after`, or `null` |
| `hold` | `null`, or the deletion hold after an unusual backup: `{"job", "since", "snapshot_id", "added_bytes", "typical_bytes"}`; `snapshot_id` is missing when the backup filled the disk and left no snapshot. See `release-hold` |
| `jobs[].failed` | the last attempt came after the last success and the run in progress is not backing up this job; `last_error` is then set |
| `jobs[].due` | the job runs at the next tick |
| `jobs[].paths` | the folders the job backs up, from the configuration |
| `jobs[].predicted_growth_bytes` | `null` before the first backup; `0` until a backup after the first one |
| `jobs[].last_backup_warnings` | warnings of the newest successful backup, such as files that could not be read; `0` before the first |
| `recent_problems` | up to 50 history entries that failed, had warnings or were unusual (`"unusual": true`), newest first; `kind` is `backup`, `reclaim`, `retention`, `prune`, `check` or `job_deletion` |
| `problems` | what could not be determined; when not empty the exit code is `3` |

## snapshots

`snapshots --json [--job NAME]`, oldest first.

```json
{
  "snapshots": [
    {
      "id": "6d904825df73a50389c4267d49efba30955fdae7c8ae7617ebf88ddebaf3b7a0",
      "short_id": "6d904825",
      "time": "2026-11-24T18:29:48Z",
      "job": "docs",
      "pinned": false,
      "hostname": "pc",
      "paths": ["C:\\Users\\name\\Documents"],
      "files": 3,
      "size_bytes": 300013
    }
  ]
}
```

`files` and `size_bytes` describe the backed-up data, as recorded by restic
0.17 and later; they are `null` for older snapshots. `job` is empty for a
snapshot made outside Ouroboros.

## check

`check --json [--read-data PERCENT]`. The result is
`{"read_data": "5%"}`, with an empty string when no data was read back. A
check that finds problems ends with an error line of code `check_failed`.

## doctor

`doctor --json`. The result lists every check that ran; the exit code is as
without `--json`.

```json
{
  "checks": [
    {"name": "config", "status": "ok", "detail": "C:\\ProgramData\\Ouroboros\\ouroboros.toml"},
    {"name": "admin", "status": "warn", "detail": "not running as Administrator; VSS and the scheduled task need it"}
  ]
}
```

`status` is `ok`, `warn` or `fail`. `detail` may span several lines.

## run

`run --json [--job NAME] [--force]` writes `progress` events while it works,
then the result.

### The progress event

Written when a phase starts and at most every 2 seconds during a phase. The
same object is kept in `progress.json`, next to the configuration, for as long
as the run works, and appears as `progress` in `status --json` while the run
lock is held; so a reader can follow a run it did not start, including the
scheduled one.

```json
{
  "started": "2026-11-25T10:00:00Z",
  "updated": "2026-11-25T10:03:12Z",
  "phase": "backup",
  "phase_started": "2026-11-25T10:00:40Z",
  "job": "docs",
  "backup": {
    "percent_done": 0.525, "files_done": 2, "total_files": 6,
    "bytes_done": 211583533, "total_bytes": 402653184
  }
}
```

| Phase | Meaning |
|---|---|
| `retention` | applying the `[retention]` rules |
| `prepare` | predicting the job's growth and making room for it |
| `backup` | restic is backing up; `backup` is set once restic reports progress, and its totals grow while restic is still scanning |
| `space_check` | restoring the free space margin after the backup |
| `prune` | routine prune |
| `check` | repository check |

`job` is empty for `retention`, `prune` and `check`.

### The result

```json
{
  "locked": false,
  "jobs": [
    {
      "job": "docs", "ok": true, "snapshot_id": "c1d68923...",
      "predicted_bytes": 157286400, "added_bytes": 10485760, "processed_bytes": 402653184,
      "files_new": 6, "files_changed": 0, "duration_seconds": 2.17,
      "warnings": []
    },
    {
      "job": "photos", "ok": false,
      "error": "cannot reclaim enough space: ...", "error_code": "cannot_reclaim",
      "predicted_bytes": 524288000, "added_bytes": 0, "processed_bytes": 0,
      "files_new": 0, "files_changed": 0, "duration_seconds": 0,
      "warnings": []
    }
  ],
  "errors": [],
  "warnings": [],
  "hold": null
}
```

- `locked` is `true`, with no jobs, when another process held the run lock;
  nothing was done and the exit code is `0`.
- `jobs` lists the jobs that ran; none when nothing was due. A failed job has
  `error` and `error_code` (codes as above).
- `errors` are failures outside the jobs: retention, prune, check.
- A job with `"unusual": true` added far more than usual and started the
  deletion hold; `hold` is the hold in force after the run, as in `status`.
- The exit code follows the usual rules: `1` if anything failed, `5` while a
  deletion hold is in force, `4` if a job was skipped for lack of space, `3`
  with warnings.

## forget-job

`forget-job --json NAME --dry-run` lists what deleting a removed job's
backups would do, and changes nothing:

```json
{
  "job": "old-photos",
  "snapshots": [{"id": "0001aaaa...", "short_id": "0001aaaa", "time": "2026-03-01T10:00:00Z", "job": "old-photos", "pinned": false, "hostname": "pc", "paths": ["D:\\Photos"], "files": 2140, "size_bytes": 8812040192}],
  "pinned": [],
  "estimated_freed_bytes": 3221225472
}
```

`snapshots` go, oldest first; `pinned` stay. `estimated_freed_bytes` adds up
the data each snapshot stored when it was taken; data still used by other
snapshots stays, so the space really freed can be lower.

`forget-job --json NAME --confirm NAME` deletes them, under the run lock, and
writes `delete` events before each step, then the result:

```json
{"phase": "forget", "forgotten": 0, "total": 149}
{"phase": "prune", "forgotten": 149, "total": 149}
```

```json
{"job": "old-photos", "forgotten": 149, "pinned_kept": 1, "freed_bytes": 3017011200}
```

`phase` is `forget` (up to 100 snapshots per step) or `prune`, which takes
most of the time. A job still in the configuration ends with `job_configured`
before anything is deleted; a backup in progress, with `locked`.

## release-hold

`release-hold --json --dry-run` shows the hold and what a reclaim would delete
now, and changes nothing:

```json
{
  "hold": {"job": "docs", "since": "2026-05-02T09:00:00Z", "snapshot_id": "c1d68923...", "added_bytes": 858993459200, "typical_bytes": 2147483648},
  "released": false,
  "missing_bytes": 0,
  "would_delete": []
}
```

`would_delete` lists the candidates in deletion order, as `snapshots`, when
`missing_bytes` is above zero. `release-hold --json` releases the hold under
the run lock and ends with `{"hold": {...}, "released": true}`; with no hold
active, `{"hold": null, "released": false}`. During a run it ends with
`locked`.

## init

`init --json --password-stdin` reads the password from the first line of
standard input, as UTF-8 text; byte order marks before it are ignored. It
ends with:

```json
{"repository": "B:\\ouroboros", "password_file": "C:\\ProgramData\\Ouroboros\\secret.bin"}
```

The password never appears in the output. Without `--password-stdin` the
password is asked twice on the console, which needs an interactive console.

Windows PowerShell 5.1 encodes piped text with `$OutputEncoding`, US-ASCII
by default, which turns letters outside ASCII, such as `è`, into `?`; the
stored password is then not the one written down. Set
`$OutputEncoding = [Text.Encoding]::UTF8` before the pipe, or use
PowerShell 7, which sends UTF-8.

## install, uninstall

`install --json` ends with the task it registered:

```json
{"task": "\\Ouroboros\\Tick", "command": "C:\\Program Files\\Ouroboros\\ouroboros.exe", "paused": false, "notify_task": "\\Ouroboros\\Notify", "warnings": []}
```

`paused` is true when a paused task was reinstalled and stays paused.
`notify_task` is the notification task (`"\\Ouroboros\\Notify"`), or `""` when
`ouroboros-notify.exe` is not next to `ouroboros.exe`.
`warnings` lists the files the tasks trust that other accounts can change,
and an Event Log source that could not be registered; with warnings the exit
code is `3`.

`uninstall --json` ends with `{"removed": true, "warnings": []}`, or
`"removed": false` when the task was not installed.

## pause, resume

`pause --json` and `resume --json` end with the new state. Pausing a paused
task, or resuming a running one, is not an error.

```json
{"paused": true}
```

## ls

`ls --json SNAPSHOT [FOLDER]` lists the entries directly inside FOLDER, or
the drives when FOLDER is omitted. FOLDER is a Windows path whose letter case
must match the snapshot's; passing back a `path` from a previous listing
always works.

```json
{
  "snapshot_id": "a188c03dec1f84ed59df94dff8177186d26e7d65e1edf21bbbbc80e2e14368c0",
  "folder": "C:\\Users\\name\\Documents",
  "entries": [
    {"name": "taxes", "type": "dir", "path": "C:\\Users\\name\\Documents\\taxes", "size_bytes": null, "modified": "2026-11-20T17:26:49Z"},
    {"name": "cv.pdf", "type": "file", "path": "C:\\Users\\name\\Documents\\cv.pdf", "size_bytes": 48211, "modified": "2026-10-02T08:11:03Z"}
  ]
}
```

`folder` is empty for the drive list. `type` is `dir`, `file` or `symlink`;
`size_bytes` is set for files only. A folder the snapshot does not have ends
with an error line of code `path_not_found`.

## restore

`restore --json SNAPSHOT --target DIR [--include PATH]... [--overwrite]`
writes `restore` events, about one per second, then the result.

```json
{"percent_done": 0.36, "files_restored": 2, "total_files": 18, "bytes_restored": 146242292, "total_bytes": 402653184}
```

```json
{
  "snapshot_id": "a188c03dec1f84ed59df94dff8177186d26e7d65e1edf21bbbbc80e2e14368c0",
  "job": "docs",
  "time": "2026-11-25T20:18:10Z",
  "target": "C:\\Users\\name\\Desktop\\Restored 2026-11-25",
  "total_files": 18,
  "files_restored": 17,
  "total_bytes": 402653184,
  "bytes_restored": 402653184
}
```

`total_files` counts the files and folders the selection matched;
`files_restored` leaves out those already present and identical.

`restore --json SNAPSHOT --original --include PATH...` restores each path to
where it was backed up. Its events add up over the folders involved, and its
result has `"original": true` and an empty `target`. A selection
that matches nothing ends with an error line of code `nothing_matched`.
Stopping the process stops the restore; the files restored so far stay.
