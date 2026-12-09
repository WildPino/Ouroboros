# Testing

All tests work only in temporary directories. None of them touches real
repositories, real backup partitions or the scheduled task.

## Normal tests

```powershell
.\build.ps1 test          # go test ./...
.\build.ps1 race          # with the race detector
go test -short ./...      # skip the tests that run the real restic
```

Integration tests run the real `restic` (0.17 or later, found on `PATH`)
against repositories in temporary directories, and are skipped when restic is
not installed. They cover, among others:

- backup, snapshots, forget, prune, check, restore (also of parts selected
  by Windows paths) and tag;
- restic killed in the middle of backups and prunes, as a crash or a power
  loss would: the repository must still pass a full `check --read-data`, and
  the stale lock left behind must not block later operations;
- paths longer than 260 characters and non-ASCII names (accented Latin, Greek,
  Cyrillic, CJK, characters outside the Basic Multilingual Plane);
- `init`, `run`, `snapshots`, `pin`, `unpin`, `check`, `restore` and `status`
  end to end through the command line code.

The space manager has a simulation (`internal/space/sim_test.go`) that runs
long random histories against a fake repository with shared chunks and a
fixed disk, and checks the invariants of DESIGN.md §11 after every step.
`OUROBOROS_SIM_SEEDS=200 go test -run Simulation ./internal/space/` runs a
longer simulation than the default.

## Tests that need an elevated console

If PowerShell refuses to run the scripts below because of the execution
policy, start them with
`powershell -ExecutionPolicy Bypass -File .\scripts\<name>.ps1 <arguments>`.

Tests whose name contains `Admin` use system facilities, such as Volume
Shadow Copies, and run only with `OUROBOROS_ADMIN_TESTS=1` in an elevated
console. Otherwise they are skipped.

```powershell
# In a PowerShell started with "Run as administrator", from the repository root
.\scripts\admin-tests.ps1
```

The output is saved to `test-results\admin-tests.log`. Covered:

- **Locked files and VSS** (`TestAdminLockedFileVSS`): a file held open with
  no sharing, as Outlook does with its data files. Without VSS the snapshot is
  marked incomplete and names the file; with VSS the file is read from a
  shadow copy and restored intact. This creates a temporary shadow copy of the
  volume that holds the temporary directory.

## Disk-full test on a virtual disk

`scripts\diskfull-test.ps1` checks the whole space management on a real, small
NTFS volume: reclaiming space, recovery after a backup that runs out of space
(DESIGN.md §3.9), and the behaviour when not enough space can be freed. It
needs an elevated console and about 8 GB free on the drive that holds the
working folder.

```powershell
# In a PowerShell started with "Run as administrator", from the repository root
.\scripts\diskfull-test.ps1 -WorkDir D:\OuroborosDiskTest
```

The working folder must not exist or must be empty. The script:

1. builds `ouroboros.exe` into the working folder;
2. creates an expandable VHDX (`-SizeMB`, default 8192) with `diskpart`,
   formats it as NTFS and mounts it in a folder, without a drive letter;
3. writes a test configuration (min_free 300 MB, ballast 200 MB,
   `keep_min_snapshots = 1`, Event Log off) and runs `ouroboros init`, which
   asks for a test password;
4. runs `ouroboros run --force` for `-Iterations` rounds (default 14), adding
   `-ChunkMB` (default 300) of random data each round and keeping the last
   three rounds in the source folder;
5. halfway, another file leaves only the free space that the prediction asks
   for, and the round adds much more data than predicted: the backup runs out
   of space and Ouroboros must recover and retry;
6. near the end, another file fills the disk, so the reclaim may report that
   it cannot free enough (exit code 4);
7. verifies all the data with `ouroboros check --read-data 100`;
8. detaches the VHDX and deletes the working folder (`-Keep` keeps both).

It fails if an exit code other than 0, 3 or 4 appears (1 is accepted only in
the round that runs out of space, when the retry fails too), if the free
space stays below min_free without exit code 4, if a round takes more than 5
minutes (a backup stuck on a full disk was not stopped), if the final check
fails or if no reclaim happened. The output is saved to `test-results\diskfull-test.log`.

If the script is interrupted, detach the disk by hand: open `diskpart`, then
`select vdisk file="<WorkDir>\disk.vhdx"` and `detach vdisk`.

## The window

The tests of `internal/gui` check the bridge, the page files and their
server without a window. Two more open the real window and run only when
asked, since they need a desktop session and the WebView2 Runtime; no
administrator console is needed:

