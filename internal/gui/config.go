package gui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/WildPino/ouroboros/internal/config"
)

// CodeHandEdited rejects a change to a configuration file that was edited
// outside Ouroboros, until the user agrees to rewrite it.
const CodeHandEdited = "hand_edited"

// Limits of what the job editor sends.
const (
	maxJobName  = 64
	maxExcludes = 100
	maxPattern  = 1024
)

// intervalChoices are the intervals the job editor offers
// (docs/WIREFRAMES.md 3).
var intervalChoices = []time.Duration{
	time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour,
}

// ConfigDeps is what the configuration calls work with.
type ConfigDeps struct {
	// Path is the configuration file.
	Path string
	// PartitionSize returns the size of the partition holding path; nil
	// or an error skips the checks that need it.
	PartitionSize func(path string) (uint64, error)
}

// JobView is a job as the editor shows it.
type JobView struct {
	Name     string   `json:"name"`
	Paths    []string `json:"paths"`
	Exclude  []string `json:"exclude"`
	Interval string   `json:"interval"`
	VSS      *bool    `json:"vss"`
}

// SettingsView is what the settings screen edits (docs/WIREFRAMES.md 5).
type SettingsView struct {
	MinFree          string `json:"minFree"`
	MaxRepoSize      string `json:"maxRepoSize"`
	KeepMinSnapshots int    `json:"keepMinSnapshots"`
	ProtectNewerThan string `json:"protectNewerThan"`
	MemoryProfile    string `json:"memoryProfile"`
	ProcessPriority  string `json:"processPriority"`
	RunOnBattery     bool   `json:"runOnBattery"`
}

// ConfigView is the result of config.get.
type ConfigView struct {
	Repository string       `json:"repository"`
	HandEdited bool         `json:"handEdited"`
	Settings   SettingsView `json:"settings"`
	Defaults   SettingsView `json:"defaults"`
	Jobs       []JobView    `json:"jobs"`
	Intervals  []string     `json:"intervals"`
}

func settingsOf(c *config.Config) SettingsView {
	return SettingsView{
		MinFree:          c.Space.MinFree.String(),
		MaxRepoSize:      c.Space.MaxRepoSize.String(),
		KeepMinSnapshots: c.Space.KeepMinSnapshots,
		ProtectNewerThan: config.FormatDuration(c.Space.ProtectNewerThan),
		MemoryProfile:    c.Performance.MemoryProfile,
		ProcessPriority:  c.Performance.ProcessPriority,
		RunOnBattery:     c.Schedule.RunOnBattery,
	}
}

func jobOf(j config.Job) JobView {
	vss := j.UseVSS()
	return JobView{
		Name:     j.Name,
		Paths:    append([]string{}, j.Paths...),
		Exclude:  append([]string{}, j.Exclude...),
		Interval: config.FormatDuration(j.Interval),
		VSS:      &vss,
	}
}

func findJob(c *config.Config, name string) (config.Job, bool) {
	for _, j := range c.Jobs {
		if strings.EqualFold(j.Name, name) {
			return j, true
		}
	}
	return config.Job{}, false
}

func (b *Bridge) configGet(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	b.configMu.Lock()
	defer b.configMu.Unlock()
	c, err := config.Load(b.deps.Config.Path)
	if err != nil {
		return nil, err
	}
	hand, err := config.HandEdited(b.deps.Config.Path)
	if err != nil {
		return nil, err
	}
	def := config.Default()
	v := ConfigView{
		Repository: c.Repository.Path,
		HandEdited: hand,
		Settings:   settingsOf(c),
		Defaults:   settingsOf(&def),
		Jobs:       []JobView{},
	}
	for _, j := range c.Jobs {
		v.Jobs = append(v.Jobs, jobOf(j))
	}
	for _, d := range intervalChoices {
		v.Intervals = append(v.Intervals, config.FormatDuration(config.Duration(d)))
	}
	return v, nil
}

// checkHandEdited refuses to rewrite a file edited outside Ouroboros unless
// the user agreed.
func (b *Bridge) checkHandEdited(overwrite bool) error {
	if overwrite {
		return nil
	}
	hand, err := config.HandEdited(b.deps.Config.Path)
	if err != nil {
		return err
	}
	if hand {
		return &Error{Code: CodeHandEdited, Message: "The configuration file was edited outside Ouroboros. Saving rewrites it: the settings are kept, the comments and layout added by hand are not."}
	}
	return nil
}

