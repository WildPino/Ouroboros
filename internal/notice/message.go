package notice

import (
	"fmt"
	"time"
)

// Message returns the title and text of one notification for the due
// alerts. Several alerts share one notification, led by the most serious.
func Message(due []Alert, now time.Time) (title, body string) {
	if len(due) == 0 {
		return "", ""
	}
	a := due[0]
	for _, x := range due[1:] {
		if rank(x.Kind) < rank(a.Kind) {
			a = x
		}
	}
	title, body = one(a, now)
	if n := len(due) - 1; n > 0 {
		more := "1 more problem"
		if n > 1 {
			more = fmt.Sprintf("%d more problems", n)
		}
		body += fmt.Sprintf(" And %s.", more)
	}
	return title, body + " Open Ouroboros for details."
}

// rank orders kinds by seriousness, lowest first.
func rank(k Kind) int {
	switch k {
	case KindHold:
		return 0
	case KindSilent:
		return 1
	case KindFailing:
		return 2
	case KindStale:
		return 3
	case KindPaused:
		return 4
	default:
		return 5
	}
}

func one(a Alert, now time.Time) (title, body string) {
	day := Day(a.Since, now)
	switch a.Kind {
	case KindHold:
		return a.Job + " changed far more than usual",
			"Old versions are no longer deleted until you check. If you did not expect the change, your files may be damaged or encrypted: restore them from a version made before " + day + "."
	case KindFailing:
		if a.Never {
			return a.Job + " has never been backed up", "Every attempt since " + day + " failed."
		}
		return a.Job + " has not been backed up since " + day, "The backups fail."
	case KindStale:
		if a.Never {
			return a.Job + " has never been backed up", "Nothing ran since " + day + ". Is the backup drive connected?"
		}
		return a.Job + " has not been backed up since " + day, "Is the backup drive connected?"
	case KindCheckFailed:
		return "The backup check found problems", "The check of " + day + " failed."
	case KindPaused:
		return "Automatic backups are paused", "They have been paused since " + day + "."
	case KindSilent:
		return "Ouroboros has not run since " + day, "No backup is being made."
	}
	return "Ouroboros needs attention", ""
}

// Day names a past time for a notification: "today 10:12", "yesterday",
// "2 December", or "2 December 2025" in another year; in local time.
func Day(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return "today " + t.Format("15:04")
	case now.AddDate(0, 0, -1).Format("20060102") == t.Format("20060102"):
		return "yesterday"
	case y1 == y2:
		return t.Format("2 January")
	}
	return t.Format("2 January 2006")
}