```powershell
$env:OUROBOROS_WINDOW_TESTS = '1'; go test -run TestWindow ./internal/gui/
```

- `TestWindowHardening` loads a hostile page (`internal/gui/testdata/hostile`)
  that opens popups, starts a download, sends requests and navigations
  outside the window's origin, loads a frame and sends malformed and invalid
  calls. Each must be refused, the inline script must not run, and only the
  one valid call may reach the command line, which the test replaces.
- `TestWindowPage` loads the real page and checks that it asks for the
  versions and the status through the bridge.

Each opens a window for a few seconds.

## Builds of Ouroboros.exe

```powershell
.\build.ps1 build             # bin\ouroboros.exe, and bin\app\Ouroboros.exe without restic
.\build.ps1 release-snapshot  # dist\: the command line zip, Ouroboros.exe with restic, checksums
```

`release-snapshot` is the same as `release-cli release-app
release-checksums`, the three steps the release workflow runs one by one:
the command line, then `Ouroboros.exe` embedding it, then the checksums, so
that each executable can be signed before the next step uses it.

`release-snapshot` downloads the restic release pinned in
`third_party/restic/restic.json` and stops if its SHA-256 differs. Both
targets then run `Ouroboros.exe --embedded-versions`, a hidden argument that
checks every embedded file against its recorded size and SHA-256 and prints
its version; the build fails if any file does not match. To run it by hand,
capture the output, since a windowed program has no console:

```powershell
$env:__COMPAT_LAYER = 'RunAsInvoker'   # only from a console that is not elevated
.\dist\Ouroboros.exe --embedded-versions | Out-String
```

## Install, update and uninstall by hand

The tests of `internal/setup` run setup in temporary folders and a registry
key below `HKEY_CURRENT_USER`. The real installation, with the UAC prompt,
Program Files, the machine `PATH` and "Installed apps", is checked by hand.
Use a virtual machine, Windows Sandbox or a spare computer, never the
computer whose backups matter, and a test repository on a test drive or
folder.

Build two versions from two different commits, so that the second is newer:

```powershell
.\build.ps1 release-snapshot; Copy-Item dist\Ouroboros.exe Ouroboros-old.exe
# commit something, then
.\build.ps1 release-snapshot; Copy-Item dist\Ouroboros.exe Ouroboros-new.exe
```

Copy both to the test machine. The command lines below run in an
Administrator PowerShell unless they say otherwise.

1. **Install.** Run `.\Ouroboros-old.exe install`: a message asks to install
   for all users; confirm. (Double-clicking it would start the guided setup
   instead, tested in the next section.) Check:
   - `C:\Program Files\Ouroboros` holds `Ouroboros.exe`, `LICENSE`,
     `bin\ouroboros.exe`, `restic\restic.exe` and `restic\LICENSE`, and
     nothing ending in `.old` or `.new`;
   - the Start menu has "Ouroboros", which opens the window;
   - Settings, Apps, "Installed apps" lists Ouroboros with its version,
     the publisher "SirProjects" and its size;
   - in a new terminal that is not elevated, `ouroboros version` prints the
     version, `where.exe ouroboros` finds only `bin\ouroboros.exe`, and
     `where.exe restic` does not list the Ouroboros folder;
   - `icacls C:\ProgramData\Ouroboros` lists only `NT AUTHORITY\SYSTEM` and
     `BUILTIN\Administrators`, and `(Get-Acl C:\ProgramData\Ouroboros).Owner`
     is `BUILTIN\Administrators`.
2. **Configure and schedule.** Create the configuration with
   `ouroboros config init > C:\ProgramData\Ouroboros\ouroboros.toml`, set the
   test repository and one job in it, and run
   `ouroboros config validate`. Run `.\Ouroboros-old.exe install` again: it
   asks to repair the same version, and because the configuration was
   edited by hand and has no `restic_path`, the final message asks to set
   `restic_path = 'C:\Program Files\Ouroboros\restic\restic.exe'`, without
   changing the file. Set it, then run `ouroboros init`,
   `ouroboros run --force` and `ouroboros install`. `ouroboros status` shows
   the backup and the task.
3. **Update while a backup runs.** Start `ouroboros run --force` in one
   terminal and, while it runs, `.\Ouroboros-new.exe install` in another:
   setup asks to retry until the backup ends, then updates. Check that the
   message mentions the scheduled task, that `ouroboros version` prints the
   new version, that "Installed apps" shows it, and that
   `schtasks /Query /TN \Ouroboros\Tick /XML` still runs
   `C:\Program Files\Ouroboros\bin\ouroboros.exe`.
