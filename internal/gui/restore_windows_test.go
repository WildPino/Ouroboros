package gui

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type restoreFixture struct {
	*fixture
	target  string
	opened  []string
	asked   []string
	confirm bool
}

func newRestoreFixture(t *testing.T) *restoreFixture {
	r := &restoreFixture{fixture: newFixture(), target: filepath.Join(t.TempDir(), "Restored 2026-11-25")}
	r.bridge.deps.Restore = RestoreDeps{
		DefaultTarget: func() (string, error) { return r.target, nil },
		OpenFolder:    func(p string) { r.opened = append(r.opened, p) },
	}
	r.bridge.deps.App.Confirm = func(_ context.Context, q string) bool {
		r.asked = append(r.asked, q)
		return r.confirm
	}
	return r
}

func (r *restoreFixture) send(t *testing.T, call string, a any) gotReply {
	t.Helper()
	b, err := json.Marshal(map[string]any{"id": 1, "call": call, "args": a})
	if err != nil {
		t.Fatal(err)
	}
	return r.call(t, string(b))
}

func TestRestoreToNewFolder(t *testing.T) {
	r := newRestoreFixture(t)
	want := "restore --json aaaa1111 --target " + r.target + ` --include C:\docs\a.txt --include C:\docs\taxes`
	r.cli.results[want] = `{"target":"x","files_restored":2}`
	if res := r.call(t, `{"id":1,"call":"restore.openFolder"}`); res.Error == nil {
		t.Error("opened a folder before any restore")
	}
	res := r.send(t, "restore.run", map[string]any{"snapshot": "aaaa1111", "paths": []string{`C:\docs\a.txt`, `C:\docs\taxes`}})
	if res.Error != nil || string(res.Result) != `{"target":"x","files_restored":2}` {
		t.Fatalf("reply %+v %s; calls %q", res.Error, res.Result, r.cli.calls)
	}
	if len(r.asked) != 0 {
		t.Errorf("asked %q", r.asked)
	}
	if res := r.call(t, `{"id":1,"call":"restore.openFolder"}`); res.Error != nil || len(r.opened) != 1 || r.opened[0] != r.target {
		t.Errorf("open folder: %+v, opened %q", res.Error, r.opened)
	}
}

func TestRestoreToChosenFolder(t *testing.T) {
	r := newRestoreFixture(t)
	chosen := t.TempDir()
	args := map[string]any{"snapshot": "aaaa1111", "paths": []string{`C:\docs\a.txt`}, "target": chosen}
	if res := r.send(t, "restore.run", args); res.Error == nil || res.Error.Code != CodeValidation || len(r.cli.calls) != 0 {
		t.Fatalf("a folder not chosen in the window: %+v", res.Error)
	}
	r.bridge.setup.offer(chosen)
	if res := r.send(t, "restore.run", args); res.Error != nil {
		t.Fatal(res.Error)
	}
	if want := "restore --json aaaa1111 --target " + chosen + ` --include C:\docs\a.txt`; r.cli.calls[0] != want {
		t.Errorf("call %q, want %q", r.cli.calls[0], want)
	}

	// A folder that is not empty is refused in the window's words.
	os.WriteFile(filepath.Join(chosen, "x.txt"), []byte("x"), 0o644)
	res := r.send(t, "restore.run", args)
	if res.Error == nil || res.Error.Code != CodeValidation || strings.Contains(res.Error.Message, "--") || len(r.cli.calls) != 1 {
		t.Errorf("folder not empty: %+v, calls %q", res.Error, r.cli.calls)
	}
}

func TestRestoreOverOriginalNeedsNativeConfirmation(t *testing.T) {
	r := newRestoreFixture(t)
	args := map[string]any{"snapshot": "aaaa1111", "paths": []string{`C:\docs\a.txt`, `D:\photos`}, "overOriginal": true}
	res := r.send(t, "restore.run", args)
	if res.Error == nil || res.Error.Code != CodeCancelled || len(r.cli.calls) != 0 || len(r.asked) != 1 ||
		!strings.Contains(r.asked[0], "Put 2 chosen files and folders back") {
		t.Fatalf("not confirmed: %+v, calls %q, asked %q", res.Error, r.cli.calls, r.asked)
	}
	r.confirm = true
	if res := r.send(t, "restore.run", args); res.Error != nil {
		t.Fatal(res.Error)
	}
	if want := `restore --json aaaa1111 --original --include C:\docs\a.txt --include D:\photos`; r.cli.calls[0] != want {
		t.Errorf("call %q, want %q", r.cli.calls[0], want)
	}
	if res := r.call(t, `{"id":1,"call":"restore.openFolder"}`); res.Error == nil {
		t.Error("a restore to the original place has no folder to open")
	}
	args["target"] = r.target
	if res := r.send(t, "restore.run", args); res.Error == nil || res.Error.Code != CodeInvalidArgument {
		t.Errorf("original place with a target: %+v", res.Error)
	}
}

