package gui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// setupFixture is a bridge whose drives, suggested folders and folder
// picker point into a temporary folder, with a fake installer.
type setupFixture struct {
	*fixture
	root     string
	needed   bool
	installs int
	written  [][]string
	failNext map[string]error
	pick     string
}

const testConfig = `C:\ProgramData\Ouroboros\ouroboros.toml`

func newSetupFixture(t *testing.T) *setupFixture {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"Documents", "Pictures", "Projects", "not empty"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "not empty", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &setupFixture{fixture: newFixture(), root: root, needed: true, failNext: map[string]error{}}
	s.bridge = NewBridge(Deps{
		CLI:  s.cli,
		Info: func() (AppInfo, error) { return AppInfo{}, nil },
		PickFolder: func(context.Context, string) (string, error) {
			return s.pick, nil
		},
		Emit: func(e Event) { s.events = append(s.events, e) },
		Drives: func() ([]Drive, error) {
			return []Drive{{Letter: strings.ToUpper(root[:2]), Size: 100, Free: 50}}, nil
		},
		Suggested: func() (Suggested, error) {
			return Suggested{Profile: root, Folders: []Folder{
				{"Documents", filepath.Join(root, "Documents")},
				{"Pictures", filepath.Join(root, "Pictures")},
			}}, nil
		},
		Setup: SetupDeps{
			Needed: func() (bool, error) { return s.needed, nil },
			Install: func(context.Context) error {
				if err := s.failNext["install"]; err != nil {
					delete(s.failNext, "install")
					return err
				}
				s.installs++
				return nil
			},
			WriteConfig: func(repo string, sources []string) error {
				s.written = append(s.written, append([]string{repo}, sources...))
				return nil
			},
			ConfigPath: testConfig,
		},
	})
	return s
}

// offerAll runs the calls a page makes before setup.run and picks repo.
func (s *setupFixture) offerAll(t *testing.T, picked ...string) {
	t.Helper()
	s.call(t, `{"id":1,"call":"setup.drives"}`)
	s.call(t, `{"id":2,"call":"setup.suggestedFolders"}`)
	for _, p := range picked {
		s.pick = p
		if r := s.call(t, `{"id":3,"call":"dialog.pickFolder"}`); r.Error != nil {
			t.Fatal(r.Error)
		}
	}
}

func (s *setupFixture) run(t *testing.T, repo string, sources []string, password *string) gotReply {
	t.Helper()
	a := map[string]any{"repository": repo, "sources": sources}
	if password != nil {
		a["password"] = *password
	}
	b, err := json.Marshal(map[string]any{"id": 9, "call": "setup.run", "args": a})
	if err != nil {
		t.Fatal(err)
	}
	return s.call(t, string(b))
}

func (s *setupFixture) setupEvents() []string {
	var out []string
	for _, e := range s.events {
		if e.Event == "setup" {
			ev := e.Data.(setupEvent)
			out = append(out, ev.Step+" "+ev.State)
		}
	}
	return out
}

func ptr(s string) *string { return &s }

