package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/logging"
	"github.com/WildPino/ouroboros/internal/notice"
	"github.com/WildPino/ouroboros/internal/state"
)

// notifierName is the program of the notification task, installed next to
// ouroboros.exe.
const notifierName = "ouroboros-notify.exe"

// findNotifier returns ouroboros-notify.exe next to exe, if it is there.
func findNotifier(exe string) (string, bool) {
	p := filepath.Join(filepath.Dir(exe), notifierName)
	fi, err := os.Stat(p)
	return p, err == nil && fi.Mode().IsRegular()
}

// infoSink is an EventSink that also writes information events, as the
// Event Log does.
type infoSink interface {
	Info(eid uint32, msg string) error
}

// publishNotices writes the alerts of DESIGN.md §3.11 for
// ouroboros-notify.exe. With a configuration it recomputes them from the
// state and the history; without one it keeps them, and only change
// applies. When they change it writes the Event Log event that starts the
// notification task at once. Notifications never stop a command: a
// failure is only reported on console.
func publishNotices(cfg *config.Config, configPath string, openEvents eventOpener, now time.Time, console io.Writer, change func(*notice.File)) {
	dir := filepath.Dir(configPath)
	var alerts []notice.Alert
	if cfg != nil {
		st, err := state.Load(filepath.Join(dir, state.StateFile))
		if err != nil {
			fmt.Fprintf(console, "warning: notifications not updated: %v\n", err)
			return
		}
		history, _, err := state.ReadHistory(filepath.Join(dir, state.HistoryFile))
		if err != nil {
			fmt.Fprintf(console, "warning: notifications not updated: %v\n", err)
			return
		}
		alerts = notice.Compute(cfg, st, history, now)
	}
	changed, err := notice.Update(dir, func(f *notice.File) {
		if cfg != nil {
			f.Written, f.Alerts = now, alerts
		}
		if change != nil {
			change(f)
		}
	})
	if err != nil {
		fmt.Fprintf(console, "warning: notifications not updated: %v\n", err)
		return
	}
	if !changed || cfg == nil || !cfg.Logging.EventLog || openEvents == nil {
		return
	}
	sink, closeSink, err := openEvents()
	if err != nil {
		return
	}
	defer closeSink()
	if s, ok := sink.(infoSink); ok {
		s.Info(logging.EventNotices, "The problems to notify changed.")
	}
}
