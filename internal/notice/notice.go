// Package notice decides which problems are worth a Windows notification
// (DESIGN.md §3.11). The scheduled run, as SYSTEM, writes them to a file
// that every local user can read; ouroboros-notify.exe, in the session of
// the signed-in user, reads it and shows the notifications.
//
// The file carries job names and times only: no paths and no error text,
// which may name the user's folders.
package notice

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/state"
)

// DirName is the folder, inside the configuration directory, that holds
// FileName. Unlike the configuration directory, local users can read it.
const (
	DirName  = "notices"
	FileName = "alerts.json"
)

// ShownFile records, per user, when the notifier last showed each alert.
// It is in the Ouroboros folder of the user's local application data.
const ShownFile = "notified.json"

// AppID identifies Ouroboros to the Windows notification platform. The
// Start menu shortcut carries it, which lets a click on a notification
// open the program.
const AppID = "SirProjects.Ouroboros"

// ActivatorCLSID is the COM class through which Windows reports a click on
// a notification. Setup registers ouroboros-notify.exe as its local server
// and puts the class on the Start menu shortcut; Windows then starts the
// notifier with -Embedding, and it opens Ouroboros.
const ActivatorCLSID = "{4FDF17BB-E3F0-4586-AF93-11D9FFDB84B3}"

// Kind is the kind of an alert.
type Kind string

const (
	// KindHold: automatic deletion is stopped after an unusual backup.
	KindHold Kind = "hold"
	// KindFailing: a job's backups have failed for more than FailingAfter.
	KindFailing Kind = "failing"
	// KindStale: a job has no successful backup for StaleAfter, without
	// failing: the runs could not even try, as when the backup drive is
	// unplugged.
	KindStale Kind = "stale"
	// KindCheckFailed: the last repository check found problems.
	KindCheckFailed Kind = "check_failed"

	// The notifier adds these two itself.

	// KindPaused: automatic backups are paused for more than PausedAfter.
	KindPaused Kind = "paused"
	// KindSilent: no run has written the file for SilentAfter.
	KindSilent Kind = "silent"
)

// Thresholds. A problem must last before it is worth interrupting the
// user: a backup that fails once is retried after retry_after.
const (
	FailingAfter = 24 * time.Hour
	StaleMin     = 24 * time.Hour // at least, otherwise 3 intervals
	PausedAfter  = 7 * 24 * time.Hour
	SilentAfter  = 2 * 24 * time.Hour
	// SilentUptime: right after a start, the file is old because the
	// computer was off, and the scheduled run has not caught up yet.
	SilentUptime = time.Hour
	// Repeat is how often an alert still in force is shown again.
	Repeat = 20 * time.Hour
)

// Alert is one problem.
type Alert struct {
	Kind Kind   `json:"kind"`
	Job  string `json:"job,omitempty"`
	// Since is when the problem started: the hold, the last success, or
	// the first attempt of a job that never succeeded (zero then means no
	// success ever).
	Since time.Time `json:"since,omitzero"`
	// Never marks a failing or stale job that has never succeeded.
	Never bool `json:"never,omitempty"`
}

// ID identifies an alert across runs, to show it once per Repeat. A new
// hold is a new problem; a job that keeps failing is the same one.
func (a Alert) ID() string {
	if a.Kind == KindHold {
		return fmt.Sprintf("%s:%s:%d", a.Kind, a.Job, a.Since.Unix())
	}
	return string(a.Kind) + ":" + a.Job
}

// File is the content of FileName.
type File struct {
	// Written is when a run last computed Alerts.
	Written time.Time `json:"written"`
	// PausedSince is set by "ouroboros pause" and cleared by "resume".
	PausedSince time.Time `json:"paused_since,omitzero"`
	Alerts      []Alert   `json:"alerts"`
}

