package notice

import (
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/state"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return now.Add(-d) }

func testConfig() *config.Config {
	cfg := config.Default()
	cfg.Jobs = []config.Job{
		{Name: "docs", Interval: config.Duration(6 * time.Hour)},
		{Name: "photos", Interval: config.Duration(7 * 24 * time.Hour)},
	}
	return &cfg
}

func kinds(as []Alert) string {
	var s []string
	for _, a := range as {
		s = append(s, a.ID())
	}
	return strings.Join(s, " ")
}

func TestCompute(t *testing.T) {
	h := time.Hour
	tests := []struct {
		name    string
		jobs    map[string]state.JobState
		history []state.Record
		hold    *state.Hold
		check   time.Time
		want    string
	}{
		{name: "all fine", jobs: map[string]state.JobState{
			"docs":   {LastAttempt: ago(h), LastSuccess: ago(h)},
			"photos": {LastAttempt: ago(6 * 24 * h), LastSuccess: ago(6 * 24 * h)},
		}},
		{name: "never ran", want: ""},
		{name: "failing for less than a day", jobs: map[string]state.JobState{
			"docs":   {LastAttempt: ago(h), LastSuccess: ago(20 * h), LastError: "x"},
			"photos": {LastAttempt: ago(h), LastSuccess: ago(h)},
		}},
		{name: "failing for more than a day", jobs: map[string]state.JobState{
			"docs":   {LastAttempt: ago(h), LastSuccess: ago(25 * h), LastError: "x"},
			"photos": {LastAttempt: ago(h), LastSuccess: ago(h)},
		}, want: "failing:docs"},
		{name: "stale after three intervals, at least a day", jobs: map[string]state.JobState{
			"docs":   {LastAttempt: ago(23 * h), LastSuccess: ago(23 * h)},
			"photos": {LastAttempt: ago(22 * 24 * h), LastSuccess: ago(22 * 24 * h)},
		}, want: "stale:photos"},
		{name: "drive unplugged: no attempt for a day", jobs: map[string]state.JobState{
			"docs":   {LastAttempt: ago(25 * h), LastSuccess: ago(25 * h)},
			"photos": {LastAttempt: ago(h), LastSuccess: ago(h)},
		}, want: "stale:docs"},
		{name: "never succeeded", jobs: map[string]state.JobState{
			"docs": {LastAttempt: ago(h), LastError: "x"},
		}, history: []state.Record{
			{Time: ago(30 * h), Kind: state.KindBackup, Job: "docs"},
			{Time: ago(h), Kind: state.KindBackup, Job: "docs"},
			{Time: ago(h), Kind: state.KindBackup, Job: "photos", OK: true},
		}, want: "failing:docs"},
		{name: "hold and check", jobs: map[string]state.JobState{
			"docs":   {LastAttempt: ago(h), LastSuccess: ago(h)},
			"photos": {LastAttempt: ago(h), LastSuccess: ago(h)},
		}, hold: &state.Hold{Job: "docs", Since: time.Unix(1000, 0)}, check: ago(h), want: "hold:docs:1000 check_failed:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := state.State{Jobs: tt.jobs, Hold: tt.hold, CheckFailed: tt.check}
			if st.Jobs == nil {
				st.Jobs = map[string]state.JobState{}
			}
			got := Compute(testConfig(), st, tt.history, now)
			if kinds(got) != tt.want {
				t.Errorf("alerts %q, want %q", kinds(got), tt.want)
			}
			if got == nil {
				t.Error("nil alerts: the file would say null")
			}
		})
	}
}

func TestComputeNeverSucceeded(t *testing.T) {
	st := state.State{Jobs: map[string]state.JobState{"docs": {LastAttempt: ago(time.Hour), LastError: "x"}}}
	got := Compute(testConfig(), st, []state.Record{{Time: ago(30 * time.Hour), Kind: state.KindBackup, Job: "docs"}}, now)
	if len(got) != 1 || !got[0].Never || !got[0].Since.Equal(ago(30*time.Hour)) {
		t.Errorf("alerts %+v", got)
	}
}