4. **Update while the installed program runs.** Open "Ouroboros" from the
   Start menu and leave its window open; run `.\Ouroboros-new.exe install`
   again. The open window closes, the files are replaced, and nothing ending
   in `.old` or `.new` is left in the program folder.
5. **Refuse an older version.** `.\Ouroboros-old.exe install` refuses at
   once, without asking first, saying that a newer version is installed,
   and changes nothing.
6. **Pause survives an update.** `ouroboros pause`, then
   `.\Ouroboros-new.exe install`: `ouroboros status` still says paused. Run
   `ouroboros resume`.
7. **Uninstall, keeping the data.** From Settings, Apps, "Installed apps",
   uninstall Ouroboros: Windows asks for administrator rights, and the window
   opens on "Uninstall Ouroboros" with the backup folder named. Leave the
   box unticked, click "Uninstall" and "OK" in the message that follows.
   Without the WebView2 Runtime the same questions come as message boxes:
   Yes to removing Ouroboros, No to removing the configuration. Each box
   waits for an answer, as does the one that a double-click on
   Ouroboros.exe shows then, whose Microsoft page opens only after Yes.
   Check that the task is gone (`schtasks /Query /TN \Ouroboros\Tick`
   fails), the Start menu entry is gone, a new terminal no longer finds
   `ouroboros`, the notification activator is gone
   (`reg query HKLM\SOFTWARE\Classes\CLSID\{4FDF17BB-E3F0-4586-AF93-11D9FFDB84B3}`
   fails), and `C:\ProgramData\Ouroboros` and the test repository are
   still there. The
   message says that some files go at the next restart; restart, and
   `C:\Program Files\Ouroboros` is gone.
8. **Reinstall, then uninstall everything.** Before restarting after step 7,
   `.\Ouroboros-new.exe install`. The question says that it replaces the copy
   already in the program folder, and the final message that the automatic
   backups are scheduled again. `ouroboros status` shows the configuration
   used again and the task installed, and
   `(Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager').PendingFileRenameOperations`
   no longer lists anything below `C:\Program Files\Ouroboros`. Uninstall with
   `& 'C:\Program Files\Ouroboros\Ouroboros.exe' uninstall`, ticking "Also
   remove the settings and the saved password" (or answering Yes twice in
   the message boxes), and restart. Nothing may be left:
   - `C:\Program Files\Ouroboros` and `C:\ProgramData\Ouroboros`;
   - the key
     `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Ouroboros`;
   - the `bin` folder in the machine `PATH`
     (`[Environment]::GetEnvironmentVariable('Path', 'Machine')`);
   - the Start menu entry and the task;
   - the Event Log source
     `HKLM\SYSTEM\CurrentControlSet\Services\EventLog\Application\Ouroboros`.

   The test repository must still be there, with its snapshots
   (`restic -r <repository> snapshots`, with the written-down password).
9. **Version 0.1.0 installed by hand.** On a machine where version 0.1.0 runs
   from `C:\Program Files\Ouroboros\ouroboros.exe` with its scheduled task,
   run `.\Ouroboros-new.exe install`. The question says that it replaces the
   copy already in `C:\Program Files\Ouroboros`. The old `ouroboros.exe` is replaced by
   `Ouroboros.exe` (the same name for Windows), the message says that the
   scheduled task now runs the installed command line, and the task XML
   names `bin\ouroboros.exe`. The next scheduled run succeeds
   (`ouroboros status`).

## First setup from the window by hand

The tests of `internal/gui` and `internal/setup` cover `setup.run` with a
fake command line and the configuration it writes. The whole first setup is
checked by hand, on a machine as above, with a release build
(`.\build.ps1 release-snapshot`, which embeds restic) and a spare drive or
partition for the backups.

1. **Clean machine, one account.** Download or copy `dist\Ouroboros.exe`,
   double-click it and approve the prompt. Step 1 lists the drives with
   their free space, the Windows drive with its warning and removable
   drives with theirs; the folder is `<drive>:\Ouroboros`. "Change..." on a
   folder that is not empty is refused at the end of step 3 and the window
   returns to step 1 with the reason. Step 2 suggests Documents, Desktop
   and Pictures of this account; "Add a folder..." refuses the backup
   folder and folders inside it. Step 3 refuses short or different
   passwords and an unticked box, keeping what was typed. "Start backing
   up" shows the four steps; the first backup shows its progress, and the
   main view appears when it
   ends. Then `ouroboros status` shows the job "Files", the task and
   one snapshot, and `C:\ProgramData\Ouroboros\ouroboros.toml` has
   `restic_path` set to the installed restic.
