package main

import (
	"context"
	"errors"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/WildPino/ouroboros/internal/gui"
	"github.com/WildPino/ouroboros/internal/lock"
	"github.com/WildPino/ouroboros/internal/setup"
)

// runWindow opens the main window, or brings an open one to the front.
func runWindow(self string, selfErr error) int {
	tgt, err := setup.SystemTarget()
	if err != nil {
		message("Ouroboros cannot start: "+err.Error(), windows.MB_ICONERROR)
		return exitError
	}
	dataPath, err := gui.DataPath()
	if err != nil {
		message("Ouroboros cannot start: "+err.Error(), windows.MB_ICONERROR)
		return exitError
	}
	installer := sync.OnceValues(func() (*setup.Installer, error) {
		if selfErr != nil {
			return nil, selfErr
		}
		in, err := newInstaller(self, true)
		if err != nil {
			return nil, err
		}
		in.AcquireLock = acquireNow
		return in, nil
	})
	err = gui.Run(gui.Options{
		DataPath: dataPath,
		CLI:      gui.ExecRunner{Path: tgt.CLIPath()},
		Info:     func() (gui.AppInfo, error) { return appInfo(tgt) },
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
	})
	switch {
	case err == nil, errors.Is(err, gui.ErrAlreadyOpen):
		return exitOK
	case errors.Is(err, gui.ErrRuntimeMissing):
		gui.ShowRuntimeMissing(err)
		return exitError
	}
	message("The Ouroboros window could not open: "+err.Error(), windows.MB_ICONERROR)
	return exitError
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

// appInfo reports this program's version, the installed one, and whether
// the first setup is still to be done.
func appInfo(tgt setup.Target) (gui.AppInfo, error) {
	installed, err := (&setup.Installer{Target: tgt}).InstalledVersion()
	if err != nil {
		return gui.AppInfo{}, err
	}
	needed, err := setup.FirstSetupNeeded(tgt)
	if err != nil {
		return gui.AppInfo{}, err
	}
	return gui.AppInfo{
		Version:          version,
		InstalledVersion: installed,
		SetupNeeded:      needed,
	}, nil
}
