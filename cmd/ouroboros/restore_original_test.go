package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOriginalGroups(t *testing.T) {
	groups, err := originalGroups([]string{`C:\docs\a.txt`, `C:\Docs\taxes`, `D:\photos\2025\`, `C:\docs\sub\b.txt`})
	if err != nil {
		t.Fatal(err)
	}
	want := []restoreGroup{
		{`C:\docs`, []string{"a.txt", "taxes"}},
		{`D:\photos`, []string{"2025"}},
		{`C:\docs\sub`, []string{"b.txt"}},
	}
	if len(groups) != len(want) {
		t.Fatalf("groups %q", groups)
	}
	for i := range want {
		if !strings.EqualFold(groups[i].folder, want[i].folder) || !slices.Equal(groups[i].names, want[i].names) {
			t.Errorf("group %d = %q, want %q", i, groups[i], want[i])
		}
	}

	for _, bad := range [][]string{
		nil,
		{`docs\a.txt`},
		{`C:docs`},
		{`\\server\share\a.txt`},
		{`C:\`},
		{`C:\docs\*.txt`},
		{`C:\docs\a[1].txt`},
		{"C:\\docs\\a\x00b"},
	} {
		if _, err := originalGroups(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestRestoreOriginal(t *testing.T) {
	c := newRepoCase(t)
	c.opts.out = &jsonLines{w: c.out, command: "restore"}
	ro := restoreOptions{original: true, include: []string{`C:\docs\a.txt`, `C:\docs\taxes`, `C:\docs\sub\b.txt`}}
	if err := runRestore(context.Background(), c.opts, c.deps, "aaaa1", ro); err != nil {
		t.Fatal(err)
	}
	r := c.repo.restores
	if len(r) != 2 {
		t.Fatalf("restores %+v", r)
	}
	if r[0].SnapshotID != "aaaa1111bbbb" || r[0].Subfolder != "/C/docs" || r[0].Target != `C:\docs` || !slices.Equal(r[0].Include, []string{"/a.txt", "/taxes"}) {
		t.Errorf("first %+v", r[0])
	}
	if r[1].Subfolder != "/C/docs/sub" || r[1].Target != `C:\docs\sub` || !slices.Equal(r[1].Include, []string{"/b.txt"}) {
		t.Errorf("second %+v", r[1])
	}
	if c.locked != 0 {
		t.Error("restore must not take the lock")
	}
	lines := decodeJSONLines(t, c.out.String())
	last := lines[len(lines)-1]["data"].(map[string]any)
	if last["original"] != true || last["target"] != "" || last["files_restored"] != 4.0 {
		t.Errorf("result %v", last)
	}
	// Progress goes on from the first folder's files to the second's.
	var progress []restoreProgressOut
	for _, l := range lines[:len(lines)-1] {
		b, _ := json.Marshal(l["data"])
		var p restoreProgressOut
		json.Unmarshal(b, &p)
		progress = append(progress, p)
	}
	if len(progress) != 2 || progress[0].PercentDone != 0.25 || progress[1].PercentDone != 0.75 || progress[1].FilesRestored != 3 {
		t.Errorf("progress %+v", progress)
	}
}

func TestRestoreOriginalRefuses(t *testing.T) {
	c := newRepoCase(t)
	repo := filepath.Join(c.dir, "repo")
	tests := []struct {
		name string
		ro   restoreOptions
		want string
	}{
		{"with a target", restoreOptions{original: true, target: c.dir, include: []string{`C:\docs\a.txt`}}, "cannot be used together"},
		{"no paths", restoreOptions{original: true}, "at least one"},
		{"into the repository", restoreOptions{original: true, include: []string{filepath.Join(repo, "config")}}, "overlaps the repository"},
	}
	for _, tt := range tests {
		err := runRestore(context.Background(), c.opts, c.deps, "aaaa1", tt.ro)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	if len(c.repo.restores) != 0 {
		t.Errorf("restored %+v", c.repo.restores)
	}
}