2. **Close during the first backup.** Repeat on a clean machine and close
   the window while the first backup runs: `ouroboros status` shows the
   backup running and then finished.
3. **Standard user, administrator's password.** Sign in as a standard user
   and double-click `Ouroboros.exe`; approve the prompt with an
   administrator's name and password. Step 2 suggests the standard user's
   folders (`C:\Users\<standard user>\...`), not the administrator's, and
   "Add a folder..." starts in the standard user's profile. The window
   opens normally, which shows that the browser data folder is the standard
   user's.
4. **A second download.** With the window open after setup, double-click
   another copy of `Ouroboros.exe` from another folder: the open window
   closes and the new one opens. Double-clicking the installed program from
   the Start menu while it is open only brings it to the front.
5. **Set up already.** Double-click `Ouroboros.exe` again: the main view
   opens, not the setup.

## The main window by hand

The tests of `internal/gui` cover `app.update` and `app.uninstall`, with
their native confirmation, through a fake installer, and
`TestWindowCloseFromPage` checks that the page's "Close" and "Cancel" close
the window. The screens are checked by hand on a machine set up as in the
previous section, with two release builds where the second is newer.

1. **Backups.** Open Ouroboros from the Start menu. Each backup shows its
   result, the next run, its folders and its number of versions, as
   `ouroboros status` does; the backup drive shows used, free and the space
   kept free, and the oldest version. "Back up now" starts a backup: the
   bar fills, every "Back up now" is disabled with "A backup is running.",
   and the versions grow by one when it ends.
2. **While the task runs.** Start `ouroboros run --force` in an elevated
   terminal with the window open: the window shows the same progress within
   5 seconds, and "Back up now" is disabled until it ends.
3. **Pause and resume.** "Pause" turns the line to "Automatic backups:
   Paused", and `ouroboros status` agrees; "Resume" turns it back.
4. **Problems.** Add to a backup a folder with a file locked by another
   program, run it: the card says "OK with warnings" and the problem is
   listed under "Recent problems".
5. **Update.** Double-click the newer `Ouroboros.exe` from another folder:
   the window shows "Update Ouroboros" with both versions. "Update" installs
   it and "Open Ouroboros" shows the backups; "Installed apps" shows the new
   version. Double-click the older file afterwards: a message says a newer
   version is installed, and "Yes" opens the installed one.
6. **Uninstall from Settings.** Settings, "Uninstall Ouroboros...", then
   "Cancel" returns to Settings. "Uninstall", then "Cancel" in the message
   that follows, changes nothing. "Uninstall" and "OK" remove Ouroboros;
   "Close" closes the window, and `%LOCALAPPDATA%\Ouroboros` of the signed-in
   user is gone, or holds only files that a restart frees.

## Backups and settings by hand

The tests of `internal/gui` cover the `config.*` and `jobs.*` calls on
configuration files in temporary folders: the folder allowlist, the
hand-edit warning, the native confirmations and the deletion of a removed
backup's versions through a fake command line. On a machine set up as above:

1. **Add a backup.** "+ Add backup", name `Test`, add a folder, the pattern
   `*.tmp`, every 1 hour, "Save". `ouroboros config validate` passes and
   `ouroboros status` lists `Test`; the next tick backs it up.
2. **Edit.** "Edit" on `Test`: the name cannot be changed. Remove the
   pattern, add another folder, "Save"; the configuration file shows the
   change and the next backup of `Test` includes the new folder.
3. **Hand-edited file.** Add a comment line to
   `C:\ProgramData\Ouroboros\ouroboros.toml`, then save any change in the
   window: the warning appears; "Cancel" leaves the file as it is, "Save
   anyway" rewrites it without the comment.
4. **Settings.** Change "Run backups at" to "Lowest" and save: no message
   box. Change "Always keep free" to a higher value and save: Windows asks,
   listing the change; "Cancel" leaves the file as it is.
5. **Remove a backup.** "Remove this backup" on `Test`, "Remove", then "OK"
   in the message box: `Test` is gone from the window and the file, and
   "1 removed backup still has N versions." appears once its versions are
   read, N being the versions `ouroboros snapshots --job Test` lists.
