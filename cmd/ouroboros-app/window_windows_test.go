package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/WildPino/ouroboros/internal/notice"
)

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
	removeBrowserData(data)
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
	removeBrowserData(data)
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("an unknown file was removed: %v", err)
	}
}