func TestUpdate(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(Path(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read before writing: %v", err)
	}
	hold := Alert{Kind: KindHold, Job: "docs", Since: ago(time.Hour)}
	changed, err := Update(dir, func(f *File) { f.Written = now; f.Alerts = []Alert{hold} })
	if err != nil || !changed {
		t.Fatalf("first update: %v %v", changed, err)
	}
	changed, err = Update(dir, func(f *File) { f.Written = now.Add(time.Minute); f.Alerts = []Alert{hold} })
	if err != nil || changed {
		t.Fatalf("same alerts: %v %v", changed, err)
	}
	changed, err = Update(dir, func(f *File) { f.PausedSince = now })
	if err != nil || !changed {
		t.Fatalf("pause: %v %v", changed, err)
	}
	f, err := Read(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Written.Equal(now.Add(time.Minute)) || !f.PausedSince.Equal(now) || len(f.Alerts) != 1 || f.Alerts[0].ID() != hold.ID() {
		t.Errorf("file %+v", f)
	}
	changed, err = Update(dir, func(f *File) { f.Alerts = nil })
	if err != nil || !changed {
		t.Fatalf("cleared: %v %v", changed, err)
	}
}

func TestCurrent(t *testing.T) {
	failing := Alert{Kind: KindFailing, Job: "docs", Since: ago(48 * time.Hour)}
	hold := Alert{Kind: KindHold, Job: "docs", Since: ago(time.Hour)}
	tests := []struct {
		name   string
		f      File
		uptime time.Duration
		want   string
	}{
		{"fresh", File{Written: ago(time.Hour), Alerts: []Alert{failing}}, 10 * time.Hour, "failing:docs"},
		{"silent", File{Written: ago(3 * 24 * time.Hour)}, 2 * time.Hour, "silent:"},
		{"silent but just started", File{Written: ago(3 * 24 * time.Hour)}, 10 * time.Minute, ""},
		{"paused recently", File{Written: ago(3 * 24 * time.Hour), PausedSince: ago(3 * 24 * time.Hour), Alerts: []Alert{failing, hold}}, 2 * time.Hour,
			"hold:docs:" + strconv.FormatInt(hold.Since.Unix(), 10)},
		{"paused long ago", File{Written: ago(9 * 24 * time.Hour), PausedSince: ago(8 * 24 * time.Hour)}, 2 * time.Hour, "paused:"},
	}
	for _, tt := range tests {
		if got := kinds(Current(tt.f, now, tt.uptime)); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestDue(t *testing.T) {
	a := Alert{Kind: KindFailing, Job: "docs"}
	b := Alert{Kind: KindStale, Job: "photos"}
	shown := map[string]time.Time{
		a.ID():         ago(2 * time.Hour),
		"stale:gone":   ago(time.Hour),
		"failing:late": now.Add(time.Hour),
	}
	due, keep := Due([]Alert{a, b}, shown, now)
	if kinds(due) != "stale:photos" {
		t.Errorf("due %q", kinds(due))
	}
	if len(keep) != 2 || !keep[a.ID()].Equal(ago(2*time.Hour)) || !keep[b.ID()].Equal(now) {
		t.Errorf("keep %v", keep)
	}
	due, _ = Due([]Alert{a}, map[string]time.Time{a.ID(): ago(21 * time.Hour)}, now)
	if len(due) != 1 {
		t.Error("not repeated after a day")
	}
	// A clock set back must not silence an alert for good.
	due, _ = Due([]Alert{a}, map[string]time.Time{a.ID(): now.Add(48 * time.Hour)}, now)
	if len(due) != 1 {
		t.Error("silenced by a time in the future")
	}
}

func TestMessage(t *testing.T) {
	hold := Alert{Kind: KindHold, Job: "Documents", Since: ago(2 * time.Hour)}
	failing := Alert{Kind: KindFailing, Job: "Photos", Since: ago(50 * time.Hour)}
	stale := Alert{Kind: KindStale, Job: "Photos", Since: ago(50 * time.Hour)}
	title, body := Message([]Alert{failing, hold, stale}, now)
	if title != "Documents changed far more than usual" || !strings.Contains(body, "And 2 more problems.") || !strings.HasSuffix(body, "Open Ouroboros for details.") {
		t.Errorf("%q / %q", title, body)
	}
	title, body = Message([]Alert{stale}, now)
	if !strings.HasPrefix(title, "Photos has not been backed up since ") || !strings.Contains(body, "backup drive connected") {
		t.Errorf("%q / %q", title, body)
	}
	if title, body := Message(nil, now); title != "" || body != "" {
		t.Errorf("no alerts: %q %q", title, body)
	}
}

func TestDay(t *testing.T) {
	loc := time.Local
	n := time.Date(2026, 12, 8, 12, 0, 0, 0, loc)
	tests := []struct {
		t    time.Time
		want string
	}{
		{time.Date(2026, 12, 8, 9, 5, 0, 0, loc), "today 09:05"},
		{time.Date(2026, 12, 7, 23, 0, 0, 0, loc), "yesterday"},
		{time.Date(2026, 11, 2, 9, 0, 0, 0, loc), "2 November"},
		{time.Date(2025, 12, 31, 9, 0, 0, 0, loc), "31 December 2025"},
	}
	for _, tt := range tests {
		if got := Day(tt.t, n); got != tt.want {
			t.Errorf("Day(%v) = %q, want %q", tt.t, got, tt.want)
		}
	}
}