6. **Delete its versions.** "Manage", "Delete..." on `Test`: the screen
   lists the versions and the space; "Delete" stays disabled until `Test` is
   typed exactly, Windows asks once more, and the progress shows until the
   end. `ouroboros snapshots` no longer lists `Test`. Start a backup first
   and try again: the screen says a backup is running.

## Restore by hand

`TestIntegrationRestoreSubfolder` restores chosen entries of a folder back
into it with the real restic, in temporary folders, and checks that the
other entries keep their current content. The tests of `internal/gui` cover
`restore.run`, `restore.cancel` and `restore.openFolder` through a fake
command line: the folder allowlist, the native confirmation before
restoring over the originals, one restore at a time, and "Stop". On a
machine set up as above, with a backup of a test folder holding a few
files and a subfolder:

1. **To a new folder.** "Restore", choose the backup and the newest
   version, "Open >". Move into the subfolder and back: the ticks stay.
   Tick one file and the subfolder, keep "A new folder", "Restore": the
   bar fills, then "Open folder" shows `Desktop\Restored YYYY-MM-DD` with
   the files below their full path, identical to the originals
   (`Get-FileHash` on both). A second restore the same day goes to
   `Restored YYYY-MM-DD (2)`.
2. **To a chosen folder.** "Change...", pick an empty folder, "Restore": the
   files go there. Pick a folder that is not empty: the restore is refused
   and says why.
3. **Over the original.** Change one file of the test folder and delete
   another, then restore both with "The original place": the window asks,
   then Windows asks; "Cancel" in the message box restores nothing. With
   "OK" both files are back with their backed-up content, and the other
   files in the folder are unchanged.
4. **Stop.** Restore a large folder to a new folder and press "Stop": the
   window says how many files were restored, and Task Manager shows no
   `restic.exe` left. Start another and close the window instead: again no
   `restic.exe` is left.



## Unusual backups and notifications by hand

The tests of `internal/space`, `internal/scheduler` and `cmd/ouroboros`
cover the deletion hold (DESIGN.md §3.10), including
`TestSimulationMassChange`, which rewrites every file of a job after 200
simulated days and checks that no version is forgotten until the hold is
released. `internal/notice` covers which alerts are notified and when, and
`TestNotifyTaskXML` the notification task, `TestActivator` the class that
receives a click (served by the test itself, with nothing registered). Showing a notification needs a
signed-in user, so the rest is checked by hand, on a test machine set up as
in the sections above, never on a computer whose backups matter:

1. **Tasks.** After setup, Task Scheduler lists `\Ouroboros\Tick` and
   `\Ouroboros\Notify`; the second runs as the group Users.
   `C:\ProgramData\Ouroboros\notices\alerts.json` exists and a normal
   (not elevated) PowerShell can read it, while `state.json` next to it
   stays unreadable.
2. **Unusual backup.** Back up a test folder a few times, then copy into it
   new files 20 times larger than what the backups usually add and above
   1% of the backup drive, and back up again. The window shows the red
   box; `ouroboros status` shows the hold, and `ouroboros run` exits with
   code 5 while it lasts.
3. **Notification.** Within a minute of that backup a notification says
   the folder changed far more than usual. With the window closed, a click
   on it, on the banner or later in the notification center, opens
   Ouroboros after the Windows administrator prompt; with the window
   already open, that window comes to the front. Running the task again by
   hand (Task Scheduler, "Run") shows nothing: it was shown less than 20
   hours ago.
4. **Release.** "It was expected, continue", then "OK" in the Windows
   message: the box goes away, `ouroboros status` no longer shows the
   hold and `ouroboros run` exits with 0.
5. **Unplugged drive.** With the backup drive unplugged for more than a
   day and the machine on mains power, a notification asks whether the
   backup drive is connected, within a minute of the run that finds the
   drive missing past that day, and `ouroboros status` says that the
   drive is not connected. Moving the clock forward instead is not enough:
   the alert is written, but Windows did not show the notification on the
   test machine until the clock was right again.
6. **Command line only.** On a machine without the Start menu entry, with
   `ouroboros-notify.exe` next to `ouroboros.exe` and `ouroboros install`:
   the notifications appear under the name Ouroboros, and a click only
   closes them.
7. **Turned off.** Windows Settings, System, Notifications: turning
   Ouroboros off stops them.
