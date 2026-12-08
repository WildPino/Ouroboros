package state

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", StateFile)
	st, err := Load(path)
	if err != nil || st.Jobs == nil || len(st.Jobs) != 0 {
		t.Fatalf("missing file: %+v, %v", st, err)
	}
	st.Jobs["docs"] = JobState{LastAttempt: t0, LastSuccess: t0, LastError: ""}
	st.Jobs["photos"] = JobState{LastAttempt: t0.Add(time.Hour), LastSuccess: t0, LastError: "disk full"}
	st.LastPrune = t0
	for range 3 { // repeated saves replace the file
		if err := Save(path, st); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Jobs["docs"].LastSuccess.Equal(t0) || got.Jobs["photos"].LastError != "disk full" || !got.LastPrune.Equal(t0) {
		t.Fatalf("got %+v", got)
	}
	if !got.Jobs["photos"].Failed() || got.Jobs["docs"].Failed() {
		t.Fatal("Failed() wrong")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temporary files left: %v", entries)
	}
}

func TestStateCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), StateFile)
	os.WriteFile(path, []byte("{not json"), 0o644)
	st, err := Load(path)
	if err == nil {
		t.Fatal("want error")
	}
	if st.Jobs == nil {
		t.Fatal("state must stay usable")
	}
}

func TestJobStateFailed(t *testing.T) {
	tests := []struct {
		js   JobState
		want bool
	}{
		{JobState{}, false},
		{JobState{LastAttempt: t0, LastSuccess: t0}, false},
		{JobState{LastAttempt: t0.Add(time.Minute), LastSuccess: t0}, true},
		{JobState{LastAttempt: t0}, true}, // died during its first run
	}
	for _, tt := range tests {
		if got := tt.js.Failed(); got != tt.want {
			t.Errorf("%+v.Failed() = %v", tt.js, got)
		}
	}
}

func TestHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), HistoryFile)
	if recs, skipped, err := ReadHistory(path); err != nil || len(recs) != 0 || skipped != 0 {
		t.Fatalf("missing file: %v %d %v", recs, skipped, err)
	}
	add := func(r Record) {
		t.Helper()
		if err := Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	add(Record{Time: t0, Kind: KindBackup, Job: "docs", OK: true, BytesAddedPacked: 100})
	add(Record{Time: t0, Kind: KindBackup, Job: "photos", OK: true, BytesAddedPacked: 999})
	add(Record{Time: t0, Kind: KindBackup, Job: "docs", OK: false, Error: "boom", BytesAddedPacked: 5000})
	add(Record{Time: t0, Kind: KindReclaim, Forgotten: 3, Freed: 1 << 20})
	add(Record{Time: t0, Kind: KindBackup, Job: "docs", OK: true, BytesAddedPacked: 300})

	// A crash in the middle of an append leaves a truncated last line.
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"time":"2026-05-01T10:00:00Z","kind":"backup","jo`)
	f.Close()

	recs, skipped, err := ReadHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 5 || skipped != 1 {
		t.Fatalf("records %d skipped %d", len(recs), skipped)
	}
	if got := BackupRuns(recs, "docs"); len(got) != 2 || got[0].AddedPacked != 100 || got[1].AddedPacked != 300 {
		t.Fatalf("runs %+v", got)
	}

	// Appending after a truncated line still produces readable records.
	add(Record{Time: t0, Kind: KindPrune, OK: true})
	recs, skipped, err = ReadHistory(path)
	if err != nil || len(recs) != 6 || skipped != 1 || recs[5].Kind != KindPrune {
		t.Fatalf("after append: %d records, %d skipped, %v", len(recs), skipped, err)
	}
}

func TestProgressFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ProgressFile)
	if _, ok, err := LoadProgress(path); ok || err != nil {
		t.Fatalf("missing file: ok=%v err=%v", ok, err)
	}
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	want := Progress{Started: t0, Updated: t0.Add(time.Minute), Phase: "backup", PhaseStarted: t0, Job: "docs",
		Backup: &BackupProgress{PercentDone: 0.25, FilesDone: 3, TotalFiles: 12, BytesDone: 1 << 20, TotalBytes: 4 << 20}}
	if err := SaveProgress(path, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadProgress(path)
	if err != nil || !ok || got.Job != "docs" || !got.Updated.Equal(want.Updated) || *got.Backup != *want.Backup {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	if err := RemoveProgress(path); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProgress(path); err != nil {
		t.Fatalf("second remove: %v", err)
	}
	if _, ok, _ := LoadProgress(path); ok {
		t.Fatal("file still there")
	}
}

func TestBackupRuns(t *testing.T) {
	b := func(job string, ok bool, added uint64, sources string, unusual bool) Record {
		return Record{Time: t0, Kind: KindBackup, Job: job, OK: ok, BytesAddedPacked: added, Sources: sources, Unusual: unusual}
	}
	recs := []Record{
		b("docs", true, 1000, "", false), // first, written before fingerprints
		b("docs", true, 10, "a", false),  // legacy before: unchanged
		b("photos", true, 7, "p", false),
		b("docs", false, 900, "a", true), // failed: not a run
		b("docs", true, 12, "a", false),
		b("docs", true, 500, "a", true),  // unusual
		b("docs", true, 400, "b", false), // sources changed
		b("docs", true, 9, "b", false),
		{Time: t0, Kind: KindReclaim, OK: true},
	}
	runs := BackupRuns(recs, "docs")
	var first, unusual []bool
	for _, r := range runs {
		first, unusual = append(first, r.First), append(unusual, r.Unusual)
	}
	if !slices.Equal(first, []bool{true, false, false, false, true, false}) ||
		!slices.Equal(unusual, []bool{false, false, false, true, false, false}) {
		t.Fatalf("first %v unusual %v", first, unusual)
	}
	if got := RegularGrowth(runs); !slices.Equal(got, []uint64{10, 12, 9}) {
		t.Fatalf("regular %v", got)
	}
	if RegularGrowth(nil) != nil || BackupRuns(nil, "docs") != nil {
		t.Fatal("empty history")
	}
	for _, tt := range []struct {
		before, after string
		want          bool
	}{{"", "", false}, {"", "a", false}, {"a", "", false}, {"a", "a", false}, {"a", "b", true}} {
		if got := SourcesChanged(tt.before, tt.after); got != tt.want {
			t.Errorf("SourcesChanged(%q, %q) = %v", tt.before, tt.after, got)
		}
	}
}

func TestHoldRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), StateFile)
	h := &Hold{Job: "docs", Since: t0, SnapshotID: "abc", AddedBytes: 5 << 30, TypicalBytes: 1 << 20}
	if err := Save(path, State{Jobs: map[string]JobState{}, Hold: h}); err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err != nil || st.Hold == nil || *st.Hold != *h {
		t.Fatalf("hold %+v, %v", st.Hold, err)
	}
	if err := Save(path, State{Jobs: map[string]JobState{}}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "hold") {
		t.Fatalf("no hold written as %s", data)
	}
}
