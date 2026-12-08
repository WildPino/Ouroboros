package scheduler

import (
	"errors"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/backend"
	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/space"
	"github.com/WildPino/ouroboros/internal/state"
)

// regularHistory runs docs alone three times, 6 hours apart: a first
// backup of 1 GB, then two regular ones of 10 MB.
func regularHistory(t *testing.T) *fixture {
	f := newFixture(t)
	f.runner.Config.Jobs = f.runner.Config.Jobs[:1]
	f.w.added = 1024 * MB
	for i := range 3 {
		if i > 0 {
			f.w.added = 10 * MB
			f.w.clock.now = f.w.clock.now.Add(6 * time.Hour)
		}
		f.quiet()
		if res := f.run(Options{}); res.Failed() || res.Hold != nil {
			t.Fatalf("run %d: %+v", i, res)
		}
	}
	return f
}

func (f *fixture) next() {
	f.w.clock.now = f.w.clock.now.Add(6 * time.Hour)
	f.quiet()
}

func TestRunFirstBackupIsNeverUnusual(t *testing.T) {
	f := regularHistory(t)
	// The 1 GB first backup is left out: the prediction is 10 MB × 1.5.
	f.next()
	f.run(Options{})
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "reclaim 0")
	if recs := f.history(); recs[0].Unusual || recs[0].Sources == "" {
		t.Fatalf("first record %+v", recs[0])
	}
}

func TestRunUnusualBackupStartsHold(t *testing.T) {
	f := regularHistory(t)
	f.next()
	f.w.added = 500 * MB // above 10 × 10 MB and 50 MB
	res := f.run(Options{})
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "reclaim 0")
	h := res.Hold
	if h == nil || h.Job != "docs" || h.SnapshotID != "snap-docs" || h.AddedBytes != 500*MB || h.TypicalBytes != 10*MB || !h.Since.Equal(f.w.clock.now) {
		t.Fatalf("hold %+v", h)
	}
	// The backup itself succeeded.
	if res.Failed() || res.Jobs[0].Err != nil || res.Jobs[0].Hold == nil || f.state().Jobs["docs"].Failed() {
		t.Fatalf("result %+v", res)
	}
	if st := f.state(); st.Hold == nil || *st.Hold != *h {
		t.Fatalf("state hold %+v", st.Hold)
	}
	recs := f.history()
	if last := recs[len(recs)-1]; !last.OK || !last.Unusual {
		t.Fatalf("record %+v", last)
	}
	if !f.w.hold {
		t.Fatal("space manager not put on hold")
	}

	// The next run starts on hold, and the unusual backup does not count
	// for the prediction.
	f.w.hold = false
	f.next()
	f.w.added = 10 * MB
	res = f.run(Options{})
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "reclaim 0")
	if !f.w.hold || res.Hold == nil || res.Jobs[0].Hold != nil {
		t.Fatalf("hold %v, result %+v", f.w.hold, res)
	}

	// A second unusual backup keeps the first hold, which dates the damage.
	f.next()
	f.w.added = 800 * MB
	res = f.run(Options{})
	if res.Jobs[0].Hold == nil || res.Hold.AddedBytes != 500*MB || f.state().Hold.AddedBytes != 500*MB {
		t.Fatalf("result %+v, hold %+v", res, res.Hold)
	}
}

func TestRunBelowSurgeMinIsNotUnusual(t *testing.T) {
	f := regularHistory(t)
	f.next()
	f.w.added = 40 * MB // 4 × usual, and below 50 MB
	if res := f.run(Options{}); res.Hold != nil {
		t.Fatalf("hold %+v", res.Hold)
	}
	f.next()
	f.w.targets.SurgeFactor = 0 // off
	f.w.added = 5000 * MB
	if res := f.run(Options{}); res.Hold != nil {
		t.Fatalf("hold with the check off: %+v", res.Hold)
	}
}

func TestRunSourcesChangeIsNotUnusual(t *testing.T) {
	f := regularHistory(t)
	f.next()
	f.runner.Config.Jobs[0].Paths = append(f.runner.Config.Jobs[0].Paths, `D:\more`)
	f.w.added = 900 * MB
	res := f.run(Options{})
	// Predicted from the regular runs, not from the files.
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "reclaim 0")
	if res.Hold != nil {
		t.Fatalf("hold %+v", res.Hold)
	}
	// The run after it is regular again, and the 900 MB stay out.
	f.next()
	f.w.added = 10 * MB
	f.run(Options{})
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "reclaim 0")
}

