package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/WildPino/ouroboros/internal/config"
)

// Drive is one entry of setup.drives.
type Drive struct {
	// Letter is the drive letter with its colon, such as "E:".
	Letter    string `json:"letter"`
	Label     string `json:"label"`
	Size      uint64 `json:"size"`
	Free      uint64 `json:"free"`
	System    bool   `json:"system"`
	Removable bool   `json:"removable"`
}

// Folder is a suggested folder to back up.
type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Suggested is the result of setup.suggestedFolders: the profile folders of
// the user of the desktop (docs/DESIGN.md §12.8, question 5).
type Suggested struct {
	Folders []Folder `json:"folders"`
	// Profile is where the folder picker starts.
	Profile string `json:"profile"`
	// OwnAccount is true when the desktop's user could not be found and the
	// folders are those of the account the window runs as.
	OwnAccount bool `json:"ownAccount"`
}

// SetupDeps is what setup.run works with besides the command line.
type SetupDeps struct {
	// Needed reports whether the first setup may run.
	Needed func() (bool, error)
	// Install installs or updates the program, as "Ouroboros.exe install".
	Install func(ctx context.Context) error
	// WriteConfig writes the configuration of the first setup.
	WriteConfig func(repository string, sources []string) error
	// ConfigPath is the configuration file the command line is run with.
	ConfigPath string
}

// Steps of setup.run, in order, as its "setup" events name them.
const (
	StepInstall  = "install"
	StepStorage  = "storage"
	StepSchedule = "schedule"
	StepBackup   = "backup"
)

// Limits on what setup.run accepts.
const (
	maxSources = 100
	// minPassword and maxPassword match the command line's init.
	minPassword = 8
	maxPassword = 1024
)

// setupState is what the bridge remembers between calls: the folders it
// offered or the user picked, which are the only ones setup.run accepts
// (§12.3), and the steps of the first setup already done in this window, so
// "Try again" does not repeat them.
type setupState struct {
	mu      sync.Mutex
	offered map[string]bool
	running bool
	done    map[string]bool
	// repository and sources are fixed once the configuration is written.
	repository string
	sources    []string
}

