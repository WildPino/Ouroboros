package gui

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/WildPino/ouroboros/internal/config"
)

// AppInfo is the result of app.info.
type AppInfo struct {
	Version          string `json:"version"`
	InstalledVersion string `json:"installedVersion"`
	SetupNeeded      bool   `json:"setupNeeded"`
	// Update is UpdateAvailable when this program can replace the
	// installed one, and empty otherwise.
	Update string `json:"update"`
	// Uninstall is true when the window was opened to uninstall, from
	// Windows "Installed apps".
	Uninstall bool `json:"uninstall"`
}

// table lists the calls of the contract (docs/DESIGN.md §12.8, question 7)
// that this version implements. The others come with the screens that use
// them.
func (b *Bridge) table() map[string]handler {
	return map[string]handler{
		"app.info":               b.appInfo,
		"app.update":             b.appUpdate,
		"app.uninstall":          b.appUninstall,
		"setup.drives":           b.setupDrives,
		"setup.suggestedFolders": b.setupSuggested,
		"setup.run":              b.setupRun,
		"dialog.pickFolder":      b.pickFolder,
		"status.get":             b.statusGet,
		"job.backupNow":          b.backupNow,
		"task.pause":             b.pauseResume("pause"),
		"task.resume":            b.pauseResume("resume"),
		"hold.release":           b.holdRelease,
		"snapshots.list":         b.snapshotsList,
		"snapshots.ls":           b.snapshotsLs,
		"config.get":             b.configGet,
		"config.saveJob":         b.configSaveJob,
		"config.removeJob":       b.configRemoveJob,
		"config.saveSettings":    b.configSaveSettings,
		"jobs.removed":           b.jobsRemoved,
		"jobs.deletePreview":     b.jobsDeletePreview,
		"jobs.delete":            b.jobsDelete,
		"restore.run":            b.restoreRun,
		"restore.cancel":         b.restoreCancel,
		"restore.openFolder":     b.restoreOpenFolder,
	}
}

func (b *Bridge) appInfo(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	return b.deps.Info()
}

func (b *Bridge) pickFolder(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Start *string `json:"start"`
	}](raw)
	if err != nil {
		return nil, err
	}
	start := ""
	if a.Start != nil {
		start = *a.Start
		if start != "" && !isWindowsPath(start) {
			return nil, invalid("start must be an absolute folder path")
		}
	}
	path, err := b.deps.PickFolder(ctx, start)
	if err != nil {
		return nil, err
	}
	// The picker belongs to the elevated window, which programs without
	// elevation cannot drive, so what it returns was chosen by the user.
	b.setup.offer(path)
	return struct {
		Path string `json:"path"`
	}{path}, nil
}

func (b *Bridge) statusGet(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		WithSnapshots *bool `json:"withSnapshots"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if a.WithSnapshots == nil {
		return nil, invalid("withSnapshots is required")
	}
	cmd := []string{"status", "--json"}
	if !*a.WithSnapshots {
		cmd = append(cmd, "--no-snapshots")
	}
	return b.deps.CLI.Run(ctx, cmd, nil, nil)
}

// backupNow starts "run" for one job, detached from the window
// (question 8). A run already holding the lock is reported as locked
// without starting another; if one takes the lock in between, the started
// command ends at once and its result arrives as a "backup" event.
func (b *Bridge) backupNow(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Job string `json:"job"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if !config.ValidJobName(a.Job) {
		return nil, invalid("job must be a job name")
	}
	st, err := b.deps.CLI.Run(ctx, []string{"status", "--json", "--no-snapshots"}, nil, nil)
	if err != nil {
		return nil, err
	}
	var s struct {
		Running *bool `json:"running"`
	}
	if err := json.Unmarshal(st, &s); err != nil {
		return nil, err
	}
	if s.Running != nil && *s.Running {
		return nil, &Error{Code: CodeLocked, Message: "A backup is running."}
	}
	job := a.Job
	err = b.deps.CLI.Start([]string{"run", "--json", "--force", "--job", job}, func(data json.RawMessage, err error) {
		b.emitBackup(job, data, err)
	})
	if err != nil {
		return nil, err
	}
	return struct {
		Started bool `json:"started"`
	}{true}, nil
}

func (b *Bridge) pauseResume(command string) handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		if _, err := args[noArgs](raw); err != nil {
			return nil, err
		}
		return b.deps.CLI.Run(ctx, []string{command, "--json"}, nil, nil)
	}
}

// holdRelease allows automatic deletion again after an unusual backup
// (DESIGN.md §3.10), once the user confirmed in a native dialog.
func (b *Bridge) holdRelease(ctx context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	if b.runInProgress(ctx) {
		return nil, &Error{Code: CodeLocked, Message: "A backup is running."}
	}
	q := "Allow Ouroboros to delete old versions again?\n\n" +
		"Continue only if you expected the large change. When room is needed, the oldest versions are deleted, " +
		"including those made before the change."
	if !b.confirm(ctx, q) {
		return nil, &Error{Code: CodeCancelled, Message: "Nothing was changed."}
	}
	out, err := b.deps.CLI.Run(ctx, []string{"release-hold", "--json"}, nil, nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Released bool `json:"released"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	return struct {
		Released bool `json:"released"`
	}{r.Released}, nil
}

func (b *Bridge) snapshotsList(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Job string `json:"job"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if !config.ValidJobName(a.Job) {
		return nil, invalid("job must be a job name")
	}
	return b.deps.CLI.Run(ctx, []string{"snapshots", "--json", "--job", a.Job}, nil, nil)
}

var snapshotID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

func (b *Bridge) snapshotsLs(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Snapshot string  `json:"snapshot"`
		Folder   *string `json:"folder"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if !snapshotID.MatchString(a.Snapshot) {
		return nil, invalid("snapshot must be a snapshot id")
	}
	cmd := []string{"ls", "--json", "--", a.Snapshot}
	if a.Folder != nil && *a.Folder != "" {
		if !isWindowsPath(*a.Folder) {
			return nil, invalid("folder must be an absolute path")
		}
		cmd = append(cmd, *a.Folder)
	}
	return b.deps.CLI.Run(ctx, cmd, nil, nil)
}

// isWindowsPath accepts a local absolute path such as C:\Users, without
// control characters.
func isWindowsPath(p string) bool {
	if len(p) < 3 || len(p) > 32767 || p[1] != ':' || p[2] != '\\' {
		return false
	}
	c := p[0] | 0x20
	if c < 'a' || c > 'z' {
		return false
	}
	return !strings.ContainsFunc(p, unicode.IsControl)
}
