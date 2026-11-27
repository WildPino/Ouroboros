package gui

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Drives lists the local fixed and removable drives that are ready, for
// the backup folder of the first setup. Network, optical and RAM drives
// are left out, and so are drives without a medium.
func Drives() ([]Drive, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	system := strings.ToUpper(filepath.VolumeName(windowsDir()))
	var drives []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(letter + `\`)
		kind := windows.GetDriveType(root)
		if kind != windows.DRIVE_FIXED && kind != windows.DRIVE_REMOVABLE {
			continue
		}
		var free, total uint64
		if err := windows.GetDiskFreeSpaceEx(root, &free, &total, nil); err != nil {
			continue
		}
		label := make([]uint16, windows.MAX_PATH+1)
		if err := windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0); err != nil {
			label[0] = 0
		}
		drives = append(drives, Drive{
			Letter:    letter,
			Label:     windows.UTF16ToString(label),
			Size:      total,
			Free:      free,
			System:    letter == system,
			Removable: kind == windows.DRIVE_REMOVABLE,
		})
	}
	return drives, nil
}

func windowsDir() string {
	dir, err := windows.GetWindowsDirectory()
	if err != nil {
		return `C:\Windows`
	}
	return dir
}
