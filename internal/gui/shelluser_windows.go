package gui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

// DataPath returns the WebView2 user data folder of the window:
// Ouroboros\WebView2 in the local application data of the account that runs
// the desktop shell. WebView2 never runs elevated: for an elevated window
// the runtime starts the browser through Explorer, as that account, so the
// folder must be one that account can write, also when the window was
// elevated with the credentials of another account (DESIGN.md §12.6).
// Without a shell it falls back to the window's own account.
func DataPath() (string, error) {
	local, err := shellLocalAppData()
	if err != nil {
		local, err = windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
		if err != nil {
			return "", fmt.Errorf("locate the local application data: %w", err)
		}
	}
	return filepath.Join(local, "Ouroboros", "WebView2"), nil
}

// shellLocalAppData returns the local application data folder of the
// account that runs the desktop shell.
func shellLocalAppData() (string, error) {
	token, err := shellToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	return token.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
}

// shellToken opens the access token of the desktop shell's process, with
// the rights SHGetKnownFolderPath needs.
func shellToken() (windows.Token, error) {
	shell := windows.GetShellWindow()
	if shell == 0 {
		return 0, errors.New("no desktop shell")
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(shell, &pid); err != nil {
		return 0, err
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(p)
	var token windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE|windows.TOKEN_DUPLICATE, &token); err != nil {
		return 0, err
	}
	return token, nil
}

// SuggestedFolders returns Documents, Desktop and Pictures of the user of
// the desktop, those that exist, and that user's profile folder. When an
// administrator approved the prompt for a standard user, the window runs as
// the administrator, but the folders to suggest are the standard user's
// (docs/DESIGN.md §12.8, question 5). Without a shell they are the window's
// own account's, and OwnAccount says so.
func SuggestedFolders() (Suggested, error) {
	token, err := shellToken()
	own := err != nil
	if own {
		// The zero token is the window's own account.
		token = 0
	} else {
		defer token.Close()
	}
	profile, err := token.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return Suggested{}, fmt.Errorf("locate the user's profile: %w", err)
	}
	s := Suggested{Profile: profile, OwnAccount: own}
	for _, k := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{
		{"Documents", windows.FOLDERID_Documents},
		{"Desktop", windows.FOLDERID_Desktop},
		{"Pictures", windows.FOLDERID_Pictures},
	} {
		path, err := token.KnownFolderPath(k.id, windows.KF_FLAG_DEFAULT)
		if err != nil {
			continue
		}
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			s.Folders = append(s.Folders, Folder{Name: k.name, Path: path})
		}
	}
	return s, nil
}

// RestoreTarget returns a folder named after the day on the desktop of the
// signed-in user, such as "Restored 2026-11-25", that does not exist yet.
func RestoreTarget(now time.Time) (string, error) {
	token, err := shellToken()
	if err != nil {
		token = 0
	} else {
		defer token.Close()
	}
	desktop, err := token.KnownFolderPath(windows.FOLDERID_Desktop, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", fmt.Errorf("locate the desktop: %w", err)
	}
	return newFolderName(desktop, "Restored "+now.Format("2006-01-02"))
}

// newFolderName returns dir\name, or dir\name (2) and so on, whichever does
// not exist yet.
func newFolderName(dir, name string) (string, error) {
	for i := 1; i <= 100; i++ {
		p := filepath.Join(dir, name)
		if i > 1 {
			p = filepath.Join(dir, fmt.Sprintf("%s (%d)", name, i))
		}
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s already has 100 folders named %s", dir, name)
}