// confirm asks in the window's native dialog; without one nothing is
// confirmed.
func (b *Bridge) confirm(ctx context.Context, question string) bool {
	return b.deps.App.Confirm != nil && b.deps.App.Confirm(ctx, question)
}

// validationFields turns the problems of config.Validate into field errors,
// by the key each problem starts with.
func validationFields(err error, keys map[string]string) error {
	var ve *config.ValidationError
	if !errors.As(err, &ve) {
		return err
	}
	fields := map[string]string{}
	var other []string
	for _, p := range ve.Problems {
		matched := false
		for key, field := range keys {
			if strings.HasPrefix(p, key) {
				if _, ok := fields[field]; !ok {
					fields[field] = p
				}
				matched = true
				break
			}
		}
		if !matched {
			other = append(other, p)
		}
	}
	msg := "Check the highlighted fields."
	if len(other) > 0 {
		msg = strings.Join(other, "; ")
	}
	return &Error{Code: CodeValidation, Message: msg, Fields: fields}
}

type saveJobArgs struct {
	Job                 JobView `json:"job"`
	IsNew               bool    `json:"isNew"`
	OverwriteHandEdited bool    `json:"overwriteHandEdited"`
}

func (b *Bridge) configSaveJob(_ context.Context, raw json.RawMessage) (any, error) {
	a, err := args[saveJobArgs](raw)
	if err != nil {
		return nil, err
	}
	if a.Job.VSS == nil {
		return nil, invalid("job.vss is required")
	}
	b.configMu.Lock()
	defer b.configMu.Unlock()
	c, err := config.Load(b.deps.Config.Path)
	if err != nil {
		return nil, err
	}
	old, exists := findJob(c, a.Job.Name)
	if !a.IsNew && !exists {
		return nil, &Error{Code: CodeFailed, Message: fmt.Sprintf("There is no backup named %s.", a.Job.Name)}
	}
	if !a.IsNew {
		// The name tags the versions in the storage, so it keeps its
		// spelling.
		a.Job.Name = old.Name
	}

	fields := map[string]string{}
	switch {
	case !config.ValidJobName(a.Job.Name) || len(a.Job.Name) > maxJobName:
		fields["name"] = fmt.Sprintf("Use up to %d letters, digits, '.', '_' and '-', starting with a letter or a digit.", maxJobName)
	case a.IsNew && exists:
		fields["name"] = "A backup with this name already exists."
	}
	known := func(p string) bool {
		return slices.ContainsFunc(old.Paths, func(q string) bool { return folderKey(q) == folderKey(p) })
	}
	if msg := b.checkFolders(c.Repository.Path, a.Job.Paths, known); msg != "" {
		fields["paths"] = msg
	}
	if msg := checkExcludes(a.Job.Exclude); msg != "" {
		fields["exclude"] = msg
	}
	interval, msg := checkInterval(a.Job.Interval, old.Interval)
	if msg != "" {
		fields["interval"] = msg
	}
	if len(fields) > 0 {
		return nil, &Error{Code: CodeValidation, Message: "Check the highlighted fields.", Fields: fields}
	}

	vss := *a.Job.VSS
	c.SetJob(config.Job{
		Name:        a.Job.Name,
		Paths:       append([]string{}, a.Job.Paths...),
		Exclude:     trimmed(a.Job.Exclude),
		ExcludeFile: old.ExcludeFile,
		Interval:    interval,
		VSS:         &vss,
	})
	if err := c.Validate(); err != nil {
		return nil, validationFields(err, map[string]string{"job": "paths"})
	}
	if err := b.checkHandEdited(a.OverwriteHandEdited); err != nil {
		return nil, err
	}
	if err := config.Save(b.deps.Config.Path, c); err != nil {
		return nil, err
	}
	return struct {
		Saved bool `json:"saved"`
	}{true}, nil
}

func trimmed(list []string) []string {
	out := []string{}
	for _, s := range list {
		out = append(out, strings.TrimSpace(s))
	}
	return out
}