func TestSetupRun(t *testing.T) {
	s := newSetupFixture(t)
	repo := filepath.Join(s.root, "Backups", "Ouroboros")
	s.offerAll(t, repo)
	sources := []string{filepath.Join(s.root, "Documents"), filepath.Join(s.root, "Pictures")}

	r := s.run(t, repo, sources, ptr("correct horse"))
	if r.Error != nil || string(r.Result) != `{"started":true}` {
		t.Fatalf("reply %+v %s", r.Error, r.Result)
	}
	if s.installs != 1 || len(s.written) != 1 || !slices.Equal(s.written[0], append([]string{repo}, sources...)) {
		t.Errorf("installs %d, written %q", s.installs, s.written)
	}
	init := "init --json --config " + testConfig + " --password-stdin"
	wantCalls := []string{init, "install --json --config " + testConfig}
	if !slices.Equal(s.cli.calls, wantCalls) {
		t.Errorf("calls %q, want %q", s.cli.calls, wantCalls)
	}
	if s.cli.stdin[init] != "correct horse\n" {
		t.Errorf("init read %q", s.cli.stdin[init])
	}
	if !slices.Equal(s.cli.started, []string{"run --json --force --config " + testConfig}) {
		t.Errorf("started %q", s.cli.started)
	}
	for _, c := range append(s.cli.calls, s.cli.started...) {
		if strings.Contains(c, "correct horse") {
			t.Errorf("the password is in the arguments: %s", c)
		}
	}
	b, _ := json.Marshal(s.events)
	if strings.Contains(string(b), "correct horse") {
		t.Error("the password is in an event")
	}
	want := []string{"install running", "install done", "storage running", "storage done",
		"schedule running", "schedule done", "backup running"}
	if got := s.setupEvents(); !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
	s.cli.done(json.RawMessage(`{"jobs":[]}`), nil)
	if got := s.setupEvents(); got[len(got)-1] != "backup done" {
		t.Errorf("after the backup: %q", got)
	}
	if last := s.events[len(s.events)-1]; last.Event != "backup" {
		t.Errorf("last event %+v", last)
	}
}

func TestSetupRunAlreadySetUp(t *testing.T) {
	s := newSetupFixture(t)
	s.needed = false
	repo := filepath.Join(s.root, "Backups")
	s.offerAll(t, repo)
	r := s.run(t, repo, []string{filepath.Join(s.root, "Documents")}, ptr("correct horse"))
	if r.Error == nil || !strings.Contains(r.Error.Message, "already set up") {
		t.Fatalf("reply %+v", r.Error)
	}
	if s.installs != 0 || len(s.written) != 0 || len(s.cli.calls) != 0 {
		t.Errorf("something ran: %d %q %q", s.installs, s.written, s.cli.calls)
	}
}

func TestSetupRunTryAgain(t *testing.T) {
	s := newSetupFixture(t)
	repo := filepath.Join(s.root, "Backups")
	s.offerAll(t, repo)
	sources := []string{filepath.Join(s.root, "Documents")}
	init := "init --json --config " + testConfig + " --password-stdin"
	task := "install --json --config " + testConfig

	s.cli.errs[init] = &CLIError{Code: "failed", Message: "restic failed"}
	r := s.run(t, repo, sources, ptr("correct horse"))
	if r.Error == nil || r.Error.Message != "restic failed" {
		t.Fatalf("reply %+v", r.Error)
	}
	if got := s.setupEvents(); got[len(got)-1] != "storage failed" {
		t.Errorf("events %q", got)
	}

	// The machine is set up by this window from now on, which must not
	// stop it from finishing.
	s.needed = false
	delete(s.cli.errs, init)
	s.cli.errs[task] = &CLIError{Code: "failed", Message: "task failed"}
	if r := s.run(t, repo, sources, nil); r.Error == nil || r.Error.Fields["password"] == "" {
		t.Fatalf("no password before the storage exists: %+v", r.Error)
	}
	if r := s.run(t, repo, sources, ptr("correct horse")); r.Error == nil || r.Error.Message != "task failed" {
		t.Fatalf("reply %+v", r.Error)
	}
	if s.installs != 1 || len(s.written) != 2 {
		t.Errorf("installs %d, configurations written %d", s.installs, len(s.written))
	}

	// The storage exists: the same answers, without the password.
	if r := s.run(t, repo, []string{filepath.Join(s.root, "Pictures")}, nil); r.Error == nil || r.Error.Code != CodeInvalidArgument {
		t.Errorf("changed sources accepted: %+v", r.Error)
	}
	delete(s.cli.errs, task)
	if r := s.run(t, strings.ToUpper(repo), sources, nil); r.Error != nil {
		t.Fatalf("reply %+v", r.Error)
	}
	// Once failed, once succeeded, never again.
	if n := len(slices.DeleteFunc(slices.Clone(s.cli.calls), func(c string) bool { return c != init })); n != 2 {
		t.Errorf("init ran %d times: %q", n, s.cli.calls)
	}
	if len(s.cli.started) != 1 {
		t.Errorf("started %q", s.cli.started)
	}
}