// Compute returns the alerts of a configuration, its state and its history.
func Compute(cfg *config.Config, st state.State, history []state.Record, now time.Time) []Alert {
	out := []Alert{}
	if h := st.Hold; h != nil {
		out = append(out, Alert{Kind: KindHold, Job: h.Job, Since: h.Since})
	}
	for _, j := range cfg.Jobs {
		js := st.Jobs[j.Name]
		since, never := js.LastSuccess, js.LastSuccess.IsZero()
		if never {
			since = firstAttempt(history, j.Name)
			if since.IsZero() {
				continue // never tried yet
			}
		}
		age := now.Sub(since)
		switch {
		case js.Failed() && age > FailingAfter:
			out = append(out, Alert{Kind: KindFailing, Job: j.Name, Since: since, Never: never})
		case age > max(3*j.Interval.Std(), StaleMin):
			out = append(out, Alert{Kind: KindStale, Job: j.Name, Since: since, Never: never})
		}
	}
	if !st.CheckFailed.IsZero() {
		out = append(out, Alert{Kind: KindCheckFailed, Since: st.CheckFailed})
	}
	return out
}

func firstAttempt(history []state.Record, job string) time.Time {
	for _, r := range history {
		if r.Kind == state.KindBackup && r.Job == job {
			return r.Time
		}
	}
	return time.Time{}
}

// Path returns the path of FileName for the configuration directory dir.
func Path(configDir string) string {
	return filepath.Join(configDir, DirName, FileName)
}

// Read reads the file at path; a missing file is os.ErrNotExist.
func Read(path string) (File, error) {
	var f File
	data, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return f, nil
}

// Update reads the file of configDir, lets fn change it and writes it
// back, creating the folder readable by local users. A missing or
// damaged file starts empty. changed reports whether the set of alerts
// or the pause changed, which is when the notifier should look at once.
func Update(configDir string, fn func(*File)) (changed bool, err error) {
	path := Path(configDir)
	old, err := Read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		old = File{}
	}
	f := old
	f.Alerts = slices.Clone(old.Alerts)
	fn(&f)
	if f.Alerts == nil {
		f.Alerts = []Alert{}
	}
	if err := ensureDir(filepath.Dir(path)); err != nil {
		return false, err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return false, err
	}
	if err := writeAtomic(path, append(data, '\n')); err != nil {
		return false, err
	}
	return !sameIDs(old.Alerts, f.Alerts) || !old.PausedSince.Equal(f.PausedSince), nil
}

func sameIDs(a, b []Alert) bool {
	ids := func(as []Alert) []string {
		out := make([]string, len(as))
		for i, x := range as {
			out[i] = x.ID()
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(ids(a), ids(b))
}

// writeAtomic writes data to a temporary file next to path and renames it,
// so the notifier never reads half a file. The temporary file inherits the
// folder's permissions.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), FileName+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Current returns the alerts the notifier should consider now: those of
// the file, without the job ones while backups are paused (expected
// then), plus a paused or silent alert. uptime is how long the computer
// has been on.
func Current(f File, now time.Time, uptime time.Duration) []Alert {
	var out []Alert
	paused := !f.PausedSince.IsZero()
	for _, a := range f.Alerts {
		if paused && (a.Kind == KindFailing || a.Kind == KindStale) {
			continue
		}
		out = append(out, a)
	}
	switch {
	case paused:
		if now.Sub(f.PausedSince) > PausedAfter {
			out = append(out, Alert{Kind: KindPaused, Since: f.PausedSince})
		}
	case now.Sub(f.Written) > SilentAfter && uptime > SilentUptime:
		out = append(out, Alert{Kind: KindSilent, Since: f.Written})
	}
	return out
}

// Due returns the alerts to show now, given when each was last shown, and
// the record to keep: the time of every current alert that was shown, so
// that alerts no longer in force are forgotten and show again if they
// come back.
func Due(alerts []Alert, shown map[string]time.Time, now time.Time) (due []Alert, keep map[string]time.Time) {
	keep = map[string]time.Time{}
	for _, a := range alerts {
		id := a.ID()
		last, ok := shown[id]
		if ok && now.Sub(last) < Repeat && !last.After(now) {
			keep[id] = last
			continue
		}
		due = append(due, a)
		keep[id] = now
	}
	return due, keep
}
