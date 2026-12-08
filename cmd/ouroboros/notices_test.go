package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/logging"
	"github.com/WildPino/ouroboros/internal/notice"
	"github.com/WildPino/ouroboros/internal/platform/windows"
	"github.com/WildPino/ouroboros/internal/scheduler"
	"github.com/WildPino/ouroboros/internal/state"
)

func readNotices(t *testing.T, cfgPath string) notice.File {
	t.Helper()
	f, err := notice.Read(notice.Path(filepath.Dir(cfgPath)))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestInstallNotifyTask(t *testing.T) {
	ctx := context.Background()
	c := newInstallCase(t)
	nexe := filepath.Join(c.progDir, notifierName)
	c.deps.findNotifier = func(exe string) (string, bool) {
		if exe != c.exe {
			t.Errorf("notifier looked up next to %s", exe)
		}
		return nexe, true
	}
	if err := runInstall(ctx, c.opts, c.deps); err != nil {
		t.Fatalf("%v\n%s", err, c.errOut)
	}
	def, ok := c.tasks.created[windows.NotifyTaskName]
	if !ok {
		t.Fatal("notification task not installed")
	}
	x := decodeUTF16(t, def)
	for _, want := range []string{nexe, `--config &#34;` + c.cfgPath + `&#34;`, "EventID=100", "S-1-5-32-545"} {
		if !strings.Contains(x, want) {
			t.Errorf("task lacks %q:\n%s", want, x)
		}
	}
	if !strings.Contains(c.out.String(), windows.NotifyTaskName) {
		t.Errorf("output %q", c.out)
	}
	// The notifier has a file to read before the first run.
	if f := readNotices(t, c.cfgPath); f.Written.IsZero() {
		t.Errorf("notices %+v", f)
	}

	if err := runUninstall(ctx, c.opts, c.deps); err != nil {
		t.Fatal(err)
	}
	if len(c.tasks.created) != 0 {
		t.Errorf("tasks left: %v", c.tasks.deleted)
	}
}

func TestInstallNotifyTaskWritablePath(t *testing.T) {
	c := newInstallCase(t)
	nexe := filepath.Join(c.progDir, notifierName)
	c.deps.findNotifier = func(string) (string, bool) { return nexe, true }
	c.deps.untrustedWriters = func(p string) ([]string, error) {
		if p == nexe {
			return []string{`BUILTIN\Users`}, nil
		}
		return nil, nil
	}
	err := runInstall(context.Background(), c.opts, c.deps)
	if exitCode(err) != exitWarnings || !strings.Contains(c.errOut.String(), "every signed-in user") {
		t.Fatalf("err %v stderr %q", err, c.errOut)
	}
}

func TestInstallWithoutNotifier(t *testing.T) {
	ctx := context.Background()
	c := newInstallCase(t)
	// A task left by an installation that had the notifier.
	if err := c.tasks.Create(ctx, windows.NotifyTaskName, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := runInstall(ctx, c.opts, c.deps); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.tasks.created[windows.NotifyTaskName]; ok {
		t.Error("task for a missing notifier kept")
	}
	if !strings.Contains(c.out.String(), "No Windows notifications") {
		t.Errorf("output %q", c.out)
	}
}

func TestPauseNotices(t *testing.T) {
	ctx := context.Background()
	c := newInstallCase(t)
	if err := runInstall(ctx, c.opts, c.deps); err != nil {
		t.Fatal(err)
	}
	at := c.deps.now()
	if err := runPause(ctx, c.opts, c.deps, true); err != nil {
		t.Fatal(err)
	}
	if f := readNotices(t, c.cfgPath); !f.PausedSince.Equal(at) {
		t.Fatalf("paused since %v", f.PausedSince)
	}
	// Pausing again keeps the first time: the pause has lasted since then.
	c.deps.now = func() time.Time { return at.Add(time.Hour) }
	if err := runPause(ctx, c.opts, c.deps, true); err != nil {
		t.Fatal(err)
	}
	if f := readNotices(t, c.cfgPath); !f.PausedSince.Equal(at) {
		t.Fatalf("second pause: paused since %v", f.PausedSince)
	}
	if err := runPause(ctx, c.opts, c.deps, false); err != nil {
		t.Fatal(err)
	}
	if f := readNotices(t, c.cfgPath); !f.PausedSince.IsZero() {
		t.Fatalf("after resume: paused since %v", f.PausedSince)
	}
}

type infoEvents struct{ info []uint32 }

func (e *infoEvents) Warning(uint32, string) error { return nil }
func (e *infoEvents) Error(uint32, string) error   { return nil }
func (e *infoEvents) Info(eid uint32, _ string) error {
	e.info = append(e.info, eid)
	return nil
}

func TestRunPublishesNotices(t *testing.T) {
	c := newRepoCase(t)
	// The last backup was three days ago, and now the repository cannot
	// be opened, as with an unplugged backup drive.
	last := time.Now().Add(-72 * time.Hour)
	st := state.State{Jobs: map[string]state.JobState{"docs": {LastAttempt: last, LastSuccess: last}}}
	if err := state.Save(filepath.Join(c.dir, state.StateFile), st); err != nil {
		t.Fatal(err)
	}
	c.deps.checkRestic = func(context.Context, *config.Config) error { return errors.New("repository not found") }
	events := &infoEvents{}
	c.deps.openEvents = func() (logging.EventSink, func() error, error) { return events, func() error { return nil }, nil }

	for range 2 {
		if err := runRun(context.Background(), c.opts, scheduler.Options{}, c.deps); err == nil {
			t.Fatal("run succeeded")
		}
	}
	f := readNotices(t, c.opts.configPath)
	if len(f.Alerts) != 1 || f.Alerts[0].ID() != "stale:docs" {
		t.Fatalf("alerts %+v", f.Alerts)
	}
	// Once: the second run found the same alerts.
	if len(events.info) != 1 || events.info[0] != logging.EventNotices {
		t.Errorf("events %v", events.info)
	}
}

func TestReleaseHoldPublishesNotices(t *testing.T) {
	c, h := holdCase(t)
	if _, err := notice.Update(c.dir, func(f *notice.File) {
		f.Alerts = []notice.Alert{{Kind: notice.KindHold, Job: h.Job, Since: h.Since}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := runReleaseHold(context.Background(), c.opts, c.deps, false); err != nil {
		t.Fatal(err)
	}
	for _, a := range readNotices(t, c.opts.configPath).Alerts {
		if a.Kind == notice.KindHold {
			t.Fatalf("hold still notified: %+v", a)
		}
	}
}
