package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/WildPino/ouroboros/internal/notice"
)

func noReboot(t *testing.T) func(string) error {
	return func(p string) error {
		t.Errorf("%s marked for deletion at restart", p)
		return nil
	}
}

func TestRemoveBrowserData(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "Ouroboros")
	data := filepath.Join(parent, "WebView2")
	if err := os.MkdirAll(filepath.Join(data, "Default"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(data, "Default", "Preferences"), filepath.Join(parent, notice.ShownFile)} {
		if err := os.WriteFile(f, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removeBrowserData(data, 0, noReboot(t))
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("the Ouroboros folder is still there: %v", err)
	}

	// Anything else in the folder is not Ouroboros' to delete.
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(parent, "other.txt")
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	removeBrowserData(data, 0, noReboot(t))
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("an unknown file was removed: %v", err)
	}
}

// A file the browser still holds after the wait goes at the next restart,
// with its folders, each after what it contains.
func TestRemoveBrowserDataAtReboot(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "Ouroboros")
	data := filepath.Join(parent, "WebView2")
	dflt := filepath.Join(data, "Default")
	if err := os.MkdirAll(dflt, 0o755); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(dflt, "Session Storage")
	if err := os.WriteFile(held, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Opened without FILE_SHARE_DELETE, as a running browser holds it.
	f, err := os.Open(held)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var marked []string
	removeBrowserData(data, 0, func(p string) error {
		marked = append(marked, p)
		return nil
	})
	if want := []string{held, dflt, data, parent}; !slices.Equal(marked, want) {
		t.Errorf("marked %q, want %q", marked, want)
	}
}
