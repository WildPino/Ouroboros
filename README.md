<p align="center">
  <img src="docs/images/icon.png" width="96" height="96" alt="">
</p>

<h1 align="center">Ouroboros</h1>

<p align="center">
  <strong>Backups for Windows that look after themselves.</strong><br>
  Choose a drive and your folders once. Ouroboros keeps every version that fits<br>
  and makes room on its own when the drive fills up.
</p>

<p align="center">
  <a href="https://github.com/WildPino/Ouroboros/releases/latest"><strong>Download for Windows</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="#how-it-works">How it works</a>
  &nbsp;&middot;&nbsp;
  <a href="#questions">Questions</a>
</p>

<p align="center">
  <a href="https://github.com/WildPino/Ouroboros/releases/latest"><img src="https://img.shields.io/github/v/release/WildPino/Ouroboros?label=release" alt="Latest release"></a>
  <img src="https://img.shields.io/badge/Windows-10%20%7C%2011-0078d4" alt="Windows 10 and 11">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-2ea043" alt="MIT license"></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/main-dark.png">
    <img src="docs/images/main-light.png" alt="The Ouroboros window: three backups with their last result and versions, and the space used on the backup drive">
  </picture>
</p>

Most backup programs ask how long to keep your history: 30 days, 12 months,
10 versions. Guess too short and the version you need is already gone. Guess
too long and the drive fills up, backups start failing, and nobody notices
until the day a file has to come back.

Ouroboros asks a simpler question: **which drive can the backups use?** It
fills that drive with as much history as fits. When room runs short, it
removes the oldest versions first and never the newest, like the serpent
eating its own tail.

<p align="center">
  <img src="docs/images/space.svg" width="840" alt="The backup drive as a row of versions with a margin always kept free: each new backup adds a version, and the oldest ones make room">
</p>

## What you get

- **Set up in a minute.** Three questions: which drive, which folders, which
  password. From then on backups run by themselves every few hours, and catch
  up after the computer was off.
- **Months of history in little space.** Each version stores only what
  changed, deduplicated and compressed, so many versions take little more
  than one copy.
- **A drive that never fills up.** Before each backup Ouroboros works out how
  much room it needs and makes it first. A margin always stays free, and the
  newest versions are never touched.
- **Told when something is wrong.** A Windows notification appears when
  backups fail, stop (say the backup drive was left unplugged) or change in
  a suspicious way, so you find out without opening the program.
- **Open files too.** Volume Shadow Copy backs up files that are open or in
  use, such as mail archives and documents you are working on.
- **Files back in three clicks.** Pick a date, tick what you need, and restore
  it to a new folder or right where it was.
- **Private by design.** Everything is encrypted with your password before it
  is written. No account, no cloud, no telemetry: your data stays on your
  drives.