func checkExcludes(list []string) string {
	if len(list) > maxExcludes {
		return fmt.Sprintf("Use at most %d patterns.", maxExcludes)
	}
	seen := map[string]bool{}
	for _, p := range list {
		t := strings.TrimSpace(p)
		switch {
		case t == "":
			return "A pattern cannot be empty."
		case len(t) > maxPattern:
			return fmt.Sprintf("A pattern can have at most %d characters.", maxPattern)
		case strings.ContainsFunc(t, unicode.IsControl):
			return "A pattern cannot contain control characters."
		case seen[strings.ToLower(t)]:
			return t + " is listed twice."
		}
		seen[strings.ToLower(t)] = true
	}
	return ""
}

// checkInterval accepts the editor's choices and the job's current
// interval, which may have been written by hand.
func checkInterval(text string, current config.Duration) (config.Duration, string) {
	d, err := config.ParseDuration(text)
	if err == nil && d > 0 && (slices.Contains(intervalChoices, d.Std()) || d == current) {
		return d, ""
	}
	return 0, "Choose an interval from the list."
}

func (b *Bridge) configRemoveJob(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Name                string `json:"name"`
		OverwriteHandEdited bool   `json:"overwriteHandEdited"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if !config.ValidJobName(a.Name) {
		return nil, invalid("name must be a job name")
	}
	b.configMu.Lock()
	defer b.configMu.Unlock()
	c, err := config.Load(b.deps.Config.Path)
	if err != nil {
		return nil, err
	}
	j, ok := findJob(c, a.Name)
	if !ok {
		return nil, &Error{Code: CodeFailed, Message: fmt.Sprintf("There is no backup named %s.", a.Name)}
	}
	if len(c.Jobs) == 1 {
		return nil, &Error{Code: CodeFailed, Message: "This is the only backup: add another one before removing it."}
	}
	if err := b.checkHandEdited(a.OverwriteHandEdited); err != nil {
		return nil, err
	}
	q := fmt.Sprintf("Stop backing up %s?\n\nIts versions stay in the storage until space is needed or you delete them.", j.Name)
	if !b.confirm(ctx, q) {
		return nil, &Error{Code: CodeCancelled, Message: j.Name + " was not removed."}
	}
	if err := c.RemoveJob(j.Name); err != nil {
		return nil, err
	}
	if err := config.Save(b.deps.Config.Path, c); err != nil {
		return nil, err
	}
	return struct {
		Saved bool `json:"saved"`
	}{true}, nil
}

var settingsKeys = map[string]string{
	"space.min_free":               "minFree",
	"space.max_repo_size":          "maxRepoSize",
	"space.keep_min_snapshots":     "keepMinSnapshots",
	"space.protect_newer_than":     "protectNewerThan",
	"performance.memory_profile":   "memoryProfile",
	"performance.process_priority": "processPriority",
}

func (b *Bridge) configSaveSettings(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Settings            SettingsView `json:"settings"`
		OverwriteHandEdited bool         `json:"overwriteHandEdited"`
	}](raw)
	if err != nil {
		return nil, err
	}
	in := a.Settings
	fields := map[string]string{}
	minFree, err := config.ParseSize(in.MinFree)
	if err != nil || !minFree.IsSet() {
		fields["minFree"] = "Enter a size such as 10 % or 50 GB."
	}
	maxRepo, err := config.ParseSize(in.MaxRepoSize)
	if err != nil || maxRepo.IsPercent() {
		fields["maxRepoSize"] = "Enter a size such as 500 GB, or leave it empty for no limit."
	}
	if in.KeepMinSnapshots < 1 || in.KeepMinSnapshots > 1000 {
		fields["keepMinSnapshots"] = "Enter a number from 1 to 1000."
	}
	protect, err := config.ParseDuration(in.ProtectNewerThan)
	if err != nil || protect < 0 {
		fields["protectNewerThan"] = "Enter a time such as 24h or 2d."
	}
	if !slices.Contains([]string{config.MemoryProfileLow, config.MemoryProfileAuto, config.MemoryProfileHigh}, in.MemoryProfile) {
		return nil, invalid("memoryProfile must be low, auto or high")
	}
	if !slices.Contains([]string{config.PriorityIdle, config.PriorityBelowNormal, config.PriorityNormal}, in.ProcessPriority) {
		return nil, invalid("processPriority must be idle, below_normal or normal")
	}
	if len(fields) > 0 {
		return nil, &Error{Code: CodeValidation, Message: "Check the highlighted fields.", Fields: fields}
	}

	b.configMu.Lock()
	defer b.configMu.Unlock()
	c, err := config.Load(b.deps.Config.Path)
	if err != nil {
		return nil, err
	}
	before := *c
	c.Space.MinFree = minFree
	c.Space.MaxRepoSize = maxRepo
	c.Space.KeepMinSnapshots = in.KeepMinSnapshots
	c.Space.ProtectNewerThan = protect
	c.Performance.MemoryProfile = in.MemoryProfile
	c.Performance.ProcessPriority = in.ProcessPriority
	c.Schedule.RunOnBattery = in.RunOnBattery
	if err := c.Validate(); err != nil {
		return nil, validationFields(err, settingsKeys)
	}
	var total uint64
	if b.deps.Config.PartitionSize != nil {
		if t, err := b.deps.Config.PartitionSize(c.Repository.Path); err == nil {
			total = t
		}
	}
	if total > 0 {
		if err := c.ValidateDisk(total); err != nil {
			return nil, &Error{Code: CodeValidation, Message: "Check the highlighted fields.",
				Fields: map[string]string{"minFree": "This is not less than the size of the backup drive."}}
		}
	}
	if err := b.checkHandEdited(a.OverwriteHandEdited); err != nil {
		return nil, err
	}
	if risks := deletionRisks(before.Space, c.Space, total); len(risks) > 0 {
		q := "These settings let Ouroboros delete more old versions to make space, which cannot be undone:\n\n" +
			strings.Join(risks, "\n") + "\n\nSave them?"
		if !b.confirm(ctx, q) {
			return nil, &Error{Code: CodeCancelled, Message: "The settings were not saved."}
		}
	}
	if err := config.Save(b.deps.Config.Path, c); err != nil {
		return nil, err
	}
	return struct {
		Saved bool `json:"saved"`
	}{true}, nil
}

// deletionRisks lists the changes from old to new that let the space
// manager delete more versions (docs/DESIGN.md §12.3). total is the size of
// the partition, or 0 when unknown.
func deletionRisks(old, new config.Space, total uint64) []string {
	var out []string
	change := func(what, from, to string) {
		if from == "" {
			from = "no limit"
		}
		out = append(out, fmt.Sprintf("- %s: from %s to %s", what, from, to))
	}
	if old.MinFree.String() != new.MinFree.String() {
		if total == 0 || new.MinFree.Resolve(total) > old.MinFree.Resolve(total) {
			change("Always keep free", old.MinFree.String(), new.MinFree.String())
		}
	}
	if new.MaxRepoSize.IsSet() && (!old.MaxRepoSize.IsSet() || new.MaxRepoSize.Resolve(total) < old.MaxRepoSize.Resolve(total)) {
		change("Largest size of backups", old.MaxRepoSize.String(), new.MaxRepoSize.String())
	}
	if new.KeepMinSnapshots < old.KeepMinSnapshots {
		change("Keep at least, per backup", fmt.Sprint(old.KeepMinSnapshots), fmt.Sprint(new.KeepMinSnapshots))
	}
	if new.ProtectNewerThan < old.ProtectNewerThan {
		change("Never delete versions newer than", config.FormatDuration(old.ProtectNewerThan), config.FormatDuration(new.ProtectNewerThan))
	}
	return out
}

// RemovedJob is a job tag with versions in the storage that is no longer
// in the configuration.
type RemovedJob struct {
	Name     string    `json:"name"`
	Versions int       `json:"versions"`
	Newest   time.Time `json:"newest"`
}

func (b *Bridge) jobsRemoved(ctx context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	b.configMu.Lock()
	c, err := config.Load(b.deps.Config.Path)
	b.configMu.Unlock()
	if err != nil {
		return nil, err
	}
	out, err := b.deps.CLI.Run(ctx, []string{"snapshots", "--json"}, nil, nil)
	if err != nil {
		return nil, err
	}
	var list struct {
		Snapshots []struct {
			Job  string    `json:"job"`
			Time time.Time `json:"time"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, err
	}
	byName := map[string]*RemovedJob{}
	for _, s := range list.Snapshots {
		// Names that are not job names cannot be passed to forget-job.
		if !config.ValidJobName(s.Job) {
			continue
		}
		if _, ok := findJob(c, s.Job); ok {
			continue
		}
		r := byName[s.Job]
		if r == nil {
			r = &RemovedJob{Name: s.Job}
			byName[s.Job] = r
		}
		r.Versions++
		if s.Time.After(r.Newest) {
			r.Newest = s.Time
		}
	}
	jobs := []RemovedJob{}
	for _, r := range byName {
		jobs = append(jobs, *r)
	}
	sort.Slice(jobs, func(i, j int) bool { return strings.ToLower(jobs[i].Name) < strings.ToLower(jobs[j].Name) })
	return struct {
		Jobs []RemovedJob `json:"jobs"`
	}{jobs}, nil
}