func TestSourcesFingerprint(t *testing.T) {
	a := config.Job{Paths: []string{`C:\A`, `D:\b`}, Exclude: []string{"*.tmp"}}
	b := config.Job{Paths: []string{` d:\B`, `c:\a`}, Exclude: []string{"*.TMP"}}
	if SourcesFingerprint(a) != SourcesFingerprint(b) {
		t.Fatal("order, case and spaces should not matter")
	}
	for _, c := range []config.Job{
		{Paths: a.Paths},
		{Paths: a.Paths, Exclude: a.Exclude, ExcludeFile: `C:\x.txt`},
		{Paths: []string{`C:\A`}, Exclude: []string{`D:\b`, "*.tmp"}},
	} {
		if SourcesFingerprint(c) == SourcesFingerprint(a) {
			t.Errorf("%+v matches %+v", c, a)
		}
	}
}

func TestRunFullDiskUnusualIsNotRetried(t *testing.T) {
	f := regularHistory(t)
	f.next()
	f.w.free.Store(2000 * MB)
	f.w.diskFull = true
	f.w.backups = []func() (backend.BackupResult, error){
		func() (backend.BackupResult, error) {
			f.w.free.Store(100 * MB)
			return backend.BackupResult{}, errors.New("write: not enough space")
		},
	}
	res := f.run(Options{})
	// The partial data is pruned with nothing forgotten (the hold is on
	// before the recovery), and the backup is not retried.
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "diskfull", "recover 15", "reclaim 0")
	j := res.Jobs[0]
	if !errors.Is(j.Err, ErrUnusualGrowth) || res.Failed() || res.Hold == nil || res.Hold.SnapshotID != "" || res.Hold.AddedBytes != 1900*MB {
		t.Fatalf("result %+v, hold %+v", res, res.Hold)
	}
	if !f.w.hold {
		t.Fatal("not on hold during the recovery")
	}
	recs := f.history()
	if last := recs[len(recs)-1]; last.Kind != state.KindBackup || last.OK || !last.Unusual {
		t.Fatalf("record %+v", last)
	}
}

func TestRunFullDiskUsualIsRecovered(t *testing.T) {
	f := regularHistory(t)
	f.next()
	f.w.free.Store(200 * MB)
	f.w.diskFull = true
	f.w.backups = []func() (backend.BackupResult, error){
		func() (backend.BackupResult, error) {
			f.w.free.Store(180 * MB) // 20 MB written: not unusual
			return backend.BackupResult{}, errors.New("write: not enough space")
		},
	}
	res := f.run(Options{})
	f.wantCalls("fits 15", "reclaim 15", "backup docs", "diskfull", "recover 15", "backup docs", "reclaim 0")
	if res.Failed() || res.Hold != nil {
		t.Fatalf("result %+v", res)
	}
}

func TestRunOnHoldSkipsWithoutFailing(t *testing.T) {
	f := regularHistory(t)
	st := f.state()
	st.Hold = &state.Hold{Job: "docs", Since: f.w.clock.now, AddedBytes: 1}
	if err := state.Save(f.runner.StatePath, st); err != nil {
		t.Fatal(err)
	}
	f.next()
	f.w.reclaimErr[15*MB] = &space.OnHoldError{Missing: MB}
	res := f.run(Options{})
	f.wantCalls("fits 15", "reclaim 15")
	if !errors.Is(res.Jobs[0].Err, space.ErrOnHold) || res.Failed() || res.CannotReclaim() || res.Hold == nil {
		t.Fatalf("result %+v", res)
	}
	// The reclaim did what the hold allows: not recorded as a failure.
	for _, r := range f.history() {
		if r.Kind == state.KindReclaim && !r.OK {
			t.Fatalf("reclaim recorded as failed: %+v", r)
		}
	}

	// Below min_free after a backup during the hold is not a warning.
	f.next()
	delete(f.w.reclaimErr, 15*MB)
	f.w.reclaimErr[0] = &space.OnHoldError{Missing: MB}
	res = f.run(Options{})
	if res.HasWarnings() || res.Failed() || res.Jobs[0].Err != nil {
		t.Fatalf("result %+v", res)
	}
}

func TestPredictNext(t *testing.T) {
	job := config.Job{Name: "docs", Paths: []string{`C:\docs`}}
	if _, ok := PredictNext(nil, job, 1.5); ok {
		t.Fatal("first backup predicted from history")
	}
	recs := []state.Record{
		{Kind: state.KindBackup, Job: "docs", OK: true, BytesAddedPacked: 1000},
	}
	if g, ok := PredictNext(recs, job, 1.5); !ok || g != 0 {
		t.Fatalf("after the first backup: %d %v", g, ok)
	}
	recs = append(recs, state.Record{Kind: state.KindBackup, Job: "docs", OK: true, BytesAddedPacked: 20})
	if g, ok := PredictNext(recs, job, 1.5); !ok || g != 30 {
		t.Fatalf("regular: %d %v", g, ok)
	}
}
