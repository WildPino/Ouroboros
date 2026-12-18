# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.3.0] - 2026-12-18

### Added

- A backup that adds far more than usual, as when files are encrypted by
  ransomware, stops every automatic deletion of old versions until an
  administrator checks it: the window shows what happened and the date to
  restore from, and `ouroboros release-hold` (or the button in the window)
  allows deletion again. `surge_factor` and `surge_min` set the threshold.
  Exit code `5` while the hold lasts.
- Windows notifications when backups need attention, even if nobody opens
  the window: an unusual backup, backups failing or not running for more
  than a day (as with the backup drive unplugged), a failed check,
  automatic backups paused for more than a week, or no backup run at all
  for two days. Each problem is shown again once a day while it lasts. A
  second scheduled task runs the new `ouroboros-notify.exe` for the
  signed-in user, without administrator rights; Windows Settings can turn
  the notifications off. A click on a notification opens Ouroboros.
- `THIRD-PARTY-NOTICES.txt`, installed next to `LICENSE` and included in
  the command line zip, with the licenses of the libraries built into
  Ouroboros.

### Changed

- The backup that the first setup creates is named "Files" instead of
  "Documents", since it holds whatever folders were chosen. Existing
  backups keep their name.

### Fixed

- The growth predicted for the next backups included the job's first backup,
  which adds everything. For the next 10 backups Ouroboros kept room for far
  more than they would add, and on a full drive removed old versions for it.
  The first backup, the first after a change of folders or excludes, and
  unusual backups no longer count.
- The folder picker of the window could, rarely, fail or close the window:
  Windows could write the chosen folder to a stale address after the
  program's memory moved.
- The password step of the first setup emptied both fields and the
  "written down" box after every refused attempt, and kept the old message
  while the password was typed again. It now keeps them, selects the field
  to correct, and clears the message on the next change.
- Without the WebView2 Runtime, the message explaining that it is needed
  closed by itself as if Yes had been chosen, and only Microsoft's page
  opened. Uninstalling from "Installed apps" on such a computer stopped
  the same way, as if No had been chosen. The messages now wait for an
  answer.
- With the backup drive unplugged, `ouroboros status` and the window said
  "cannot measure the repository partition: no existing ancestor of ...".
  They now say that the backup drive is not connected, and no longer try
  to read the repository.
- After an uninstall from the window, the window's browser data stayed in
  `%LOCALAPPDATA%\Ouroboros`, also after a restart. The window now closes
  its browser when it closes, waits longer for it to let go, and has
  Windows delete what is left at the next restart. In one test, with the
  administrator prompt approved by another account, about 30 MB still
  stayed there; the folder can be deleted by hand after an uninstall.

## [0.2.1] - 2026-11-30

### Fixed

- The first backup of a job read all its files twice: once with
  `restic backup --dry-run` to estimate the space it needs, then for the
  backup itself. On a large drive the estimate took hours, and started
  over whenever the computer stopped before the backup. The estimate now
  adds up the file sizes from the folder listings, in minutes.

### Changed

- The README is rewritten around what Ouroboros does for its user, with
  screenshots; the command line reference moved to `docs/COMMAND-LINE.md`.

## [0.2.0] - 2026-11-29

### Added

- `Ouroboros.exe`, one download that installs and runs everything: it
  includes the command line and a pinned official restic, asks for
  administrator rights and opens a window.
- Guided first setup: the backup drive and folder, the folders to back up,
  and the password; it then installs the program, creates the storage,
  schedules the backups and starts the first one.
- Installation in `C:\Program Files\Ouroboros`, with a Start menu entry, an
  entry in "Installed apps" and the command line on the machine `PATH`.
  Running a newer `Ouroboros.exe` updates it; an older one refuses. Version
  0.1.0 copied by hand is replaced, and its scheduled task kept. Installing
  again after an uninstall that kept the settings schedules the backups
  again.
- Main window: each backup with its result, next run, folders and versions,
  "Back up now", the backup drive's space, recent problems, pause and resume
  of the automatic backups, refreshed while it is open.
- Adding, editing and removing backups, and the space settings, from the
  window; a configuration edited by hand is not overwritten without asking.
- Restore from the window: choose a version by date, tick files and folders,
  and restore them to a new folder or back where they were, with progress
  and "Stop".
- Deleting the versions of a removed backup, from the window or with
  `forget-job`, after typing its name.
- Uninstall from the window or from "Installed apps", optionally removing the
  configuration and the stored password; the backups stay.
- Changes that can delete backups or replace files ask once more in a
  Windows message box.
- Commands: `ls`, `restore --original`, `forget-job`, `pause`, `resume`, and
  `--json` output for most commands, described in `docs/JSON.md`.
- `init --password-stdin`.

### Changed

- `status` reports each job's folders and the warnings of its last backup,
  and shows a job that the run in progress is backing up as running instead
  of failed.

### Fixed

- `init --password-stdin` ignores the byte order marks that Windows
  PowerShell 5.1 can put before piped text, which became part of the stored
  password, and refuses a password that is not UTF-8.
- A run of the scheduled task, as `SYSTEM`, was invisible to `status` in an
  administrator console, which reported that it could not tell whether a
  run was in progress.
- A failed prune or check counted as done until the next interval, a week
  by default. It is now retried after `retry_after`, and `status` shows
  the last success and the failure. A successful prune or check is now
  written in the log too.
- `config init` printed "Location:" before the default path even with
  `--config`; it now says "Default location:".

## [0.1.0] - 2026-11-25

First release.

### Added

- Backups with restic 0.17 or later: one repository, several jobs with their
  own folders or volumes, excludes and interval; maximum compression; Volume
  Shadow Copies for open files.
- Capacity-based retention: before each backup the growth is predicted from
  the previous runs and the oldest snapshots are removed until it fits, keeping
  `min_free` and the room prune needs. Never below `keep_min_snapshots` per
  job, never the newest snapshot of a job, never snapshots newer than
  `protect_newer_than` or pinned.
- Optional time-based retention (`keep_daily`, `keep_weekly`, ...) and
  `max_repo_size`.
- Recovery when a backup fills the disk: a ballast file is released, the
  partial data pruned, older snapshots removed and the backup retried once. A
  backup that stays stuck on a full disk is stopped after a minute instead of
  waiting for restic's retries.
- Scheduling through one Windows scheduled task, running as `SYSTEM` every 15
  minutes by default, with catch-up after the PC was off and a retry delay after
  failures. Interval timing is not affected by daylight saving changes.
- Routine prune and integrity checks, with a partial read of the data at a
  longer interval.
- Commands: `init`, `run`, `status`, `snapshots`, `restore`, `pin`, `unpin`,
  `check`, `reclaim --dry-run`, `install`, `uninstall`, `doctor`,
  `config init`, `config validate`, `version`.
- Repository password stored encrypted with DPAPI and readable only by
  administrators; never passed in arguments, environment variables or logs.
- Daily rotating logs next to the configuration, and warnings and errors in
  the Windows Event Log.
- Memory profiles (`low`, `auto`, `high`) for restic's read concurrency and
  pack size.
- Documentation: restore guide, with Ouroboros and with plain restic, and test
  procedures, including a disk-full test on a virtual disk.

[0.3.0]: https://github.com/WildPino/Ouroboros/releases/tag/v0.3.0
[0.2.1]: https://github.com/WildPino/Ouroboros/releases/tag/v0.2.1
[0.2.0]: https://github.com/WildPino/Ouroboros/releases/tag/v0.2.0
[0.1.0]: https://github.com/WildPino/Ouroboros/releases/tag/v0.1.0