- **No lock-in.** Ouroboros is built on [restic](https://restic.net), a
  widely used open source backup engine. Your backups are plain restic
  repositories, readable with restic on any system, with or without
  Ouroboros.
- **Free and open source,** under the MIT license.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/restore-dark.png">
    <img src="docs/images/restore-light.png" alt="Restoring: a version of the Documents folder, with one folder and one file ticked, restored to a new folder on the desktop">
  </picture>
</p>

## Get started

1. Download **`Ouroboros.exe`** from the
   [latest release](https://github.com/WildPino/Ouroboros/releases/latest).
2. Double-click it and approve the administrator prompt.
3. Answer three questions. The first backup starts right away.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/setup1-dark.png">
    <img src="docs/images/setup1-light.png" alt="The first of the three setup steps: choosing the drive for the backups">
  </picture>
</p>

> [!IMPORTANT]
> Write down the password and keep it somewhere other than the computer.
> Without it the backups cannot be decrypted, by Ouroboros or by anyone.

> [!NOTE]
> Ouroboros is not code-signed yet, so the first time Windows may show
> "Windows protected your PC". Choose **More info**, then **Run anyway**.
> Every release is built in public from this repository; see
> [Trust and privacy](#trust-and-privacy) for how to check the download.
> Windows 11 with Smart App Control turned on blocks unsigned programs and
> offers no way past it.

You need Windows 10 or 11 (64-bit) and, ideally, a second drive or partition
for the backups. The window uses Microsoft's WebView2 Runtime, which is part
of Windows 11 and of most Windows 10 installations; if it is missing, the
window offers to open Microsoft's download page.

<details>
<summary>What setup changes on the computer</summary>

<br>

Setup installs Ouroboros in `C:\Program Files\Ouroboros`, writes the
configuration in `C:\ProgramData\Ouroboros`, creates the backup folder on the
chosen drive and adds two tasks to Task Scheduler: one runs the automatic
backups, the other shows notifications to whoever is signed in. Ouroboros
then appears in the Start menu and in "Installed apps".

Closing the window changes nothing: the scheduled tasks do the work. Running
a newer `Ouroboros.exe` updates the installed program. Uninstalling, from
Settings in the window or from "Installed apps", keeps the backups: the backup
folder and, next to it, a reserve file of the same name ending in `.ballast`
(2 GB by default) that guarantees room for cleanup on a full drive. Both can
be deleted by hand afterwards.

The command line is installed too, as `ouroboros` in a new terminal.

</details>

## Is it ready?

Ouroboros is young and actively developed. It stands on restic, developed
since 2014, and never writes backup data itself: every byte goes through
restic, in restic's own format. Each release is built and tested in public by GitHub
Actions.

As with any backup program, restore one file after setting it up. It takes a
minute, and from then on you know it works on your machine.

## How it works

A scheduled task wakes Ouroboros every 15 minutes. For each backup that is
due, it predicts how much the new version will add, frees space if needed by
removing the oldest versions that are allowed to go, and then lets restic do
the backup.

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

Safety rails keep history from being removed too eagerly: the newest three
versions of each backup and anything from the last 24 hours are never
removed, versions you pin are kept, and a reserve file guarantees that cleanup
can run even on a full drive. A backup that suddenly adds far more than usual
stops all removal until you have checked it. The limits can be changed in
Settings.

| Under the hood | How |
|---|---|
| Versioned, incremental history | restic snapshots, deduplicated across files, folders and versions |
| Compression | restic repository format v2, `max` (zstd) by default |
| Encryption | restic, always on (AES-256) |
| Folders and whole drives | any path, including `E:\` |
| Open and locked files | Volume Shadow Copy (VSS) |
| Integrity checks | weekly `restic check`; every month a part of the stored data (5% by default) is read back and verified |
| Low impact | backups run at below-normal priority |

The full design is in [docs/DESIGN.md](docs/DESIGN.md).

## Command line

Everything the window does is also a command, with `--json` output for
scripts:

```powershell
ouroboros status                 # backups, last results, space, history depth
ouroboros reclaim --dry-run      # what would be removed to free space
ouroboros restore 8b71d0aa --target D:\restore --include 'C:\Users\me\Documents\taxes'
```

Installing without the window, the configuration file and every command are
described in [docs/COMMAND-LINE.md](docs/COMMAND-LINE.md). Restoring with
plain restic, without Ouroboros, is in [docs/RESTORE.md](docs/RESTORE.md).

## Questions

**Is it really free?**
Yes. Ouroboros is open source under the MIT license, with no paid version
and no account.

**What happens to my backups if Ouroboros stops being developed?**
Nothing. They are standard restic repositories, and
[docs/RESTORE.md](docs/RESTORE.md) explains how to restore them with restic
alone, on Windows, macOS or Linux.

**Can I back up a whole drive, and get back a single file?**
Both. A backup can be any folder or a whole drive such as `E:\`, and a
restore can be one file, a few folders or everything.

**How big should the backup drive be?**
The first backup takes roughly the size of the data, compressed. After that
each version adds only what changed. Any extra room becomes history: the
larger the drive, the further back you can go.

**Will it slow down my computer?**
The first backup reads everything once. After that restic reads only the
files that changed, and backups run at below-normal priority.

**Why restic and not Borg?**
Borg does not run natively on Windows. restic is a single native executable,
supports VSS, and its `prune` frees space immediately, which capacity-based
retention depends on.

**What if ransomware encrypts my files?**
Encrypted files no longer match anything already backed up, so the next
backup adds far more than usual. When a backup does, Ouroboros stops
removing old versions and shows a warning with the date to restore from. The
versions made before the change stay until you decide.

**Is one backup drive enough?**
It protects against deleted files, corrupted files and unwanted changes, not
against losing the whole computer. Keep a copy somewhere else as well;
mirroring the backups to a second place is on the [roadmap](docs/ROADMAP.md).

## Trust and privacy

<a name="code-signing-policy"></a>

Releases are built from this repository by the
[release workflow](.github/workflows/release.yml) on GitHub-hosted runners,
and each one lists the SHA-256 of its files in `checksums.txt`. To check a
download, run `Get-FileHash Ouroboros.exe` in PowerShell and compare the
result. `Ouroboros.exe` includes the official `restic.exe` of the
[restic](https://restic.net) project, unchanged and checked against its
published SHA-256. Releases are not code-signed yet.

This program will not transfer any information to other networked systems
unless specifically requested by the user or the person installing or
operating it. Backups go only to the repository the user configures.

<sub>The window is drawn by Microsoft's WebView2 Runtime, a part of Windows
covered by the [Microsoft Privacy Statement](https://privacy.microsoft.com/privacystatement);
the window loads only its own pages, from the program.</sub>

## Feedback

Found a bug, or missing something? [Open an issue](https://github.com/WildPino/Ouroboros/issues).
If Ouroboros is useful to you, a star on GitHub helps other people find it.

## License

MIT (see [LICENSE](LICENSE)). The licenses of the libraries built into
Ouroboros are installed with it, in `THIRD-PARTY-NOTICES.txt`.
