package setup

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// pendingValue lists the renames and deletions Windows does at the next
// restart, as pairs of a source and a destination; an empty destination
// means a deletion. Sources start with \??\.
const pendingValue = "PendingFileRenameOperations"

// cancelPendingDeletes removes, from the deletions Windows does at the next
// restart, those of the files and folders Install writes. Uninstall marks
// them when they are in use; left there, the restart would delete the
// program installed since. It reports the paths it unmarked.
func (in *Installer) cancelPendingDeletes() ([]string, error) {
	ours := map[string]bool{}
	for _, p := range append([]string{in.ProgramDir, in.binDir(), filepath.Join(in.ProgramDir, "restic")}, installedPaths(in.Target)...) {
		ours[strings.ToLower(filepath.Clean(p))] = true
	}
	k, err := registry.OpenKey(in.Registry, in.SessionManagerKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open the pending restart operations: %w", err)
	}
	defer k.Close()
	ops, _, err := k.GetStringsValue(pendingValue)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the pending restart operations: %w", err)
	}
	// An odd count is not a list of pairs: leave it to Windows.
	if len(ops)%2 != 0 {
		return nil, nil
	}
	var kept, cancelled []string
	for i := 0; i < len(ops); i += 2 {
		src, dst := ops[i], ops[i+1]
		p := pendingPath(src)
		if dst == "" && ours[strings.ToLower(filepath.Clean(p))] {
			cancelled = append(cancelled, p)
			continue
		}
		kept = append(kept, src, dst)
	}
	if len(cancelled) == 0 {
		return nil, nil
	}
	if len(kept) == 0 {
		err = k.DeleteValue(pendingValue)
	} else {
		err = k.SetStringsValue(pendingValue, kept)
	}
	if err != nil {
		return nil, fmt.Errorf("update the pending restart operations: %w", err)
	}
	return cancelled, nil
}

// pendingPath returns the file path of a source in pendingValue. Windows 11
// writes the sources of MoveFileEx with an undocumented "*1" before \??\,
// which is dropped with any other digits after the asterisk.
func pendingPath(src string) string {
	if strings.HasPrefix(src, "*") {
		src = strings.TrimLeft(src[1:], "0123456789")
	}
	return strings.TrimPrefix(src, `\??\`)
}

func installedPaths(t Target) []string {
	out := make([]string, len(installedFiles))
	for i, f := range installedFiles {
		out[i] = t.path(f)
	}
	return out
}
