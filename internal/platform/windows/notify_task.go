package windows

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

// NotifyTaskName is the scheduled task that shows Windows notifications in
// the session of the signed-in user (DESIGN.md §3.11).
const NotifyTaskName = `\Ouroboros\Notify`

// usersSID is BUILTIN\Users: a task for this group runs in the session of
// every signed-in member, with that user's rights.
const usersSID = "S-1-5-32-545"

// NotifyTaskSpec describes the notification task.
type NotifyTaskSpec struct {
	Command     string // absolute path of ouroboros-notify.exe
	Arguments   string // already quoted
	Description string
	// EventSource, if set, also starts the task when that Event Log source
	// writes EventID to the Application log.
	EventSource string
	EventID     int
}

type notifyDocument struct {
	XMLName      xml.Name         `xml:"Task"`
	Version      string           `xml:"version,attr"`
	Xmlns        string           `xml:"xmlns,attr"`
	Registration taskRegistration `xml:"RegistrationInfo"`
	Triggers     notifyTriggers   `xml:"Triggers"`
	Principals   groupPrincipals  `xml:"Principals"`
	Settings     taskSettings     `xml:"Settings"`
	Actions      taskActions      `xml:"Actions"`
}

type notifyTriggers struct {
	Logon    logonTrigger    `xml:"LogonTrigger"`
	Calendar calendarTrigger `xml:"CalendarTrigger"`
	Event    *eventTrigger   `xml:"EventTrigger,omitempty"`
}

type logonTrigger struct {
	Enabled bool   `xml:"Enabled"`
	Delay   string `xml:"Delay"`
}

type calendarTrigger struct {
	StartBoundary string        `xml:"StartBoundary"`
	Enabled       bool          `xml:"Enabled"`
	ScheduleByDay scheduleByDay `xml:"ScheduleByDay"`
}

type scheduleByDay struct {
	DaysInterval int `xml:"DaysInterval"`
}

type eventTrigger struct {
	Enabled      bool   `xml:"Enabled"`
	Subscription string `xml:"Subscription"`
}

type groupPrincipals struct {
	Principal groupPrincipal `xml:"Principal"`
}

type groupPrincipal struct {
	ID       string `xml:"id,attr"`
	GroupID  string `xml:"GroupId"`
	RunLevel string `xml:"RunLevel"`
}

// NotifyTaskXML returns the notification task definition as the UTF-16
// document that schtasks /Create /XML expects.
func NotifyTaskXML(spec NotifyTaskSpec) ([]byte, error) {
	doc, err := notifyTaskXMLUTF8(spec)
	if err != nil {
		return nil, err
	}
	return encodeUTF16LE(strings.Replace(string(doc), `encoding="UTF-8"`, `encoding="UTF-16"`, 1)), nil
}

func notifyTaskXMLUTF8(spec NotifyTaskSpec) ([]byte, error) {
	if spec.Command == "" {
		return nil, errors.New("task command not set")
	}
	doc := notifyDocument{
		Version:      "1.2",
		Xmlns:        "http://schemas.microsoft.com/windows/2004/02/mit/task",
		Registration: taskRegistration{Description: spec.Description, URI: NotifyTaskName},
		Triggers: notifyTriggers{
			// After signing in, the scheduled run has time to catch up
			// first, so a computer that was off is not reported as silent.
			Logon: logonTrigger{Enabled: true, Delay: "PT10M"},
			// Problems still in force are repeated once a day; the start
			// date is in the past so the first one is today.
			Calendar: calendarTrigger{StartBoundary: "2026-01-01T18:00:00", Enabled: true, ScheduleByDay: scheduleByDay{DaysInterval: 1}},
		},
		Principals: groupPrincipals{Principal: groupPrincipal{ID: "Users", GroupID: usersSID, RunLevel: "LeastPrivilege"}},
		Settings: taskSettings{
			MultipleInstancesPolicy: "IgnoreNew",
			AllowHardTerminate:      true,
			// A daily check missed while the computer was off runs later.
			StartWhenAvailable: true,
			AllowStartOnDemand: true,
			Enabled:            true,
			ExecutionTimeLimit: "PT5M",
			Priority:           7,
		},
		Actions: taskActions{Context: "Users", Exec: taskExec{Command: spec.Command, Arguments: spec.Arguments}},
	}
	if spec.EventSource != "" {
		if strings.ContainsAny(spec.EventSource, `'"<>&`) {
			return nil, fmt.Errorf("event source %q cannot be used in a query", spec.EventSource)
		}
		doc.Triggers.Event = &eventTrigger{Enabled: true, Subscription: fmt.Sprintf(
			`<QueryList><Query Id="0" Path="Application"><Select Path="Application">*[System[Provider[@Name='%s'] and EventID=%d]]</Select></Query></QueryList>`,
			spec.EventSource, spec.EventID)}
	}
	out, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(`<?xml version="1.0" encoding="UTF-8"?>`+"\n"), out...), nil
}
