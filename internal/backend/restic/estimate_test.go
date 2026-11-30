package restic

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParsePatternAndMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"*.tmp", `C:\a\b\x.TMP`, true},
		{"*.tmp", `C:\a\b\x.txt`, false},
		{"node_modules", `C:\src\app\node_modules`, true},
		{"node_modules", `C:\src\app\node_modules\pkg\i.js`, true},
		{"$RECYCLE.BIN", `D:\$Recycle.Bin`, true},
		{"System Volume Information", `D:\System Volume Information`, true},
		{`C:\Users\*\AppData`, `C:\Users\someone\AppData\Local`, true},
		{`C:\Users\*\AppData`, `D:\Users\someone\AppData`, false},
		{"/C/Temp", `C:\Temp\x`, true},
		{"/C/Temp", `C:\a\Temp`, false},
		{"cache/*.bin", `C:\x\Cache\a.bin`, true},
		{"cache/*.bin", `C:\x\Cache\sub\a.bin`, false},
		{"**/build", `C:\a\b\build\out.o`, true},
		{"a/**/z", `C:\a\b\c\z`, true},
		{"a/**/z", `C:\a\b\c\y`, false},
	} {
		if runtime.GOOS != "windows" && strings.Contains(c.path, `\`) {
			continue
		}
		pats, err := excludePatterns([]string{c.pattern}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := pats.match(c.path); got != c.want {
			t.Errorf("%q on %q = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
	for _, p := range []string{"", "  ", "/"} {
		if parsePattern(p) != nil {
			t.Errorf("parsePattern(%q) = %q, want none", p, parsePattern(p))
		}
	}
	if pats, _ := excludePatterns([]string{"**"}, ""); !pats.match(filepath.Join(t.TempDir(), "x")) {
		t.Error(`"**" does not match everything`)
	}
}

func TestEstimateSize(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, size int) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`src/a.txt`, 1000)
	write(`src/sub/b.doc`, 300)
	write(`src/skip.TMP`, 5000)
	write(`src/node_modules/m/x.js`, 7000)
	write(`src/cache/c.bin`, 11000)
	write(`other/o.txt`, 20)
	src := filepath.Join(dir, "src")
	ctx := context.Background()

	if n, err := estimateSize(ctx, []string{src}, nil, ""); err != nil || n != 24300 {
		t.Errorf("no excludes: %d, %v; want 24300", n, err)
	}
	if n, err := estimateSize(ctx, []string{src, filepath.Join(dir, "other")}, []string{"*.tmp", "node_modules"}, ""); err != nil || n != 12320 {
		t.Errorf("with excludes: %d, %v; want 12320", n, err)
	}

	exFile := filepath.Join(dir, "excludes.txt")
	if err := os.WriteFile(exFile, []byte("# comment\n\n  cache  \r\n*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n, err := estimateSize(ctx, []string{src}, []string{"node_modules"}, exFile); err != nil || n != 1300 {
		t.Errorf("with an exclude file: %d, %v; want 1300", n, err)
	}

	// A negated pattern may bring files back: no pattern applies.
	if n, err := estimateSize(ctx, []string{src}, []string{"*.tmp", "!keep.tmp"}, ""); err != nil || n != 24300 {
		t.Errorf("with a negated pattern: %d, %v; want 24300", n, err)
	}

	if _, err := estimateSize(ctx, []string{filepath.Join(dir, "missing")}, nil, ""); err == nil {
		t.Error("a missing folder gave no error")
	}
	if _, err := estimateSize(ctx, []string{src}, nil, filepath.Join(dir, "missing.txt")); err == nil {
		t.Error("a missing exclude file gave no error")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := estimateSize(cancelled, []string{src}, nil, ""); err == nil {
		t.Error("a cancelled estimate gave no error")
	}
}
