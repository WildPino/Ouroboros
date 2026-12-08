package windows

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestNotifyTaskXML(t *testing.T) {
	spec := NotifyTaskSpec{
		Command:     `C:\Program Files\Ouroboros\bin\ouroboros-notify.exe`,
		Arguments:   `--config "C:\ProgramData\Ouroboros\ouroboros.toml"`,
		Description: "Notifications <&>",
		EventSource: "Ouroboros",
		EventID:     100,
	}
	raw, err := notifyTaskXMLUTF8(spec)
	if err != nil {
		t.Fatal(err)
	}
	var doc notifyDocument
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	p := doc.Principals.Principal
	switch {
	case doc.Registration.URI != NotifyTaskName:
		t.Error("URI")
	case p.GroupID != usersSID || p.RunLevel != "LeastPrivilege":
		t.Errorf("principal %+v: must run as the signed-in user, without rights", p)
	case strings.Contains(string(raw), "<UserId>"):
		t.Error("a user principal would run in no session or as SYSTEM")
	case doc.Actions.Exec.Command != spec.Command || doc.Actions.Exec.Arguments != spec.Arguments:
		t.Errorf("action %+v", doc.Actions.Exec)
	case doc.Triggers.Event == nil || !strings.Contains(doc.Triggers.Event.Subscription, "Provider[@Name='Ouroboros'] and EventID=100"):
		t.Errorf("event trigger %+v", doc.Triggers.Event)
	case !doc.Triggers.Logon.Enabled || !doc.Triggers.Calendar.Enabled || doc.Triggers.Calendar.ScheduleByDay.DaysInterval != 1:
		t.Errorf("triggers %+v", doc.Triggers)
	case doc.Settings.ExecutionTimeLimit != "PT5M" || doc.Settings.DisallowStartIfOnBatteries || !doc.Settings.Enabled:
		t.Errorf("settings %+v", doc.Settings)
	}
	// The query is text inside the task document, escaped once.
	if !strings.Contains(string(raw), "&lt;QueryList&gt;") {
		t.Errorf("subscription not escaped:\n%s", raw)
	}

	spec.EventSource = ""
	raw, err = notifyTaskXMLUTF8(spec)
	if err != nil || strings.Contains(string(raw), "EventTrigger") {
		t.Errorf("without an event source: %v\n%s", err, raw)
	}
	spec.EventSource = "x' or 1=1"
	if _, err := notifyTaskXMLUTF8(spec); err == nil {
		t.Error("quote in the event source accepted")
	}
	if _, err := NotifyTaskXML(NotifyTaskSpec{}); err == nil {
		t.Error("no command accepted")
	}
}
