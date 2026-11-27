package gui

import (
	"context"
	"encoding/json"
)

// Values of AppInfo.Update.
const (
	// UpdateAvailable means this program is newer than the installed one
	// and is not the installed file: the window offers to install it.
	UpdateAvailable = "available"
)

// ChangeResult is the result of app.update and app.uninstall.
type ChangeResult struct {
	// RestartNeeded means some files go at the next restart.
	RestartNeeded bool `json:"restartNeeded"`
	// Notes are things the user should know; none of them is an error.
	Notes []string `json:"notes"`
}

// AppDeps is what app.update and app.uninstall work with.
type AppDeps struct {
	// Update installs this program over the installed one.
	Update func(ctx context.Context) (ChangeResult, error)
	// Uninstall removes the program and, with removeData, the
	// configuration, the stored password, the state and the logs.
	Uninstall func(ctx context.Context, removeData bool) (ChangeResult, error)
	// Confirm asks a question in a native dialog of the elevated window and
	// reports whether the user agreed. Programs without elevation can reach
	// the bridge through the browser but cannot answer this dialog
	// (docs/DESIGN.md §12.3).
	Confirm func(ctx context.Context, text string) bool
}

func (b *Bridge) appUpdate(ctx context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	info, err := b.deps.Info()
	if err != nil {
		return nil, err
	}
	if info.Update != UpdateAvailable {
		return nil, &Error{Code: CodeFailed, Message: "There is no update to install."}
	}
	res, err := b.deps.App.Update(ctx)
	if err != nil {
		return nil, err
	}
	if res.Notes == nil {
		res.Notes = []string{}
	}
	return res, nil
}

func (b *Bridge) appUninstall(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		RemoveConfig *bool `json:"removeConfig"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if a.RemoveConfig == nil {
		return nil, invalid("removeConfig is required")
	}
	q := "Remove Ouroboros from this computer?\n\nAutomatic backups stop. The backups themselves are kept."
	if *a.RemoveConfig {
		q += "\n\nThe settings and the saved password are removed too: the backups can then be read only " +
			"with the password you wrote down."
	}
	if b.deps.App.Confirm == nil || !b.deps.App.Confirm(ctx, q) {
		return nil, &Error{Code: CodeCancelled, Message: "Ouroboros was not removed."}
	}
	res, err := b.deps.App.Uninstall(ctx, *a.RemoveConfig)
	if err != nil {
		return nil, err
	}
	if res.Notes == nil {
		res.Notes = []string{}
	}
	return res, nil
}