func TestSetupRunInstallFails(t *testing.T) {
	s := newSetupFixture(t)
	repo := filepath.Join(s.root, "Backups")
	s.offerAll(t, repo)
	s.failNext["install"] = errors.New("disk full")
	r := s.run(t, repo, []string{filepath.Join(s.root, "Documents")}, ptr("correct horse"))
	if r.Error == nil || r.Error.Message != "disk full" || len(s.written) != 0 || len(s.cli.calls) != 0 {
		t.Fatalf("reply %+v, written %q, calls %q", r.Error, s.written, s.cli.calls)
	}
	if r := s.run(t, repo, []string{filepath.Join(s.root, "Documents")}, ptr("correct horse")); r.Error != nil {
		t.Fatalf("second attempt: %+v", r.Error)
	}
}

func TestSetupRunChecks(t *testing.T) {
	s := newSetupFixture(t)
	root := s.root
	repo := filepath.Join(root, "Backups")
	docs := filepath.Join(root, "Documents")
	pics := filepath.Join(root, "Pictures")
	notPicked := filepath.Join(root, "Projects")
	inside := filepath.Join(repo, "inside")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(inside); err != nil {
		t.Fatal(err)
	}
	s.offerAll(t, repo, filepath.Join(root, "not empty"), filepath.Join(root, "a file"),
		filepath.Join(docs, "Ouroboros"), filepath.Join(root, "gone"), `Z:\Ouroboros`, root+`\`)

	tests := []struct {
		name     string
		repo     string
		sources  []string
		password *string
		field    string
	}{
		{"repository not offered", filepath.Join(root, "Elsewhere"), []string{docs}, ptr("correct horse"), "repository"},
		{"repository not empty", filepath.Join(root, "not empty"), []string{docs}, ptr("correct horse"), "repository"},
		{"repository is a file", filepath.Join(root, "a file"), []string{docs}, ptr("correct horse"), "repository"},
		{"repository on another drive", `Z:\Ouroboros`, []string{docs}, ptr("correct horse"), "repository"},
		{"repository relative", `Backups`, []string{docs}, ptr("correct horse"), "repository"},
		{"repository inside a source", filepath.Join(docs, "Ouroboros"), []string{docs}, ptr("correct horse"), "sources"},
		{"source inside the repository", root + `\`, []string{docs}, ptr("correct horse"), "sources"},
		{"no sources", repo, []string{}, ptr("correct horse"), "sources"},
		{"source not offered", repo, []string{notPicked}, ptr("correct horse"), "sources"},
		{"source missing", repo, []string{filepath.Join(root, "gone")}, ptr("correct horse"), "sources"},
		{"source twice", repo, []string{docs, strings.ToUpper(docs)}, ptr("correct horse"), "sources"},
		{"source relative", repo, []string{"Documents"}, ptr("correct horse"), "sources"},
		{"source with a control character", repo, []string{docs + "\x00"}, ptr("correct horse"), "sources"},
		{"no password", repo, []string{docs}, nil, "password"},
		{"short password", repo, []string{docs}, ptr("short"), "password"},
		{"password with spaces around", repo, []string{docs}, ptr(" correct horse"), "password"},
		{"password with a new line", repo, []string{docs}, ptr("correct\nhorse"), "password"},
		{"long password", repo, []string{docs}, ptr(strings.Repeat("x", maxPassword+1)), "password"},
	}
	for _, tt := range tests {
		r := s.run(t, tt.repo, tt.sources, tt.password)
		if r.Error == nil || r.Error.Code != CodeValidation || r.Error.Fields[tt.field] == "" {
			t.Errorf("%s: reply %+v, want a validation error on %s", tt.name, r.Error, tt.field)
		}
	}
	if s.installs != 0 || len(s.written) != 0 || len(s.cli.calls) != 0 {
		t.Errorf("something ran: %d %q %q", s.installs, s.written, s.cli.calls)
	}
	if r := s.run(t, repo, []string{docs, pics}, ptr("correct horse")); r.Error != nil {
		t.Errorf("valid answers refused: %+v", r.Error)
	}
}
