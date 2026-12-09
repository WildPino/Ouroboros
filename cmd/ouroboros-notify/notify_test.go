package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/notice"
)

func TestShown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Ouroboros", notice.ShownFile)
	if got := readShown(path); len(got) != 0 {
		t.Fatalf("missing file: %v", got)
	}
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	if err := writeShown(path, map[string]time.Time{"stale:docs": at}); err != nil {
		t.Fatal(err)
	}
	if got := readShown(path); !got["stale:docs"].Equal(at) || len(got) != 1 {
		t.Fatalf("read back %v", got)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readShown(path); len(got) != 0 {
		t.Fatalf("damaged file: %v", got)
	}
}

func TestToastXML(t *testing.T) {
	doc := toastXML(`Docs & "Photos" <1>`, "a < b")
	var v struct {
		Visual struct {
			Binding struct {
				Template string   `xml:"template,attr"`
				Text     []string `xml:"text"`
			} `xml:"binding"`
		} `xml:"visual"`
	}
	if err := xml.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("%v\n%s", err, doc)
	}
	b := v.Visual.Binding
	if b.Template != "ToastGeneric" || len(b.Text) != 2 || b.Text[0] != `Docs & "Photos" <1>` || b.Text[1] != "a < b" {
		t.Errorf("%+v", b)
	}
}
