package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/lock"
	"github.com/WildPino/ouroboros/internal/scheduler"
	"github.com/WildPino/ouroboros/internal/state"
)

func holdCase(t *testing.T) (*repoCase, *state.Hold) {
	c := newRepoCase(t)
	h := &state.Hold{Job: "docs", Since: time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC), SnapshotID: "aaaa2222cccc",
		AddedBytes: 800 << 30, TypicalBytes: 2 << 30}
	st := state.State{Jobs: map[string]state.JobState{}, Hold: h}
	if err := state.Save(filepath.Join(c.dir, state.StateFile), st); err != nil {
		t.Fatal(err)
	}
	return c, h
}

func (c *repoCase) hold(t *testing.T) *state.Hold {
	st, err := state.Load(filepath.Join(c.dir, state.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	return st.Hold
}

func TestReleaseHold(t *testing.T) {
	c, _ := holdCase(t)
	if err := runReleaseHold(context.Background(), c.opts, c.deps, false); err != nil {
		t.Fatal(err)
	}
	if c.hold(t) != nil || c.locked != 1 || !strings.Contains(c.out.String(), "Deletion hold released") {
		t.Fatalf("hold %+v locked %d out %q", c.hold(t), c.locked, c.out)
	}
	// Nothing to release: not an error.
	c.out.Reset()
	if err := runReleaseHold(context.Background(), c.opts, c.deps, false); err != nil || !strings.Contains(c.out.String(), "No deletion hold") {
		t.Fatalf("%v %q", err, c.out)
	}
	// Releasing never touches the repository.
	if len(c.repo.calls) != 0 {
		t.Fatalf("repository calls %v", c.repo.calls)
	}
}

func TestReleaseHoldRefusals(t *testing.T) {
	c, h := holdCase(t)
	c.lockErr = lock.ErrLocked
	if err := runReleaseHold(context.Background(), c.opts, c.deps, false); !errors.Is(err, errRunInProgress) {
		t.Fatalf("during a run: %v", err)
	}
	c.lockErr = nil
	c.deps.isElevated = func() (bool, error) { return false, nil }
	if err := runReleaseHold(context.Background(), c.opts, c.deps, false); !errors.Is(err, errAdminRequired) {
		t.Fatalf("not elevated: %v", err)
	}
	if got := c.hold(t); got == nil || *got != *h {
		t.Fatalf("hold changed: %+v", got)
	}
}

func TestReleaseHoldDryRun(t *testing.T) {
	c, h := holdCase(t)
	if err := runReleaseHold(context.Background(), c.opts, c.deps, true); err != nil {
		t.Fatal(err)
	}
	out := c.out.String()
	for _, want := range []string{"Deletion hold since", "docs added 800.0 GB, usually about 2.0 GB", "aaaa2222", "a reclaim now would do this"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := c.hold(t); got == nil || *got != *h || c.locked != 0 {
		t.Fatalf("dry run changed the hold %+v or locked %d", got, c.locked)
	}

	c.out.Reset()
	c.opts.out = &jsonLines{w: c.out, command: "release-hold"}
	if err := runReleaseHold(context.Background(), c.opts, c.deps, true); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Result releaseHoldOut `json:"data"`
	}
	if err := json.Unmarshal([]byte(lastLine(c.out.String())), &res); err != nil {
		t.Fatalf("%v: %s", err, c.out)
	}
	if r := res.Result; r.Released || r.Hold == nil || r.Hold.AddedBytes != 800<<30 || r.MissingBytes == nil {
		t.Fatalf("result %+v", r)
	}
}

func TestStatusShowsHold(t *testing.T) {
	c, d, now := newStatusCase(t)
	h := &state.Hold{Job: "docs", Since: now.Add(-time.Hour), AddedBytes: 900 << 30, TypicalBytes: 1 << 30}
	if err := state.Save(filepath.Join(c.dir, state.StateFile), state.State{Jobs: map[string]state.JobState{}, Hold: h}); err != nil {
		t.Fatal(err)
	}
	state.Append(filepath.Join(c.dir, state.HistoryFile), state.Record{Time: now.Add(-time.Hour), Kind: state.KindBackup, Job: "docs", OK: true, Unusual: true})
	if err := runStatus(context.Background(), c.opts, statusOptions{}, d); err != nil {
		t.Fatal(err)
	}
	if out := c.out.String(); !strings.Contains(out, "Deletion hold since") || !strings.Contains(out, "It filled the backup drive") {
		t.Fatalf("output:\n%s", out)
	}
	c.out.Reset()
	c.opts.out = &jsonLines{w: c.out, command: "status"}
	if err := runStatus(context.Background(), c.opts, statusOptions{}, d); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Result statusOut `json:"data"`
	}
	if err := json.Unmarshal([]byte(lastLine(c.out.String())), &res); err != nil {
		t.Fatalf("%v: %s", err, c.out)
	}
	if r := res.Result; r.Hold == nil || r.Hold.Job != "docs" || len(r.Recent) != 1 || !r.Recent[0].Unusual {
		t.Fatalf("result %+v", r)
	}
}

func TestRunExitCodeOnHold(t *testing.T) {
	hold := &state.Hold{Job: "docs"}
	cannot := scheduler.Result{Jobs: []scheduler.JobResult{{Err: errors.New("boom")}}, Hold: hold}
	if got := runExitCode(cannot); got != exitError {
		t.Errorf("failure with hold: %d", got)
	}
	if got := runExitCode(scheduler.Result{Hold: hold, Warnings: []string{"w"}}); got != exitOnHold {
		t.Errorf("hold: %d", got)
	}
	unusual := scheduler.Result{Jobs: []scheduler.JobResult{{Err: scheduler.ErrUnusualGrowth, Hold: hold}}, Hold: hold}
	if got := runExitCode(unusual); got != exitOnHold || errorCode(unusual.Jobs[0].Err) != "unusual_growth" {
		t.Errorf("unusual: %d %q", got, errorCode(unusual.Jobs[0].Err))
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
