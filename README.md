# Ouroboros

**Space-aware, set-and-forget versioned backups for Windows.**

Give Ouroboros a dedicated partition and a list of folders or volumes. It takes
deduplicated, compressed, encrypted snapshots on a schedule and keeps as much
history as the partition can hold: when space runs low, the oldest snapshots are
removed automatically, never the newest ones.

Like the serpent eating its own tail, the backup history consumes its oldest
part to make room for the new.

> **Status:** 0.2.0, the first release with a window. Run it alongside your
> existing backup until it has proven itself on your machine.

---

## Why

Mature backup engines such as [restic](https://restic.net) already handle
deduplication, compression and encryption very well. What they do not do is
manage a fixed amount of disk space: retention is always expressed as *time* or
*count* ("keep 7 daily, 4 weekly"), so a growing dataset eventually fills the
disk and backups start failing.

Ouroboros adds the missing layer:

- **Capacity-based retention**: keep everything that fits, drop the oldest
  first, always leave a configurable free-space margin.
- **Predictive check before each backup**: estimates how much the next snapshot
  will add and frees space *before* running out, not after.
- **Built-in scheduler**: one Windows scheduled task, with catch-up after the PC
  was off or asleep.
- **Safety rails**: minimum number of snapshots that are never deleted,
  protection window for recent snapshots, pinned snapshots, an emergency
  ballast file so cleanup can always run even on a full disk.

Ouroboros does **not** implement its own storage format. All data is written by
restic, so your backups stay readable with plain `restic` even without
Ouroboros.

## Features

| Feature | How |
|---|---|
| Incremental, versioned history | restic snapshots (content-defined chunking, deduplication across files, folders and versions) |
| Maximum lossless compression | restic repository format v2 with `--compression max` (zstd) |
| Encryption | restic (always on) |
| Folders and whole volumes | any path, including `E:\` |
| Open/locked files | Windows Volume Shadow Copy (VSS) |
| Automatic space management | Ouroboros space planner |
| Scheduling | Ouroboros tick via Windows Task Scheduler |
| Integrity checks | periodic `restic check`, with partial data verification |
| Tuning for large-RAM machines | memory profile adjusts read concurrency and pack size |
| Window for setup, backups, restore and settings | `Ouroboros.exe`, running the same command line the task runs |

## How it works

```
 Task Scheduler (every 15 min)
          │
          ▼
   ouroboros run ──► which jobs are due? ──► none ──► exit
          │
          ▼  for each due job
   space planner: free space ≥ predicted growth + margin ?
          │ no                                   │ yes
          ▼                                      │
   reclaim: forget oldest eligible snapshots,    │
            prune, measure again                 │
          │                                      │
          ▼                                      ▼
   restic backup (VSS, max compression) ──► record stats ──► post-backup space check
```

See [docs/DESIGN.md](docs/DESIGN.md) for the full design.

## Requirements

- Windows 10 or 11 (x64)
- Administrator rights (needed for VSS and for the scheduled task)
- A dedicated partition or drive for the repository (NTFS or ReFS)
- For the window, the Microsoft Edge WebView2 Runtime, which is part of
  Windows 11 and of most Windows 10 installations; without it the window
  offers to open Microsoft's download page
- For the command line alone, [restic](https://restic.net) 0.17 or later
  (`Ouroboros.exe` includes it)

## Install

Download `Ouroboros.exe` from the latest release and check it against
`checksums.txt` (`Get-FileHash Ouroboros.exe`). Double-click it and approve
the administrator prompt.

The program is not signed yet, so Windows may first show "Windows protected
your PC": choose "More info", then "Run anyway". On Windows 11 with Smart App
Control turned on, Windows blocks unsigned programs without offering a way
past; use the command line below instead.

The first time, a guided setup asks:

1. where to store the backups: a drive, ideally a dedicated one, and a folder
   on it;
2. what to back up: Documents, Desktop and Pictures, and any folder you add;
3. a password for the backups.

It then installs Ouroboros in `C:\Program Files\Ouroboros`, writes the
configuration, creates the storage, schedules the automatic backups and starts
the first one. **Write down the password and keep it somewhere else.** Without
it the backups cannot be decrypted, by Ouroboros or by anyone.

Afterwards Ouroboros is in the Start menu. Its window shows each backup and
the space on the backup drive, starts a backup at once, pauses the automatic
backups, adds and edits backups, changes the space settings, and restores
files, to a new folder or back where they were. Closing the window changes
nothing: the scheduled task does the work. Running a newer `Ouroboros.exe`
updates the installed program; uninstall it from Settings in the window or
from Windows "Installed apps". Uninstalling keeps the backups: the backup
folder and, next to it, a reserve file of the same name ending in
`.ballast` (2 GB by default), which can be deleted with the folder.

The command line is installed too, as `ouroboros` in a new terminal.

## Command line only

Download the zip of the latest release, check it against `checksums.txt`
(`Get-FileHash ouroboros_*.zip`), and extract `ouroboros.exe` into a folder
that only administrators can change, such as `C:\Program Files\Ouroboros`. The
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
same. Instead of installing restic for all users, you can put `restic.exe` in a
folder only administrators can change and set `restic_path` in the
configuration; `doctor` tells whether the scheduled task will find restic.

**Write down the repository password and keep it somewhere else.** Without it
the backups cannot be decrypted, by Ouroboros or by anyone.

## Configuration

Minimal example (see [`ouroboros.example.toml`](ouroboros.example.toml) for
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
| `ouroboros pin SNAPSHOT` / `unpin` | Protect a snapshot from automatic deletion |
| `ouroboros check [--read-data PERCENT]` | Verify repository integrity |
| `ouroboros install` / `uninstall` | Register or remove the scheduled task |
| `ouroboros pause` / `resume` | Stop and restart automatic backups, keeping the task |
| `ouroboros doctor` | Check restic version, permissions, VSS, config, free space |
| `ouroboros config init` / `validate` | Print an example config / validate the current one |

All commands except `doctor`, `config` and `version` need an Administrator
console: only administrators can read the stored password, and VSS and the
scheduled task need the rights too. Without them, `status` shows only what it
can read. `pin`, `unpin` and `check` refuse to run while a backup is in
progress.

All commands except `reclaim`, `pin`, `unpin` and `config` accept `--json` for machine-readable output, described in
[docs/JSON.md](docs/JSON.md).

`--config PATH` selects another configuration; the default is
`%ProgramData%\Ouroboros\ouroboros.toml`. The stored password, the state and
the logs live in the same folder. Logs are in its `logs` subfolder; warnings
and errors also go to the Windows Event Log (Application, source `Ouroboros`).

Restoring, with Ouroboros or with plain restic, is described in
[docs/RESTORE.md](docs/RESTORE.md).

Exit codes: `0` success, `1` error, `2` configuration error, `3` completed with
warnings, `4` a backup was skipped because not enough space could be freed.

## FAQ

**Why restic and not Borg?** Borg does not run natively on Windows. restic is a
single native executable, supports VSS, and its `prune` reclaims space
immediately, which capacity-based retention depends on.

**Does it use a lot of RAM?** Not by default. On machines with plenty of memory
the `high` memory profile raises read concurrency and pack size, which mostly
helps with many small files and fast disks. Compression ratio does not improve
meaningfully with more RAM once data is deduplicated.

**Is one local partition enough?** It protects against deletion, corruption and
accidental changes, not against losing the whole machine. Keep an off-site
copy as well (see the roadmap: repository mirroring).

## Roadmap

See [docs/ROADMAP.md](docs/ROADMAP.md).

## Code signing policy

Free code signing provided by [SignPath.io](https://about.signpath.io),
certificate by [SignPath Foundation](https://signpath.org).

- Committers and reviewers: [WildPino](https://github.com/WildPino)
- Approvers: [WildPino](https://github.com/WildPino)

Releases are built from this repository by the
[release workflow](.github/workflows/release.yml) on GitHub-hosted runners,
and each signing request is approved by hand. `Ouroboros.exe` includes the
official `restic.exe` of the [restic](https://restic.net) project,
unchanged and checked against its published SHA-256; it is not signed by
this project. Releases up to 0.2.0 are not signed.

### Privacy

This program will not transfer any information to other networked systems
unless specifically requested by the user or the person installing or
operating it. Backups go only to the repository the user configures.

<sub>The window is drawn by Microsoft's WebView2 Runtime, a part of Windows
covered by the [Microsoft Privacy Statement](https://privacy.microsoft.com/privacystatement);
the window loads only its own pages, from the program.</sub>

## License

MIT (see [LICENSE](LICENSE)).
