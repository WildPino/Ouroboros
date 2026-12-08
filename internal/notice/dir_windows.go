//go:build windows

package notice

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// dirSDDL lets SYSTEM and Administrators write the folder and local users
// read it. The configuration directory around it stays closed: users
// reach the file through its full path, which needs no right on the
// folders above.
const dirSDDL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FR;;;BU)"

// ensureDir creates dir and, in an elevated process, sets its permissions.
// Without elevation the process cannot write the real configuration
// directory anyway, and a test would lock itself out of its own folder.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil
	}
	sd, err := windows.SecurityDescriptorFromString(dirSDDL)
	if err != nil {
		return fmt.Errorf("security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("security descriptor: %w", err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("set the permissions of %s: %w", dir, err)
	}
	return nil
}