func folderKey(p string) string {
	if len(p) > 3 {
		p = strings.TrimRight(p, `\`)
	}
	return strings.ToLower(p)
}

func (s *setupState) offer(paths ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.offered == nil {
		s.offered = map[string]bool{}
	}
	for _, p := range paths {
		if p != "" {
			s.offered[folderKey(p)] = true
		}
	}
}

func (s *setupState) wasOffered(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offered[folderKey(p)]
}

func (b *Bridge) setupDrives(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	drives, err := b.deps.Drives()
	if err != nil {
		return nil, err
	}
	for _, d := range drives {
		b.setup.offer(d.Letter + `\Ouroboros`)
	}
	return struct {
		Drives []Drive `json:"drives"`
	}{drives}, nil
}

func (b *Bridge) setupSuggested(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := args[noArgs](raw); err != nil {
		return nil, err
	}
	s, err := b.deps.Suggested()
	if err != nil {
		return nil, err
	}
	for _, f := range s.Folders {
		b.setup.offer(f.Path)
	}
	if s.Folders == nil {
		s.Folders = []Folder{}
	}
	return s, nil
}

type setupArgs struct {
	Repository string   `json:"repository"`
	Sources    []string `json:"sources"`
	Password   *string  `json:"password"`
}

// setupEvent is the data of a "setup" event.
type setupEvent struct {
	Step  string `json:"step"`
	State string `json:"state"`
	Error *Error `json:"error,omitempty"`
}

func (b *Bridge) emitSetup(step, state string, err error) {
	if b.deps.Emit == nil {
		return
	}
	ev := setupEvent{Step: step, State: state}
	if err != nil {
		ev.Error = toError(err)
	}
	b.deps.Emit(Event{Event: "setup", Data: ev})
}

// setupRun runs the first setup (docs/WIREFRAMES.md 1.4): install the
// program, write the configuration and create the repository, install the
// scheduled task, start the first backup. It returns once the backup has
// started; the backup goes on without the window. Steps done by an earlier
// call in this window are skipped. It refuses to run when the machine is
// already set up, and accepts only folders the window offered or the user
// picked in it.
func (b *Bridge) setupRun(ctx context.Context, raw json.RawMessage) (any, error) {
	a, err := args[setupArgs](raw)
	if err != nil {
		return nil, err
	}
	s := &b.setup
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil, &Error{Code: CodeFailed, Message: "Setup is already running."}
	}
	s.running = true
	if s.done == nil {
		s.done = map[string]bool{}
	}
	started := len(s.done) > 0
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	if !started {
		needed, err := b.deps.Setup.Needed()
		if err != nil {
			return nil, err
		}
		if !needed {
			return nil, &Error{Code: CodeFailed, Message: "Ouroboros is already set up on this computer."}
		}
	}
	if err := b.checkSetup(a); err != nil {
		return nil, err
	}

	if !b.stepDone(StepInstall) {
		b.emitSetup(StepInstall, "running", nil)
		if err := b.deps.Setup.Install(ctx); err != nil {
			b.emitSetup(StepInstall, "failed", err)
			return nil, err
		}
		b.finish(StepInstall)
	}
	cfg := b.deps.Setup.ConfigPath
	if !b.stepDone(StepStorage) {
		b.emitSetup(StepStorage, "running", nil)
		if err := b.createStorage(ctx, a); err != nil {
			b.emitSetup(StepStorage, "failed", err)
			return nil, err
		}
		s.mu.Lock()
		s.repository, s.sources = a.Repository, slices.Clone(a.Sources)
		s.mu.Unlock()
		b.finish(StepStorage)
	}
	if !b.stepDone(StepSchedule) {
		b.emitSetup(StepSchedule, "running", nil)
		if _, err := b.deps.CLI.Run(ctx, []string{"install", "--json", "--config", cfg}, nil, nil); err != nil {
			b.emitSetup(StepSchedule, "failed", err)
			return nil, err
		}
		b.finish(StepSchedule)
	}
	b.emitSetup(StepBackup, "running", nil)
	err = b.deps.CLI.Start([]string{"run", "--json", "--force", "--config", cfg}, func(data json.RawMessage, err error) {
		if err != nil {
			b.emitSetup(StepBackup, "failed", err)
		} else {
			b.finish(StepBackup)
		}
		b.emitBackup("", data, err)
	})
	if err != nil {
		b.emitSetup(StepBackup, "failed", err)
		return nil, err
	}
	return struct {
		Started bool `json:"started"`
	}{true}, nil
}

func (b *Bridge) stepDone(step string) bool {
	b.setup.mu.Lock()
	defer b.setup.mu.Unlock()
	return b.setup.done[step]
}

func (b *Bridge) finish(step string) {
	b.setup.mu.Lock()
	b.setup.done[step] = true
	b.setup.mu.Unlock()
	b.emitSetup(step, "done", nil)
}

// createStorage writes the configuration and creates the repository, with
// the password on the standard input of "init".
func (b *Bridge) createStorage(ctx context.Context, a setupArgs) error {
	if err := b.deps.Setup.WriteConfig(a.Repository, a.Sources); err != nil {
		return err
	}
	pw := make([]byte, 0, len(*a.Password)+1)
	pw = append(append(pw, *a.Password...), '\n')
	defer clear(pw)
	_, err := b.deps.CLI.Run(ctx, []string{"init", "--json", "--config", b.deps.Setup.ConfigPath, "--password-stdin"},
		bytes.NewReader(pw), nil)
	return err
}

// checkSetup validates the arguments of setup.run. Once the configuration
// is written they must stay the same, and the password is no longer used.
func (b *Bridge) checkSetup(a setupArgs) error {
	s := &b.setup
	s.mu.Lock()
	storage := s.done[StepStorage]
	repo, sources := s.repository, s.sources
	s.mu.Unlock()
	if storage {
		if !strings.EqualFold(a.Repository, repo) || !slices.EqualFunc(a.Sources, sources, strings.EqualFold) {
			return invalid("the backup folder and the folders to back up cannot change once the storage is created")
		}
		return nil
	}

	fields := map[string]string{}
	if msg := b.checkRepository(a.Repository); msg != "" {
		fields["repository"] = msg
	}
	if msg := b.checkFolders(a.Repository, a.Sources, nil); msg != "" {
		fields["sources"] = msg
	}
	if msg := checkPassword(a.Password); msg != "" {
		fields["password"] = msg
	}
	if len(fields) > 0 {
		return &Error{Code: CodeValidation, Message: "Some answers need to be changed.", Fields: fields}
	}
	return nil
}

func (b *Bridge) checkRepository(p string) string {
	if !isWindowsPath(p) || len(p) <= 3 {
		return "Choose a folder on one of the listed drives."
	}
	if !b.setup.wasOffered(p) {
		return "Choose the folder with the Change button."
	}
	drives, err := b.deps.Drives()
	if err != nil {
		return "The drives could not be listed: " + err.Error()
	}
	if !slices.ContainsFunc(drives, func(d Drive) bool { return strings.EqualFold(d.Letter, p[:2]) }) {
		return "Choose a folder on one of the listed drives."
	}
	fi, err := os.Stat(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return ""
	case err != nil:
		return "This folder cannot be read: " + err.Error()
	case !fi.IsDir():
		return "This is a file, not a folder."
	}
	entries, err := os.ReadDir(p)
	switch {
	case err != nil:
		return "This folder cannot be read: " + err.Error()
	case len(entries) > 0:
		return "This folder is not empty. Choose an empty or new folder."
	}
	return ""
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// checkFolders checks the folders to back up against the repository and the
// allowlist of docs/DESIGN.md §12.8 question 7. known, if set, accepts
// folders the job already has, which need not exist at the moment.
func (b *Bridge) checkFolders(repo string, sources []string, known func(string) bool) string {
	kept := func(p string) bool { return known != nil && known(p) }
	if len(sources) == 0 {
		return "Choose at least one folder to back up."
	}
	if len(sources) > maxSources {
		return fmt.Sprintf("Choose at most %d folders.", maxSources)
	}
	for i, p := range sources {
		switch {
		case !isWindowsPath(p):
			return "Every folder must be a full path such as C:\\Users\\name\\Documents."
		case !kept(p) && !b.setup.wasOffered(p):
			return p + " was not chosen in this window. Add it with \"Add a folder\"."
		case !kept(p) && !isDir(p):
			return p + " is not a folder that exists."
		case slices.ContainsFunc(sources[:i], func(q string) bool { return folderKey(q) == folderKey(p) }):
			return p + " is listed twice."
		case isWindowsPath(repo) && config.IsWithin(p, repo):
			return p + " is inside the backup folder."
		case isWindowsPath(repo) && config.IsWithin(repo, p):
			return "The backup folder is inside " + p + "."
		}
	}
	return ""
}

func checkPassword(p *string) string {
	switch {
	case p == nil || *p == "":
		return "Enter a password."
	case len(*p) < minPassword:
		return fmt.Sprintf("The password needs at least %d characters.", minPassword)
	case len(*p) > maxPassword:
		return fmt.Sprintf("The password can have at most %d characters.", maxPassword)
	case strings.TrimSpace(*p) != *p:
		return "The password cannot start or end with a space."
	case strings.ContainsFunc(*p, unicode.IsControl):
		return "The password cannot contain control characters."
	}
	return ""
}

// emitBackup sends the "backup" event of a run started by the window.
func (b *Bridge) emitBackup(job string, data json.RawMessage, err error) {
	if b.deps.Emit == nil {
		return
	}
	ev := struct {
		Job    string          `json:"job,omitempty"`
		Result json.RawMessage `json:"result,omitempty"`
		Error  *Error          `json:"error,omitempty"`
	}{Job: job, Result: data}
	if err != nil {
		ev.Error = toError(err)
	}
	b.deps.Emit(Event{Event: "backup", Data: ev})
}
