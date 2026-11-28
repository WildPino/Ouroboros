package gui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// maxRestorePaths bounds a restore selection; the command line gets one
// argument per path.
const maxRestorePaths = 1000

// RestoreDeps is what the restore calls work with.
type RestoreDeps struct {
	// DefaultTarget returns a folder on the signed-in user's desktop that
	// does not exist yet, for a restore to a new folder.
	DefaultTarget func() (string, error)
	// OpenFolder shows a folder in Explorer, as the signed-in user.
	OpenFolder func(path string)
}

// restoreState is the one restore a window runs at a time.
type restoreState struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	stopped bool
	// ended is closed when the running restore returns.
	ended chan struct{}
	// target is the folder of the last restore to a new folder, which
	// restore.openFolder shows.
	target string
}

type restoreArgs struct {
	Snapshot     string   `json:"snapshot"`
	Paths        []string `json:"paths"`
	Target       string   `json:"target"`
	OverOriginal bool     `json:"overOriginal"`
}

func (b *Bridge) restoreRun(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[restoreArgs](raw)
	if err != nil {
		return nil, err
	}
	if !snapshotID.MatchString(a.Snapshot) {
		return nil, invalid("snapshot must be a snapshot id")
	}
	if len(a.Paths) == 0 || len(a.Paths) > maxRestorePaths {
		return nil, invalid("paths must list 1 to %d paths", maxRestorePaths)
	}
	for i, p := range a.Paths {
		if !isWindowsPath(p) || len(p) <= 3 {
			return nil, invalid("paths must be full paths of files or folders")
		}
		if slices.ContainsFunc(a.Paths[:i], func(q string) bool { return folderKey(q) == folderKey(p) }) {
			return nil, invalid("paths lists %s twice", p)
		}
	}

	cmd := []string{"restore", "--json", a.Snapshot}
	target := ""
	switch {
	case a.OverOriginal:
		if a.Target != "" {
			return nil, invalid("target must be empty when restoring over the original files")
		}
		cmd = append(cmd, "--original")
	case a.Target == "":
		if b.deps.Restore.DefaultTarget == nil {
			return nil, &Error{Code: CodeFailed, Message: "Choose a folder to restore to."}
		}
		if target, err = b.deps.Restore.DefaultTarget(); err != nil {
			return nil, err
		}
		cmd = append(cmd, "--target", target)
	default:
		// Only a folder the user chose in this window's picker (§12.3).
		if !isWindowsPath(a.Target) || !b.setup.wasOffered(a.Target) {
			return nil, &Error{Code: CodeValidation, Message: "Choose the folder with \"Change...\".",
				Fields: map[string]string{"target": a.Target + " was not chosen in this window."}}
		}
		// The command line would refuse it too, but naming its option.
		if entries, err := os.ReadDir(a.Target); err == nil && len(entries) > 0 {
			return nil, &Error{Code: CodeValidation, Message: a.Target + " is not empty. Choose an empty folder; the folder picker can make a new one.",
				Fields: map[string]string{"target": "not empty"}}
		}
		target = a.Target
		cmd = append(cmd, "--target", target)
	}
	for _, p := range a.Paths {
		cmd = append(cmd, "--include", p)
	}

	b.restore.mu.Lock()
	if b.restore.cancel != nil {
		b.restore.mu.Unlock()
		return nil, &Error{Code: CodeFailed, Message: "A restore is already running."}
	}
	runCtx, cancel := context.WithCancel(ctx)
	ended := make(chan struct{})
	b.restore.cancel, b.restore.stopped, b.restore.ended = cancel, false, ended
	b.restore.mu.Unlock()
	defer func() {
		b.restore.mu.Lock()
		b.restore.cancel = nil
		b.restore.mu.Unlock()
		cancel()
		close(ended)
	}()

	if a.OverOriginal {
		q := fmt.Sprintf("Put %d chosen files and folders back in their original place?\n\n"+
			"Files there with the same names are replaced by the versions from the backup. This cannot be undone.", len(a.Paths))
		if !b.confirm(runCtx, q) {
			return nil, &Error{Code: CodeCancelled, Message: "Nothing was restored."}
		}
	}

	out, err := b.deps.CLI.Run(runCtx, cmd, nil, func(name string, data json.RawMessage) {
		if name == "restore" && b.deps.Emit != nil {
			b.deps.Emit(Event{Event: "restore", Data: data})
		}
	})
	b.restore.mu.Lock()
	stopped := b.restore.stopped
	// A stopped restore keeps what it restored, which the user may want
	// to look at.
	if (err == nil || stopped) && target != "" {
		b.restore.target = target
	}
	b.restore.mu.Unlock()
	if stopped && (err == nil || errors.Is(err, context.Canceled)) {
		return nil, &Error{Code: CodeCancelled, Message: "The restore was stopped; the files restored so far stay."}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (b *Bridge) restoreCancel(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	b.restore.mu.Lock()
	defer b.restore.mu.Unlock()
	running := b.restore.cancel != nil
	if running {
		b.restore.stopped = true
		b.restore.cancel()
	}
	return struct {
		Stopped bool `json:"stopped"`
	}{running}, nil
}

func (b *Bridge) restoreOpenFolder(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	b.restore.mu.Lock()
	target := b.restore.target
	b.restore.mu.Unlock()
	if target == "" || b.deps.Restore.OpenFolder == nil {
		return nil, &Error{Code: CodeFailed, Message: "There is no restored folder to open."}
	}
	b.deps.Restore.OpenFolder(target)
	return struct {
		Opened bool `json:"opened"`
	}{true}, nil
}

// StopRestore stops a running restore and waits up to timeout for its
// process to end, so that closing the window does not leave it running.
// It reports whether no restore is left running.
func (b *Bridge) StopRestore(timeout time.Duration) bool {
	b.restore.mu.Lock()
	if b.restore.cancel == nil {
		b.restore.mu.Unlock()
		return true
	}
	b.restore.stopped = true
	b.restore.cancel()
	ended := b.restore.ended
	b.restore.mu.Unlock()
	select {
	case <-ended:
		return true
	case <-time.After(timeout):
		return false
	}
}