// removedJobName checks a name for the deletion calls: a job name that is
// not in the configuration.
func (b *Bridge) removedJobName(name string) error {
	if !config.ValidJobName(name) {
		return invalid("name must be a job name")
	}
	b.configMu.Lock()
	c, err := config.Load(b.deps.Config.Path)
	b.configMu.Unlock()
	if err != nil {
		return err
	}
	if _, ok := findJob(c, name); ok {
		return &Error{Code: CodeFailed, Message: name + " is still a backup: remove it first."}
	}
	return nil
}

func (b *Bridge) jobsDeletePreview(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Name string `json:"name"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if err := b.removedJobName(a.Name); err != nil {
		return nil, err
	}
	out, err := b.deps.CLI.Run(ctx, []string{"forget-job", "--json", a.Name, "--dry-run"}, nil, nil)
	if err != nil {
		return nil, err
	}
	var p struct {
		Snapshots []json.RawMessage `json:"snapshots"`
		Pinned    []json.RawMessage `json:"pinned"`
		Freed     uint64            `json:"estimated_freed_bytes"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, err
	}
	return struct {
		Versions   int    `json:"versions"`
		Pinned     int    `json:"pinned"`
		FreedBytes uint64 `json:"freedBytes"`
	}{len(p.Snapshots), len(p.Pinned), p.Freed}, nil
}

