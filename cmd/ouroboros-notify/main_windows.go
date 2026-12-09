//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.sr.ht/~jackmordaunt/go-toast/v2/wintoast"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/WildPino/ouroboros/internal/notice"
)

// Exit codes; nobody sees them but Task Scheduler's history.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if isActivation(args) {
		return activated()
	}
	flags := flag.NewFlagSet("ouroboros-notify", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	cfgPath := flags.String("config", defaultConfig(), "configuration file of the scheduled run")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return exitUsage
	}
	f, err := notice.Read(notice.Path(filepath.Dir(*cfgPath)))
	if isNotExist(err) {
		// No run has published anything yet.
		return exitOK
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitError
	}
	now := time.Now()
	shownPath := filepath.Join(os.Getenv("LOCALAPPDATA"), "Ouroboros", notice.ShownFile)
	due, keep := notice.Due(notice.Current(f, now, uptime()), readShown(shownPath), now)
	if len(due) > 0 {
		title, body := notice.Message(due, now)
		if err := show(title, body); err != nil {
			// Nothing was shown: the alerts stay due for the next start.
			fmt.Fprintln(os.Stderr, err)
			return exitError
		}
	}
	if err := writeShown(shownPath, keep); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitError
	}
	return exitOK
}

func defaultConfig() string {
	pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		pd = os.Getenv("ProgramData")
	}
	return filepath.Join(pd, "Ouroboros", "ouroboros.toml")
}

var procGetTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

// uptime is how long Windows has been running.
func uptime() time.Duration {
	ms, _, _ := procGetTickCount64.Call()
	return time.Duration(ms) * time.Millisecond
}

// show displays one notification. Windows shows notifications only for a
// known application ID: the Start menu shortcut that setup creates
// carries it, with the activation class that lets a click open Ouroboros.
// An installation from the command line has no shortcut, so the ID is
// then registered for this user with the name to display.
func show(title, body string) error {
	// Push registers go-toast's activation object, which must answer for
	// the class on the shortcut.
	useActivator()
	if !hasShortcut() {
		if err := registerAppID(); err != nil {
			return err
		}
	}
	if err := wintoast.Push(notice.AppID, toastXML(title, body)); err != nil {
		return fmt.Errorf("show the notification: %w", err)
	}
	return nil
}

func hasShortcut() bool {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_CommonPrograms, 0)
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "Ouroboros.lnk"))
	return err == nil
}

func registerAppID() error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\AppUserModelId\`+notice.AppID, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("register the notification name: %w", err)
	}
	defer k.Close()
	return k.SetStringValue("DisplayName", "Ouroboros")
}
