# Command line

Everything the window does is also a command, and the scheduled task runs
the same command line. This page covers installing it without the window,
the configuration file and the commands.

## Install without the window

Download the zip of the latest release, check it against `checksums.txt`
(`Get-FileHash ouroboros_*.zip`), and extract `ouroboros.exe` and
`ouroboros-notify.exe` into a folder that only administrators can change, such as `C:\Program Files\Ouroboros`. The
scheduled task runs it as `SYSTEM`, so `install` refuses an executable in a
temporary folder and warns when other users could replace it. restic must be
on the system `PATH` or set with `restic_path` in the configuration, since the
scheduled task runs as `SYSTEM` and does not see a `PATH` set for one user.

In an Administrator PowerShell:

```powershell
# 1. Install restic for all users, so that the scheduled task finds it
winget install restic.restic --scope machine

# 2. Create a config from the example and edit it
New-Item -ItemType Directory -Force C:\ProgramData\Ouroboros
& 'C:\Program Files\Ouroboros\ouroboros.exe' config init > C:\ProgramData\Ouroboros\ouroboros.toml
notepad C:\ProgramData\Ouroboros\ouroboros.toml

# 3. Check the environment
& 'C:\Program Files\Ouroboros\ouroboros.exe' doctor

# 4. Create the repository (asks for a password, stores it encrypted for this machine)
& 'C:\Program Files\Ouroboros\ouroboros.exe' init

# 5. First backup, interactive
& 'C:\Program Files\Ouroboros\ouroboros.exe' run --force

# 6. Install the scheduled task
& 'C:\Program Files\Ouroboros\ouroboros.exe' install
```

The examples below write just `ouroboros`; add the folder to `PATH` to do the
same. `Ouroboros.exe` installs the command line on the machine `PATH` too.
Instead of installing restic for all users, you can put `restic.exe` in a
folder only administrators can change and set `restic_path` in the
configuration; `doctor` tells whether the scheduled task will find restic.

**Write down the repository password and keep it somewhere else.** Without it
the backups cannot be decrypted, by Ouroboros or by anyone.

## Configuration

Minimal example (see [`ouroboros.example.toml`](../ouroboros.example.toml) for
every option):

```toml
[repository]
path = 'B:\ouroboros'
compression = "max"

[space]
min_free = "10%"
keep_min_snapshots = 3

[[job]]
name = "documents"
paths = ['C:\Users\me\Documents', 'D:\Projects']
exclude = ['**\node_modules', '**\*.tmp']
interval = "6h"
vss = true
```

## Commands

| Command | Description |
|---|---|
| `ouroboros init [--password-stdin]` | Create the repository and store its password, asked on the console or read from standard input |
| `ouroboros run [--job NAME] [--force]` | Run the due jobs, or only the named one; `--force` runs them even if not due |
| `ouroboros status` | Jobs, last results, space usage, history depth |
| `ouroboros snapshots [--job NAME]` | List snapshots |
| `ouroboros ls SNAPSHOT [FOLDER]` | List one folder of a snapshot, or its drives |
| `ouroboros restore SNAPSHOT --target DIR [--include PATH] [--overwrite]` | Restore files (into an empty folder unless `--overwrite`) |
| `ouroboros restore SNAPSHOT --original --include PATH...` | Put chosen files and folders back where they were, replacing current ones |
| `ouroboros reclaim --dry-run` | Show what would be deleted to reach the target free space |
| `ouroboros forget-job NAME --dry-run` / `--confirm NAME` | List, then delete, the backups of a job removed from the configuration |
| `ouroboros release-hold [--dry-run]` | Allow automatic deletion again after an unusual backup (see below) |
| `ouroboros pin SNAPSHOT` / `unpin` | Protect a snapshot from automatic deletion |
| `ouroboros check [--read-data PERCENT]` | Verify repository integrity |
| `ouroboros install` / `uninstall` | Register or remove the scheduled tasks: the backups and, with `ouroboros-notify.exe` next to `ouroboros.exe`, the notifications |
| `ouroboros pause` / `resume` | Stop and restart automatic backups, keeping the task |
| `ouroboros doctor` | Check restic version, permissions, VSS, config, free space |
| `ouroboros config init` / `validate` | Print an example config / validate the current one |

All commands except `doctor`, `config` and `version` need an Administrator
console: only administrators can read the stored password, and VSS and the
scheduled task need the rights too. Without them, `status` shows only what it
can read. `pin`, `unpin` and `check` refuse to run while a backup is in
progress.

All commands except `reclaim`, `pin`, `unpin` and `config` accept `--json` for
machine-readable output, described in [JSON.md](JSON.md).

`--config PATH` selects another configuration; the default is
`%ProgramData%\Ouroboros\ouroboros.toml`. The stored password, the state and
the logs live in the same folder. Logs are in its `logs` subfolder; warnings
and errors also go to the Windows Event Log (Application, source `Ouroboros`).

Restoring, with Ouroboros or with plain restic, is described in
[RESTORE.md](RESTORE.md).

Exit codes: `0` success, `1` error, `2` configuration error, `3` completed with
warnings, `4` a backup was skipped because not enough space could be freed,
`5` automatic deletion is on hold after an unusual backup.

## Unusual backups

A backup that adds far more than usual, by default more than 10 times the
largest of the job's last 10 backups and more than 1% of the backup drive,
stops every automatic deletion of old versions. Files damaged or encrypted
by malware look like this, and so does a large legitimate change, such as a
new folder of photos. Backups go on while there is room; `status` and the
window show the hold, and the error goes to the Event Log.

If the change was not expected, restore the files from a version made before
it. If it was, `ouroboros release-hold` allows deletion again;
`release-hold --dry-run` shows what would be deleted now. A job's first
backup, and the first one after its folders or excludes change, are never
unusual. `surge_factor` and `surge_min` in `[space]` set the threshold;
`surge_factor = 0` turns the check off.

## Notifications

`install` also registers a task that shows Windows notifications to the
signed-in users when backups need attention: an unusual backup, a backup
failing or not running for more than a day (as with the backup drive
unplugged), a failed check, automatic backups paused for more than a week.
Each problem is shown once a day while it lasts. The task runs
`ouroboros-notify.exe` without administrator rights; it reads only
`notices\alerts.json` in the configuration folder, which the backups
update. Windows Settings, System, Notifications turns them off.