func (b *Bridge) jobsDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[struct {
		Name    string `json:"name"`
		Confirm string `json:"confirm"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if err := b.removedJobName(a.Name); err != nil {
		return nil, err
	}
	if a.Confirm != a.Name {
		return nil, &Error{Code: CodeValidation, Message: "Type the name to confirm.",
			Fields: map[string]string{"confirm": "Type " + a.Name + " exactly."}}
	}
	if !b.deleting.CompareAndSwap(false, true) {
		return nil, &Error{Code: CodeFailed, Message: "A deletion is already running."}
	}
	defer b.deleting.Store(false)
	// forget-job would refuse during a run anyway; saying so before the
	// native question spares a confirmation that leads nowhere.
	if b.runInProgress(ctx) {
		return nil, &Error{Code: CodeLocked, Message: "A backup is running."}
	}
	q := fmt.Sprintf("Delete the versions of %s?\n\nPinned versions are kept. This cannot be undone.", a.Name)
	if !b.confirm(ctx, q) {
		return nil, &Error{Code: CodeCancelled, Message: "Nothing was deleted."}
	}
	job := a.Name
	out, err := b.deps.CLI.Run(ctx, []string{"forget-job", "--json", job, "--confirm", job}, nil, func(name string, data json.RawMessage) {
		if name == "delete" && b.deps.Emit != nil {
			b.deps.Emit(Event{Event: "delete", Data: data})
		}
	})
	if err != nil {
		return nil, err
	}
	var r struct {
		Forgotten  int    `json:"forgotten"`
		PinnedKept int    `json:"pinned_kept"`
		Freed      uint64 `json:"freed_bytes"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	return struct {
		Deleted    int    `json:"deleted"`
		PinnedKept int    `json:"pinnedKept"`
		FreedBytes uint64 `json:"freedBytes"`
	}{r.Forgotten, r.PinnedKept, r.Freed}, nil
}

// runInProgress reports whether the quick status says that a run holds the
// lock. When it cannot tell, it says no and the command decides.
func (b *Bridge) runInProgress(ctx context.Context) bool {
	out, err := b.deps.CLI.Run(ctx, []string{"status", "--json", "--no-snapshots"}, nil, nil)
	if err != nil {
		return false
	}
	var st struct {
		Running *bool `json:"running"`
	}
	return json.Unmarshal(out, &st) == nil && st.Running != nil && *st.Running
}
