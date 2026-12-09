//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"git.sr.ht/~jackmordaunt/go-toast/v2/wintoast"
	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"

	"github.com/WildPino/ouroboros/internal/notice"
)

// activationWait bounds how long a notifier started by Windows waits for
// the click it was started for.
const activationWait = 30 * time.Second

var (
	ole32                   = windows.NewLazySystemDLL("ole32.dll")
	procCoRegisterClassObj  = ole32.NewProc("CoRegisterClassObject")
	procCoRevokeClassObject = ole32.NewProc("CoRevokeClassObject")
	procAllowSetForeground  = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")
)

// clicked receives a click on a notification of this program, from the
// activation callback that go-toast's COM object calls.
var clicked = make(chan struct{}, 1)

// useActivator makes go-toast's activation object answer for
// notice.ActivatorCLSID, the class on the Start menu shortcut, and report
// clicks on clicked. The notifier never reads what the notification sends
// back: a click only ever opens Ouroboros.
func useActivator() {
	wintoast.GUID_ImplNotificationActivationCallback = ole.NewGUID(notice.ActivatorCLSID)
	wintoast.SetActivationCallback(func(string, string, []wintoast.UserData) {
		select {
		case clicked <- struct{}{}:
		default:
		}
	})
}

// isActivation reports whether COM started this program to deliver a click.
func isActivation(args []string) bool {
	return len(args) == 1 && (strings.EqualFold(args[0], "-Embedding") || strings.EqualFold(args[0], "/Embedding"))
}

// activated serves the activation class until the click arrives, then
// opens Ouroboros.
func activated() int {
	useActivator()
	switch err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); {
	case err == nil, errors.Is(err, windows.Errno(1)): // S_OK, S_FALSE
		defer windows.CoUninitialize()
	default:
		fmt.Fprintln(os.Stderr, "initialize COM:", err)
		return exitError
	}
	revoke, err := serveActivator()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitError
	}
	defer revoke()
	select {
	case <-clicked:
	case <-time.After(activationWait):
		return exitOK
	}
	if err := openOuroboros(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitError
	}
	return exitOK
}

// serveActivator registers go-toast's class factory as the running server
// of the activation class. COM must be initialized.
func serveActivator() (revoke func(), err error) {
	const clsctxLocalServer, regclsMultipleUse = 4, 1
	var cookie uint32
	hr, _, _ := procCoRegisterClassObj.Call(uintptr(unsafe.Pointer(wintoast.GUID_ImplNotificationActivationCallback)),
		uintptr(unsafe.Pointer(wintoast.ClassFactory)), clsctxLocalServer, regclsMultipleUse, uintptr(unsafe.Pointer(&cookie)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("register the activation class: %w", windows.Errno(hr))
	}
	return func() { _, _, _ = procCoRevokeClassObject.Call(uintptr(cookie)) }, nil
}

// openOuroboros starts the Ouroboros.exe installed one folder above this
// program, through the shell, which asks for the administrator rights it
// needs. Without it, as after an installation from the command line, there
// is nothing to open.
func openOuroboros() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	app := filepath.Join(filepath.Dir(filepath.Dir(self)), "Ouroboros.exe")
	if _, err := os.Stat(app); err != nil {
		return nil
	}
	// Windows lets the program that a notification activates come to the
	// front; this passes that on to Ouroboros.
	const asfwAny = 0xFFFFFFFF
	_, _, _ = procAllowSetForeground.Call(asfwAny)
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(app)
	if err != nil {
		return err
	}
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(app))
	err = windows.ShellExecute(0, verb, file, nil, dir, windows.SW_SHOWNORMAL)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		// The administrator prompt was declined.
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", app, err)
	}
	return nil
}
