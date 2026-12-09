package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"github.com/WildPino/ouroboros/internal/gui"
	"github.com/WildPino/ouroboros/internal/lock"
	"github.com/WildPino/ouroboros/internal/notice"
	platformwin "github.com/WildPino/ouroboros/internal/platform/windows"
	"github.com/WildPino/ouroboros/internal/setup"
)

// errNoWindow reports that the window could not open because the WebView2
// Runtime is missing.
var errNoWindow = errors.New("the window cannot open")

// runWindow opens the main window, or brings an open one to the front.
// With uninstall it opens on the uninstall screen; if the window cannot
// open there it returns errNoWindow, so the caller can ask with message
// boxes instead.
func runWindow(self string, selfErr error, uninstall bool) (int, error) {
	tgt, err := setup.SystemTarget()
	if err != nil {
		message("Ouroboros cannot start: "+err.Error(), windows.MB_ICONERROR)
		return exitError, nil
	}
	if !uninstall {
		if code, done := refuseOlder(tgt, self); done {
			return code, nil
		}
	}
	dataPath, err := gui.DataPath()
	if err != nil {
		message("Ouroboros cannot start: "+err.Error(), windows.MB_ICONERROR)
		return exitError, nil
	}
	installer := sync.OnceValues(func() (*setup.Installer, error) {
		if selfErr != nil {
			return nil, selfErr
		}
		in, err := newInstaller(self, !uninstall)
		if err != nil {
			return nil, err
		}
		in.AcquireLock = acquireNow
		return in, nil
	})
	var removed atomic.Bool
	err = gui.Run(gui.Options{
		DataPath: dataPath,
		CLI:      gui.ExecRunner{Path: tgt.CLIPath()},
		Info: func() (gui.AppInfo, error) {
			info, err := appInfo(tgt, self)
			info.Uninstall = uninstall && !removed.Load()
			return info, err
		},
		Setup: gui.SetupDeps{
			Needed: func() (bool, error) { return setup.FirstSetupNeeded(tgt) },
			Install: func(ctx context.Context) error {
				in, err := installer()
				if err != nil {
					return err
				}
				_, err = in.Install(ctx)
				return err
			},
			WriteConfig: func(repository string, sources []string) error {
				in, err := installer()
				if err != nil {
					return err
				}
				return in.WriteFirstConfig(repository, sources)
			},
			ConfigPath: tgt.ConfigPath(),
		},
		Config: gui.ConfigDeps{
			Path: tgt.ConfigPath(),
			PartitionSize: func(path string) (uint64, error) {
				total, _, err := platformwin.DiskUsage(path)
				return total, err
			},
		},
		App: gui.AppDeps{
			Update: func(ctx context.Context) (gui.ChangeResult, error) {
				in, err := installer()
				if err != nil {
					return gui.ChangeResult{}, err
				}
				res, err := in.Install(ctx)
				notes := res.Notes
				if res.TaskUpdated {
					notes = append(notes, "The scheduled task runs the updated command line.")
				}
				if res.TaskCreated {
					notes = append(notes, "The automatic backups are scheduled again.")
				}
				return gui.ChangeResult{RestartNeeded: res.RestartNeeded, Notes: notes}, err
			},
			Uninstall: func(ctx context.Context, removeData bool) (gui.ChangeResult, error) {
				in, err := installer()
				if err != nil {
					return gui.ChangeResult{}, err
				}
				res, err := in.Uninstall(ctx, removeData)
				if err == nil {
					removed.Store(true)
				}
				return gui.ChangeResult{RestartNeeded: res.RestartNeeded, Notes: res.Notes}, err
			},
		},
	})
	if removed.Load() {
		removeBrowserData(dataPath)
	}
	switch {
	case err == nil, errors.Is(err, gui.ErrAlreadyOpen):
		if uninstall && !removed.Load() {
			return exitCancelled, nil
		}
		return exitOK, nil
	case errors.Is(err, gui.ErrRuntimeMissing):
		if uninstall {
			return exitError, errNoWindow
		}
		gui.ShowRuntimeMissing(err)
		return exitError, nil
	}
	message("The Ouroboros window could not open: "+err.Error(), windows.MB_ICONERROR)
	return exitError, nil
}

// refuseOlder stops an Ouroboros.exe that is older than the installed one,
// offering to open the installed one instead (docs/WIREFRAMES.md 8). done
// is false when this program may open its window.
func refuseOlder(tgt setup.Target, self string) (code int, done bool) {
	installed, err := (&setup.Installer{Target: tgt}).InstalledVersion()
	if err != nil || isInstalledFile(tgt, self) {
		return 0, false
	}
	if _, older := setup.Relate(version, installed); !older {
		return 0, false
	}
	q := fmt.Sprintf("A newer version of Ouroboros (%s) is installed. This file is version %s and was not used.\n\n"+
		"Open the installed version?", installed, displayVersion(version))
	if message(q, windows.MB_YESNO|windows.MB_ICONINFORMATION) == idYes {
		cmd := exec.Command(tgt.AppPath())
		if err := cmd.Start(); err != nil {
			message("The installed version could not be opened: "+err.Error(), windows.MB_ICONERROR)
			return exitError, true
		}
	}
	return exitOK, true
}

func displayVersion(v string) string {
	if len(v) > 1 && v[0] == 'v' {
		return v[1:]
	}
	return v
}

func isInstalledFile(tgt setup.Target, self string) bool {
	a, errA := os.Stat(self)
	b, errB := os.Stat(tgt.AppPath())
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// removeBrowserData deletes the window's WebView2 user data folder after
// an uninstall, the notifier's record of what it showed this user, and
// their Ouroboros folder if nothing else is in it. The browser processes
// end a moment after the window, so it retries for a few seconds;
// whatever stays is left.
func removeBrowserData(dir string) {
	for i := 0; i < 25; i++ {
		if err := os.RemoveAll(dir); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	parent := filepath.Dir(dir)
	_ = os.Remove(filepath.Join(parent, notice.ShownFile))
	_ = os.Remove(parent)
}

// acquireNow takes the run lock for the window's setup, which reports a
// running backup on the page instead of waiting in a message box.
func acquireNow(_ context.Context, name string) (*lock.Lock, error) {
	l, err := lock.Acquire(name)
	if errors.Is(err, lock.ErrLocked) {
		return nil, errors.New("a backup is running; try again when it has finished")
	}
	return l, err
}

// appInfo reports this program's version, the installed one, whether the
// first setup is still to be done, and whether this program can update the
// installed one.
func appInfo(tgt setup.Target, self string) (gui.AppInfo, error) {
	installed, err := (&setup.Installer{Target: tgt}).InstalledVersion()
	if err != nil {
		return gui.AppInfo{}, err
	}
	needed, err := setup.FirstSetupNeeded(tgt)
	if err != nil {
		return gui.AppInfo{}, err
	}
	info := gui.AppInfo{
		Version:          version,
		InstalledVersion: installed,
		SetupNeeded:      needed,
	}
	if newer, _ := setup.Relate(version, installed); newer && !needed && !isInstalledFile(tgt, self) {
		info.Update = gui.UpdateAvailable
	}
	return info, nil
}