func TestRestoreRunRejects(t *testing.T) {
	r := newRestoreFixture(t)
	for _, a := range []map[string]any{
		{"snapshot": "latest", "paths": []string{`C:\docs`}},
		{"snapshot": "aaaa1111", "paths": []string{}},
		{"snapshot": "aaaa1111", "paths": []string{`docs\a.txt`}},
		{"snapshot": "aaaa1111", "paths": []string{`C:\`}},
		{"snapshot": "aaaa1111", "paths": []string{`C:\docs`, `c:\DOCS\`}},
		{"snapshot": "aaaa1111", "paths": []string{"--target"}},
		{"snapshot": "aaaa1111", "paths": []string{`C:\docs`}, "extra": true},
	} {
		if res := r.send(t, "restore.run", a); res.Error == nil || res.Error.Code != CodeInvalidArgument {
			t.Errorf("%v: %+v", a, res.Error)
		}
	}
	if len(r.cli.calls) != 0 {
		t.Errorf("calls %q", r.cli.calls)
	}
}

// waitingCLI runs a restore that waits until it is stopped.
type waitingCLI struct {
	started chan struct{}
	once    sync.Once
}

func (w *waitingCLI) Run(ctx context.Context, _ []string, _ io.Reader, onEvent func(string, json.RawMessage)) (json.RawMessage, error) {
	onEvent("restore", json.RawMessage(`{"files_restored":3}`))
	w.once.Do(func() { close(w.started) })
	<-ctx.Done()
	return nil, ctx.Err()
}

func (w *waitingCLI) Start([]string, func(json.RawMessage, error)) error { return nil }

func TestRestoreCancel(t *testing.T) {
	r := newRestoreFixture(t)
	w := &waitingCLI{started: make(chan struct{})}
	r.bridge.deps.CLI = w
	var mu sync.Mutex
	var events []Event
	r.bridge.deps.Emit = func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
	}
	if res := r.call(t, `{"id":1,"call":"restore.cancel"}`); res.Error != nil || string(res.Result) != `{"stopped":false}` {
		t.Errorf("cancel without a restore: %+v %s", res.Error, res.Result)
	}

	done := make(chan gotReply, 1)
	go func() {
		out, _ := r.bridge.Handle(context.Background(), `{"id":2,"call":"restore.run","args":{"snapshot":"aaaa1111","paths":["C:\\docs"]}}`)
		var g gotReply
		json.Unmarshal(out, &g)
		done <- g
	}()
	select {
	case <-w.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the restore did not start")
	}
	if res := r.send(t, "restore.run", map[string]any{"snapshot": "aaaa1111", "paths": []string{`C:\docs`}}); res.Error == nil {
		t.Error("a second restore started")
	}
	if res := r.call(t, `{"id":3,"call":"restore.cancel"}`); res.Error != nil || string(res.Result) != `{"stopped":true}` {
		t.Errorf("cancel: %+v %s", res.Error, res.Result)
	}
	if !r.bridge.StopRestore(10 * time.Second) {
		t.Error("the restore was still running")
	}
	if res := r.call(t, `{"id":4,"call":"restore.openFolder"}`); res.Error != nil || len(r.opened) != 1 || r.opened[0] != r.target {
		t.Errorf("open the stopped restore's folder: %+v, opened %q", res.Error, r.opened)
	}
	select {
	case g := <-done:
		if g.Error == nil || g.Error.Code != CodeCancelled {
			t.Errorf("stopped restore: %+v", g.Error)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the restore did not stop")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 || events[0].Event != "restore" {
		t.Errorf("events %+v", events)
	}
}

func TestStopRestoreWithoutRestore(t *testing.T) {
	if !newRestoreFixture(t).bridge.StopRestore(time.Millisecond) {
		t.Error("nothing was running")
	}
}

func TestNewFolderName(t *testing.T) {
	dir := t.TempDir()
	if p, err := newFolderName(dir, "Restored 2026-11-25"); err != nil || p != filepath.Join(dir, "Restored 2026-11-25") {
		t.Fatalf("%s %v", p, err)
	}
	os.Mkdir(filepath.Join(dir, "Restored 2026-11-25"), 0o755)
	os.Mkdir(filepath.Join(dir, "Restored 2026-11-25 (2)"), 0o755)
	if p, err := newFolderName(dir, "Restored 2026-11-25"); err != nil || p != filepath.Join(dir, "Restored 2026-11-25 (3)") {
		t.Fatalf("%s %v", p, err)
	}
}
