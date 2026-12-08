package gui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
)

type configFixture struct {
	*fixture
	dir     string
	path    string
	repo    string
	docs    string
	asked   []string
	confirm bool
}

// newConfigFixture writes a configuration with one job, "Documents", in a
// temporary folder.
func newConfigFixture(t *testing.T) *configFixture {
	t.Helper()
	dir := t.TempDir()
	c := &configFixture{fixture: newFixture(), dir: dir, path: filepath.Join(dir, "ouroboros.toml")}
	c.repo = filepath.Join(dir, "Backups", "Ouroboros")
	c.docs = filepath.Join(dir, "Documents")
	for _, d := range []string{c.repo, c.docs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Repository.Path = c.repo
	vss := true
	cfg.Jobs = []config.Job{{Name: "Documents", Paths: []string{c.docs}, Interval: config.Duration(6 * time.Hour), VSS: &vss}}
	if err := config.Save(c.path, &cfg); err != nil {
		t.Fatal(err)
	}
	c.bridge.deps.Config = ConfigDeps{Path: c.path, PartitionSize: func(string) (uint64, error) { return 100 << 30, nil }}
	c.bridge.deps.App.Confirm = func(_ context.Context, q string) bool {
		c.asked = append(c.asked, q)
		return c.confirm
	}
	return c
}

func (c *configFixture) load(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(c.path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (c *configFixture) folder(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(c.dir, name)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func (c *configFixture) send(t *testing.T, call string, a any) gotReply {
	t.Helper()
	b, err := json.Marshal(map[string]any{"id": 1, "call": call, "args": a})
	if err != nil {
		t.Fatal(err)
	}
	return c.call(t, string(b))
}

func job(name string, paths []string, exclude []string, interval string) map[string]any {
	return map[string]any{"name": name, "paths": paths, "exclude": exclude, "interval": interval, "vss": true}
}

func TestConfigGet(t *testing.T) {
	c := newConfigFixture(t)
	r := c.call(t, `{"id":1,"call":"config.get"}`)
	if r.Error != nil {
		t.Fatal(r.Error)
	}
	var v ConfigView
	if err := json.Unmarshal(r.Result, &v); err != nil {
		t.Fatal(err)
	}
	if v.Repository != c.repo || v.HandEdited || len(v.Jobs) != 1 || v.Jobs[0].Interval != "6h" || !*v.Jobs[0].VSS {
		t.Errorf("view %+v", v)
	}
	if v.Settings.MinFree != "10%" || v.Defaults.KeepMinSnapshots != 3 || v.Defaults.ProtectNewerThan != "1d" {
		t.Errorf("settings %+v defaults %+v", v.Settings, v.Defaults)
	}
	if !slices.Equal(v.Intervals, []string{"1h", "3h", "6h", "12h", "1d", "7d"}) {
		t.Errorf("intervals %q", v.Intervals)
	}
}

func TestConfigSaveJob(t *testing.T) {
	c := newConfigFixture(t)
	photos := c.folder(t, "Photos")

	r := c.send(t, "config.saveJob", map[string]any{"job": job("Photos", []string{photos}, []string{}, "3h"), "isNew": true})
	if r.Error == nil || r.Error.Code != CodeValidation || !strings.Contains(r.Error.Fields["paths"], "was not chosen") {
		t.Fatalf("a folder the window did not offer: %+v", r.Error)
	}

	c.bridge.setup.offer(photos)
	r = c.send(t, "config.saveJob", map[string]any{"job": job("Photos", []string{photos}, []string{"*.tmp", " node_modules "}, "3h"), "isNew": true})
	if r.Error != nil {
		t.Fatalf("new job: %+v", r.Error)
	}
	cfg := c.load(t)
	if j, ok := findJob(cfg, "photos"); !ok || j.Interval.Std() != 3*time.Hour || !slices.Equal(j.Exclude, []string{"*.tmp", "node_modules"}) {
		t.Errorf("saved job %+v", j)
	}

	r = c.send(t, "config.saveJob", map[string]any{"job": job("PHOTOS", []string{photos}, []string{}, "3h"), "isNew": true})
	if r.Error == nil || r.Error.Fields["name"] == "" {
		t.Errorf("a name in use: %+v", r.Error)
	}

	// The existing folder of Documents is accepted although this window
	// never offered it, also after it is gone from the disk.
	if err := os.Remove(c.docs); err != nil {
		t.Fatal(err)
	}
	r = c.send(t, "config.saveJob", map[string]any{"job": job("documents", []string{c.docs}, []string{"*.bak"}, "6h")})
	if r.Error != nil {
		t.Fatalf("edit: %+v", r.Error)
	}
	if j, _ := findJob(c.load(t), "Documents"); j.Name != "Documents" || !slices.Equal(j.Exclude, []string{"*.bak"}) {
		t.Errorf("edited job %+v; the name keeps its spelling", j)
	}

	tests := []struct {
		name  string
		job   map[string]any
		isNew bool
		field string
	}{
		{"bad name", job("-x", []string{photos}, nil, "3h"), true, "name"},
		{"interval not offered", job("Other", []string{photos}, nil, "2h"), true, "interval"},
		{"no folder", job("Other", []string{}, nil, "3h"), true, "paths"},
		{"folder twice", job("Other", []string{photos, photos + `\`}, nil, "3h"), true, "paths"},
		{"empty pattern", job("Other", []string{photos}, []string{" "}, "3h"), true, "exclude"},
		{"pattern twice", job("Other", []string{photos}, []string{"*.TMP", "*.tmp"}, "3h"), true, "exclude"},
		{"inside the storage", job("Other", []string{c.repo}, nil, "3h"), true, "paths"},
	}
	c.bridge.setup.offer(c.repo)
	for _, tt := range tests {
		r := c.send(t, "config.saveJob", map[string]any{"job": tt.job, "isNew": tt.isNew})
		if r.Error == nil || r.Error.Code != CodeValidation || r.Error.Fields[tt.field] == "" {
			t.Errorf("%s: %+v", tt.name, r.Error)
		}
	}

	noVSS := job("Other", []string{photos}, nil, "3h")
	delete(noVSS, "vss")
	if r := c.send(t, "config.saveJob", map[string]any{"job": noVSS, "isNew": true}); r.Error == nil || r.Error.Code != CodeInvalidArgument {
		t.Errorf("without vss: %+v", r.Error)
	}
	if r := c.send(t, "config.saveJob", map[string]any{"job": job("Missing", []string{photos}, nil, "3h")}); r.Error == nil {
		t.Error("edited a job that does not exist")
	}
}

func TestConfigKeepsHandWrittenInterval(t *testing.T) {
	c := newConfigFixture(t)
	cfg := c.load(t)
	cfg.Jobs[0].Interval = config.Duration(2 * time.Hour)
	cfg.Jobs[0].ExcludeFile = filepath.Join(c.dir, "exclude.txt")
	if err := config.Save(c.path, cfg); err != nil {
		t.Fatal(err)
	}
	if r := c.send(t, "config.saveJob", map[string]any{"job": job("Documents", []string{c.docs}, nil, "2h")}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if j, _ := findJob(c.load(t), "Documents"); j.Interval.Std() != 2*time.Hour || j.ExcludeFile == "" {
		t.Errorf("job %+v", j)
	}
}

func TestConfigHandEdited(t *testing.T) {
	c := newConfigFixture(t)
	data, _ := os.ReadFile(c.path)
	if err := os.WriteFile(c.path, append([]byte("# my notes\n"), data...), 0o644); err != nil {
		t.Fatal(err)
	}
	var v ConfigView
	r := c.call(t, `{"id":1,"call":"config.get"}`)
	if err := json.Unmarshal(r.Result, &v); err != nil || !v.HandEdited {
		t.Fatalf("handEdited %v %v", v.HandEdited, err)
	}
	edit := map[string]any{"job": job("Documents", []string{c.docs}, nil, "12h")}
	if r := c.send(t, "config.saveJob", edit); r.Error == nil || r.Error.Code != CodeHandEdited {
		t.Fatalf("saved over a hand-edited file: %+v", r.Error)
	}
	if after, _ := os.ReadFile(c.path); !strings.HasPrefix(string(after), "# my notes") {
		t.Error("the file changed")
	}
	edit["overwriteHandEdited"] = true
	if r := c.send(t, "config.saveJob", edit); r.Error != nil {
		t.Fatal(r.Error)
	}
	if hand, _ := config.HandEdited(c.path); hand {
		t.Error("still hand-edited after saving")
	}
}

func TestConfigRemoveJob(t *testing.T) {
	c := newConfigFixture(t)
	if r := c.send(t, "config.removeJob", map[string]any{"name": "Documents"}); r.Error == nil || len(c.asked) != 0 {
		t.Fatalf("removed the only job: %+v", r.Error)
	}
	photos := c.folder(t, "Photos")
	c.bridge.setup.offer(photos)
	if r := c.send(t, "config.saveJob", map[string]any{"job": job("Photos", []string{photos}, nil, "1d"), "isNew": true}); r.Error != nil {
		t.Fatal(r.Error)
	}

	r := c.send(t, "config.removeJob", map[string]any{"name": "photos"})
	if r.Error == nil || r.Error.Code != CodeCancelled || len(c.asked) != 1 || !strings.Contains(c.asked[0], "Stop backing up Photos?") {
		t.Fatalf("without confirmation: %+v, asked %q", r.Error, c.asked)
	}
	if _, ok := findJob(c.load(t), "Photos"); !ok {
		t.Fatal("removed without confirmation")
	}
	c.confirm = true
	if r := c.send(t, "config.removeJob", map[string]any{"name": "photos"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if _, ok := findJob(c.load(t), "Photos"); ok {
		t.Error("still there")
	}
}

func settings(change func(*SettingsView)) SettingsView {
	s := SettingsView{MinFree: "10%", KeepMinSnapshots: 3, ProtectNewerThan: "24h", MemoryProfile: "auto", ProcessPriority: "below_normal"}
	change(&s)
	return s
}

func TestConfigSaveSettings(t *testing.T) {
	c := newConfigFixture(t)
	safe := settings(func(s *SettingsView) {
		s.MinFree = "5%"
		s.MemoryProfile = "low"
		s.ProcessPriority = "idle"
		s.RunOnBattery = true
		s.KeepMinSnapshots = 5
		s.ProtectNewerThan = "2d"
	})
	if r := c.send(t, "config.saveSettings", map[string]any{"settings": safe}); r.Error != nil || len(c.asked) != 0 {
		t.Fatalf("safe change: %+v, asked %q", r.Error, c.asked)
	}
	cfg := c.load(t)
	if cfg.Space.MinFree.String() != "5%" || cfg.Performance.ProcessPriority != "idle" || !cfg.Schedule.RunOnBattery ||
		cfg.Space.KeepMinSnapshots != 5 || cfg.Space.ProtectNewerThan.Std() != 48*time.Hour {
		t.Errorf("saved %+v %+v", cfg.Space, cfg.Performance)
	}

	risky := []SettingsView{
		settings(func(s *SettingsView) { s.MinFree = "50%"; s.KeepMinSnapshots = 5; s.ProtectNewerThan = "2d" }),
		settings(func(s *SettingsView) {
			s.MinFree = "5%"
			s.MaxRepoSize = "20GB"
			s.KeepMinSnapshots = 5
			s.ProtectNewerThan = "2d"
		}),
		settings(func(s *SettingsView) { s.MinFree = "5%"; s.KeepMinSnapshots = 1; s.ProtectNewerThan = "2d" }),
		settings(func(s *SettingsView) { s.MinFree = "5%"; s.KeepMinSnapshots = 5; s.ProtectNewerThan = "1h" }),
	}
	before, _ := os.ReadFile(c.path)
	for i, s := range risky {
		r := c.send(t, "config.saveSettings", map[string]any{"settings": s})
		if r.Error == nil || r.Error.Code != CodeCancelled || len(c.asked) != i+1 {
			t.Errorf("risky change %d: %+v, asked %d", i, r.Error, len(c.asked))
		}
	}
	if after, _ := os.ReadFile(c.path); string(after) != string(before) {
		t.Error("a refused change was saved")
	}
	c.confirm = true
	if r := c.send(t, "config.saveSettings", map[string]any{"settings": risky[0]}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if c.load(t).Space.MinFree.String() != "50%" {
		t.Error("confirmed change not saved")
	}

	fields := []struct {
		s     SettingsView
		field string
	}{
		{settings(func(s *SettingsView) { s.MinFree = "lots" }), "minFree"},
		{settings(func(s *SettingsView) { s.MinFree = "" }), "minFree"},
		{settings(func(s *SettingsView) { s.MinFree = "200GB" }), "minFree"},
		{settings(func(s *SettingsView) { s.MinFree = "100%" }), "minFree"},
		{settings(func(s *SettingsView) { s.MaxRepoSize = "50%" }), "maxRepoSize"},
		{settings(func(s *SettingsView) { s.KeepMinSnapshots = 0 }), "keepMinSnapshots"},
		{settings(func(s *SettingsView) { s.ProtectNewerThan = "soon" }), "protectNewerThan"},
	}
	for _, f := range fields {
		r := c.send(t, "config.saveSettings", map[string]any{"settings": f.s})
		if r.Error == nil || r.Error.Code != CodeValidation || r.Error.Fields[f.field] == "" {
			t.Errorf("%+v: %+v", f.s, r.Error)
		}
	}
	if r := c.send(t, "config.saveSettings", map[string]any{"settings": settings(func(s *SettingsView) { s.ProcessPriority = "high" })}); r.Error == nil || r.Error.Code != CodeInvalidArgument {
		t.Errorf("unknown priority: %+v", r.Error)
	}
}

func TestDeletionRisks(t *testing.T) {
	base := config.Default().Space
	with := func(f func(*config.Space)) config.Space {
		s := base
		f(&s)
		return s
	}
	tests := []struct {
		name  string
		new   config.Space
		total uint64
		risky bool
	}{
		{"same", base, 100 << 30, false},
		{"less kept free", with(func(s *config.Space) { s.MinFree = config.Percent(5) }), 100 << 30, false},
		{"same space, other unit", with(func(s *config.Space) { s.MinFree = config.Bytes(10 << 30) }), 100 << 30, false},
		{"more kept free", with(func(s *config.Space) { s.MinFree = config.Bytes(20 << 30) }), 100 << 30, true},
		{"other unit, size unknown", with(func(s *config.Space) { s.MinFree = config.Bytes(10 << 30) }), 0, true},
		{"a size limit", with(func(s *config.Space) { s.MaxRepoSize = config.Bytes(1 << 40) }), 100 << 30, true},
		{"fewer kept", with(func(s *config.Space) { s.KeepMinSnapshots = 2 }), 100 << 30, true},
		{"more kept", with(func(s *config.Space) { s.KeepMinSnapshots = 4 }), 100 << 30, false},
		{"shorter protection", with(func(s *config.Space) { s.ProtectNewerThan = config.Duration(time.Hour) }), 100 << 30, true},
	}
	for _, tt := range tests {
		if got := len(deletionRisks(base, tt.new, tt.total)) > 0; got != tt.risky {
			t.Errorf("%s: risky %v", tt.name, got)
		}
	}
	lower := with(func(s *config.Space) { s.MaxRepoSize = config.Bytes(1 << 40) })
	if len(deletionRisks(lower, with(func(s *config.Space) { s.MaxRepoSize = config.Bytes(2 << 40) }), 0)) != 0 {
		t.Error("a higher limit is not a risk")
	}
}

const snapshotsJSON = `{"snapshots": [
 {"job": "old-photos", "time": "2026-03-01T10:00:00Z"},
 {"job": "Documents", "time": "2026-03-02T10:00:00Z"},
 {"job": "old-photos", "time": "2026-05-03T10:00:00Z"},
 {"job": "", "time": "2026-05-04T10:00:00Z"},
 {"job": "work", "time": "2026-02-01T10:00:00Z"}
]}`

func TestJobsRemoved(t *testing.T) {
	c := newConfigFixture(t)
	c.cli.results["snapshots --json"] = snapshotsJSON
	r := c.call(t, `{"id":1,"call":"jobs.removed"}`)
	want := `{"jobs":[{"name":"old-photos","versions":2,"newest":"2026-05-03T10:00:00Z"},{"name":"work","versions":1,"newest":"2026-02-01T10:00:00Z"}]}`
	if r.Error != nil || string(r.Result) != want {
		t.Errorf("reply %+v %s", r.Error, r.Result)
	}
}

func TestJobsDelete(t *testing.T) {
	c := newConfigFixture(t)
	c.cli.results["forget-job --json old-photos --dry-run"] = `{"job": "old-photos", "snapshots": [{}, {}], "pinned": [{}], "estimated_freed_bytes": 300}`
	r := c.send(t, "jobs.deletePreview", map[string]any{"name": "old-photos"})
	if r.Error != nil || string(r.Result) != `{"versions":2,"pinned":1,"freedBytes":300}` {
		t.Errorf("preview %+v %s", r.Error, r.Result)
	}

	if r := c.send(t, "jobs.delete", map[string]any{"name": "documents", "confirm": "documents"}); r.Error == nil || len(c.asked) != 0 {
		t.Errorf("deleted a configured job: %+v", r.Error)
	}
	if r := c.send(t, "jobs.delete", map[string]any{"name": "old-photos", "confirm": "Old-photos"}); r.Error == nil || r.Error.Fields["confirm"] == "" {
		t.Errorf("wrong confirmation: %+v", r.Error)
	}
	if r := c.send(t, "jobs.delete", map[string]any{"name": "old-photos", "confirm": "old-photos"}); r.Error == nil || r.Error.Code != CodeCancelled || len(c.asked) != 1 {
		t.Errorf("without native confirmation: %+v", r.Error)
	}
	del := "forget-job --json old-photos --confirm old-photos"
	if slices.Contains(c.cli.calls, del) {
		t.Fatal("deleted without confirmation")
	}

	// During a backup it says so before asking.
	c.cli.results["status --json --no-snapshots"] = `{"running": true}`
	if r := c.send(t, "jobs.delete", map[string]any{"name": "old-photos", "confirm": "old-photos"}); r.Error == nil || r.Error.Code != CodeLocked || len(c.asked) != 1 {
		t.Errorf("during a backup: %+v, asked %d times", r.Error, len(c.asked))
	}
	c.cli.results["status --json --no-snapshots"] = `{"running": false}`

	c.confirm = true
	c.cli.results[del] = `{"job": "old-photos", "forgotten": 2, "pinned_kept": 1, "freed_bytes": 250}`
	c.cli.emits = map[string][]string{del: {`{"phase":"forget","forgotten":0,"total":2}`, `{"phase":"prune","forgotten":2,"total":2}`}}
	r = c.send(t, "jobs.delete", map[string]any{"name": "old-photos", "confirm": "old-photos"})
	if r.Error != nil || string(r.Result) != `{"deleted":2,"pinnedKept":1,"freedBytes":250}` {
		t.Fatalf("delete %+v %s", r.Error, r.Result)
	}
	if len(c.events) != 2 || c.events[1].Event != "delete" {
		t.Errorf("events %+v", c.events)
	}
	for _, bad := range []string{"--dry-run", "a b", ""} {
		if r := c.send(t, "jobs.delete", map[string]any{"name": bad, "confirm": bad}); r.Error == nil || r.Error.Code != CodeInvalidArgument {
			t.Errorf("name %q: %+v", bad, r.Error)
		}
	}
}

func TestHoldRelease(t *testing.T) {
	c := newConfigFixture(t)
	if r := c.send(t, "hold.release", map[string]any{"force": true}); r.Error == nil || r.Error.Code != CodeInvalidArgument {
		t.Errorf("unknown argument: %+v", r.Error)
	}
	release := "release-hold --json"
	c.cli.results["status --json --no-snapshots"] = `{"running": true}`
	if r := c.send(t, "hold.release", nil); r.Error == nil || r.Error.Code != CodeLocked || len(c.asked) != 0 {
		t.Errorf("during a backup: %+v, asked %d times", r.Error, len(c.asked))
	}
	c.cli.results["status --json --no-snapshots"] = `{"running": false}`
	if r := c.send(t, "hold.release", nil); r.Error == nil || r.Error.Code != CodeCancelled || len(c.asked) != 1 ||
		!strings.Contains(c.asked[0], "delete old versions again") {
		t.Errorf("without confirmation: %+v, asked %q", r.Error, c.asked)
	}
	if slices.Contains(c.cli.calls, release) {
		t.Fatal("released without confirmation")
	}
	c.confirm = true
	c.cli.results[release] = `{"hold": {"job": "documents"}, "released": true}`
	if r := c.send(t, "hold.release", nil); r.Error != nil || string(r.Result) != `{"released":true}` {
		t.Fatalf("release %+v %s", r.Error, r.Result)
	}
}
