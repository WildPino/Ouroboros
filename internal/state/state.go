package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// File names inside the configuration directory (DESIGN.md §5).
const (
	StateFile    = "state.json"
	HistoryFile  = "history.jsonl"
	ProgressFile = "progress.json"
)

// JobState is the scheduling state of one job.
type JobState struct {
	LastAttempt time.Time `json:"last_attempt,omitzero"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	LastError   string    `json:"last_error,omitempty"`
}

// Failed reports whether the most recent attempt did not succeed. An
// attempt without a recorded outcome (the process died) counts as failed.
func (j JobState) Failed() bool { return j.LastAttempt.After(j.LastSuccess) }

// State is the content of state.json.
type State struct {
	Jobs map[string]JobState `json:"jobs"`
	// The last successful maintenance of each kind.
	LastPrune         time.Time `json:"last_prune,omitzero"`
	LastCheck         time.Time `json:"last_check,omitzero"`
	LastReadDataCheck time.Time `json:"last_read_data_check,omitzero"`
	// PruneFailed and CheckFailed are the times of a failed attempt since
	// the last success, retried after retry_after; zero after a success.
	PruneFailed time.Time `json:"prune_failed,omitzero"`
	CheckFailed time.Time `json:"check_failed,omitzero"`
	// Hold is set while automatic deletion is stopped after an unusual
	// backup (DESIGN.md §3.10).
	Hold *Hold `json:"hold,omitempty"`
}

// Hold records the unusual backup that stopped automatic deletion.
type Hold struct {
	Job   string    `json:"job"`
	Since time.Time `json:"since"`
	// SnapshotID is empty when the backup filled the disk and left no
	// snapshot.
	SnapshotID   string `json:"snapshot_id,omitempty"`
	AddedBytes   uint64 `json:"added_bytes"`
	TypicalBytes uint64 `json:"typical_bytes"`
}

// Load reads state.json; a missing file yields an empty state.
func Load(path string) (State, error) {
	st := State{Jobs: map[string]JobState{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return State{Jobs: map[string]JobState{}}, fmt.Errorf("parse %s: %w", path, err)
	}
	if st.Jobs == nil {
		st.Jobs = map[string]JobState{}
	}
	return st, nil
}

// Save writes state.json atomically: a temporary file in the same directory
// is written, flushed and renamed over the old one, so a crash leaves either
// the old or the new state, never a truncated file.
func Save(path string, st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, data, true)
}

// writeAtomic replaces path with data through a temporary file and a
// rename; sync also flushes the data to disk before the rename.
func writeAtomic(path string, data []byte, sync bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		return err
	}
	if sync {
		if err := tmp.Sync(); err != nil {
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// Record kinds in history.jsonl.
const (
	KindBackup    = "backup"
	KindReclaim   = "reclaim"
	KindRetention = "retention"
	KindPrune     = "prune"
	KindCheck     = "check"
	// KindJobDeletion is the deletion of a removed job's backups on request.
	KindJobDeletion = "job_deletion"
)

// Record is one line of history.jsonl.
type Record struct {
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	Job      string    `json:"job,omitempty"`
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	Duration float64   `json:"duration_s,omitempty"`

	// Backups.
	SnapshotID       string `json:"snapshot_id,omitempty"`
	PredictedGrowth  uint64 `json:"predicted_growth,omitempty"`
	BytesProcessed   uint64 `json:"bytes_processed,omitempty"`
	BytesAdded       uint64 `json:"bytes_added,omitempty"`
	BytesAddedPacked uint64 `json:"bytes_added_packed,omitempty"`
	FilesNew         uint64 `json:"files_new,omitempty"`
	FilesChanged     uint64 `json:"files_changed,omitempty"`
	Incomplete       bool   `json:"incomplete,omitempty"`
	Warnings         int    `json:"warnings,omitempty"`
	// Sources fingerprints the job's paths and excludes, to tell a backup
	// after a change of sources (DESIGN.md §3.3).
	Sources string `json:"sources,omitempty"`
	// Unusual marks a backup that added far more than usual (§3.10).
	Unusual bool `json:"unusual,omitempty"`

	// Reclaim and retention.
	Forgotten int    `json:"forgotten,omitempty"`
	Freed     uint64 `json:"freed,omitempty"`

	// Checks.
	ReadData string `json:"read_data,omitempty"`
}

// Append adds a record to history.jsonl and flushes it to disk.
func Append(path string, r Record) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	// After a crash the last line may be cut short; start on a new line so
	// that this record is not glued to the broken one.
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ReadHistory returns every readable record of history.jsonl, oldest first,
// and the number of lines skipped because they were corrupted (typically a
// line cut short by a crash). A missing file is an empty history.
func ReadHistory(path string) ([]Record, int, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var out []Record
	skipped := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(line, &r); err != nil || r.Kind == "" {
			skipped++
			continue
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		return out, skipped, err
	}
	return out, skipped, nil
}

// BackupRun is one successful backup of a job, as the predictor sees it.
type BackupRun struct {
	AddedPacked uint64
	Sources     string
	// First is set for the job's first backup and for the first one after
	// its sources changed: it reads everything new and says nothing about
	// the usual growth.
	First   bool
	Unusual bool
}

// Regular reports whether the run counts for the prediction and as the
// usual growth (DESIGN.md §3.3).
func (r BackupRun) Regular() bool { return !r.First && !r.Unusual }

// BackupRuns returns the successful backups of job, oldest first. A run is
// first when no successful backup precedes it, or when both it and the
// previous one carry a sources fingerprint and they differ; records written
// before fingerprints existed count as unchanged.
func BackupRuns(records []Record, job string) []BackupRun {
	var out []BackupRun
	for _, r := range records {
		if r.Kind != KindBackup || r.Job != job || !r.OK {
			continue
		}
		run := BackupRun{AddedPacked: r.BytesAddedPacked, Sources: r.Sources, Unusual: r.Unusual}
		if len(out) == 0 {
			run.First = true
		} else {
			run.First = SourcesChanged(out[len(out)-1].Sources, r.Sources)
		}
		out = append(out, run)
	}
	return out
}

// SourcesChanged compares two sources fingerprints; an empty one, from a
// record written before fingerprints existed, matches anything.
func SourcesChanged(before, after string) bool {
	return before != "" && after != "" && before != after
}

// RegularGrowth returns the packed bytes added by the regular runs among
// runs, oldest first: the input of the growth predictor.
func RegularGrowth(runs []BackupRun) []uint64 {
	var out []uint64
	for _, r := range runs {
		if r.Regular() {
			out = append(out, r.AddedPacked)
		}
	}
	return out
}
