// Command ouroboros-notify shows Windows notifications about backups that
// need attention (DESIGN.md §3.11). The notification task starts it in the
// session of each signed-in user, without administrator rights: it reads
// only the alerts that the scheduled run publishes, and remembers per user
// which ones it showed.
package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// shownFile records, per user, when each alert was last shown.
const shownFile = "notified.json"

// readShown reads the record at path; a missing or damaged one is empty,
// which at worst shows an alert again.
func readShown(path string) map[string]time.Time {
	shown := map[string]time.Time{}
	data, err := os.ReadFile(path)
	if err != nil {
		return shown
	}
	if json.Unmarshal(data, &shown) != nil {
		return map[string]time.Time{}
	}
	return shown
}

func writeShown(path string, shown map[string]time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(shown)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// toastXML returns the notification document for the Windows notification
// platform.
func toastXML(title, body string) string {
	var b strings.Builder
	b.WriteString(`<toast duration="long"><visual><binding template="ToastGeneric"><text>`)
	xml.EscapeText(&b, []byte(title))
	b.WriteString(`</text><text>`)
	xml.EscapeText(&b, []byte(body))
	b.WriteString(`</text></binding></visual></toast>`)
	return b.String()
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
