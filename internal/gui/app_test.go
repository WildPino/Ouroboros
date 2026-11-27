package gui

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type appFixture struct {
	*fixture
	info       AppInfo
	confirmed  bool
	asked      []string
	updates    int
	uninstalls []bool
}

func newAppFixture() *appFixture {
	a := &appFixture{fixture: newFixture(), info: AppInfo{Version: "v0.2.1", InstalledVersion: "0.2.0"}}
	a.bridge = NewBridge(Deps{
		CLI:  a.cli,
		Info: func() (AppInfo, error) { return a.info, nil },
		App: AppDeps{
			Update: func(context.Context) (ChangeResult, error) {
				a.updates++
				return ChangeResult{RestartNeeded: true}, nil
			},
			Uninstall: func(_ context.Context, removeData bool) (ChangeResult, error) {
				a.uninstalls = append(a.uninstalls, removeData)
				return ChangeResult{Notes: []string{"note"}}, nil
			},
			Confirm: func(_ context.Context, text string) bool {
				a.asked = append(a.asked, text)
				return a.confirmed
			},
		},
	})
	return a
}

func TestAppUpdate(t *testing.T) {
	a := newAppFixture()
	if r := a.call(t, `{"id":1,"call":"app.update"}`); r.Error == nil || a.updates != 0 {
		t.Fatalf("update without one available: %+v", r)
	}
	a.info.Update = UpdateAvailable
	r := a.call(t, `{"id":2,"call":"app.update","args":{}}`)
	if r.Error != nil || string(r.Result) != `{"restartNeeded":true,"notes":[]}` || a.updates != 1 {
		t.Errorf("reply %+v %s, updates %d", r.Error, r.Result, a.updates)
	}
	if r := a.call(t, `{"id":3,"call":"app.update","args":{"force":true}}`); r.Error == nil || r.Error.Code != CodeInvalidArgument {
		t.Errorf("extra argument: %+v", r.Error)
	}
}

func TestAppUninstallNeedsNativeConfirmation(t *testing.T) {
	a := newAppFixture()
	if r := a.call(t, `{"id":1,"call":"app.uninstall"}`); r.Error == nil || r.Error.Code != CodeInvalidArgument {
		t.Errorf("without removeConfig: %+v", r.Error)
	}
	r := a.call(t, `{"id":2,"call":"app.uninstall","args":{"removeConfig":true}}`)
	if r.Error == nil || r.Error.Code != CodeCancelled || len(a.uninstalls) != 0 {
		t.Fatalf("not confirmed: %+v, uninstalls %v", r.Error, a.uninstalls)
	}
	if len(a.asked) != 1 || !strings.Contains(a.asked[0], "saved password are removed") {
		t.Errorf("question %q", a.asked)
	}

	a.confirmed = true
	r = a.call(t, `{"id":3,"call":"app.uninstall","args":{"removeConfig":false}}`)
	if r.Error != nil || string(r.Result) != `{"restartNeeded":false,"notes":["note"]}` {
		t.Fatalf("reply %+v %s", r.Error, r.Result)
	}
	if len(a.uninstalls) != 1 || a.uninstalls[0] || strings.Contains(a.asked[1], "password") {
		t.Errorf("uninstalls %v, question %q", a.uninstalls, a.asked[1])
	}
}

func TestAppUninstallWithoutConfirmDialog(t *testing.T) {
	a := newAppFixture()
	a.bridge.deps.App.Confirm = nil
	r := a.call(t, `{"id":1,"call":"app.uninstall","args":{"removeConfig":false}}`)
	if r.Error == nil || len(a.uninstalls) != 0 {
		t.Errorf("uninstalled without a confirmation: %+v", r)
	}
	a.bridge.deps.App.Confirm = func(context.Context, string) bool { return true }
	a.bridge.deps.App.Uninstall = func(context.Context, bool) (ChangeResult, error) {
		return ChangeResult{}, errors.New("a backup is running")
	}
	if r := a.call(t, `{"id":2,"call":"app.uninstall","args":{"removeConfig":false}}`); r.Error == nil || r.Error.Message != "a backup is running" {
		t.Errorf("error %+v", r.Error)
	}
}
