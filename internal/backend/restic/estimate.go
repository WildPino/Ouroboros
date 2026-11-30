package restic

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// estimateSize returns the total size of the regular files below paths
// that restic would read, leaving out what the case-insensitive patterns
// excludes and those in excludeFile match, as --iexclude and
// --iexclude-file do. It reads only folder listings, so it takes minutes
// where reading the files would take as long as the backup. Links and
// junctions are not followed, as restic does not follow them. Folders it
// cannot read are left out, as restic skips them with a warning.
func estimateSize(ctx context.Context, paths, excludes []string, excludeFile string) (uint64, error) {
	pats, err := excludePatterns(excludes, excludeFile)
	if err != nil {
		return 0, err
	}
	var total uint64
	for _, root := range paths {
		abs, err := filepath.Abs(root)
		if err != nil {
			return 0, err
		}
		if _, err := os.Lstat(abs); err != nil {
			return 0, err
		}
		err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if pats.match(p) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				if fi, err := d.Info(); err == nil {
					total += uint64(fi.Size())
				}
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// patternList holds exclude patterns as lower-case path components.
type patternList [][]string

func excludePatterns(excludes []string, excludeFile string) (patternList, error) {
	lines := append([]string(nil), excludes...)
	if excludeFile != "" {
		data, err := os.ReadFile(excludeFile)
		if err != nil {
			return nil, fmt.Errorf("read the exclude file: %w", err)
		}
		// As restic reads it: one pattern per line, "#" starts a comment,
		// environment variables are expanded.
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			lines = append(lines, os.ExpandEnv(line))
		}
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("read the exclude file: %w", err)
		}
	}
	var out patternList
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "!") {
			// A negated pattern brings back part of what others exclude;
			// without them all the estimate stays an upper bound.
			return nil, nil
		}
		if p := parsePattern(l); len(p) > 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// parsePattern splits a pattern as restic does on Windows: "C:\a" and
// "/C/a" are anchored at the drive, any other pattern may match at any
// depth, as if it began with "**".
func parsePattern(p string) []string {
	p = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"))
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + p[:1] + p[2:]
	}
	var parts []string
	if !strings.HasPrefix(p, "/") {
		parts = append(parts, "**")
	}
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			parts = append(parts, s)
		}
	}
	// "" and "/" name nothing; "**" matches everything, as in restic.
	if len(parts) == 0 || len(parts) == 1 && parts[0] == "**" {
		return nil
	}
	return parts
}

// match reports whether a pattern matches the leading components of p,
// which excludes p and everything below it.
func (l patternList) match(p string) bool {
	if len(l) == 0 {
		return false
	}
	comps := pathComponents(p)
	for _, pat := range l {
		if matchPrefix(pat, comps) {
			return true
		}
	}
	return false
}

// pathComponents returns the lower-case components of an absolute path,
// the drive letter first, as restic names "C:\a\b" "/C/a/b".
func pathComponents(p string) []string {
	vol := filepath.VolumeName(p)
	var comps []string
	if vol != "" {
		comps = append(comps, strings.ToLower(strings.TrimSuffix(vol, ":")))
	}
	for _, s := range strings.Split(filepath.ToSlash(p[len(vol):]), "/") {
		if s != "" {
			comps = append(comps, strings.ToLower(s))
		}
	}
	return comps
}

func matchPrefix(pat, comps []string) bool {
	if len(pat) == 0 {
		return true
	}
	if pat[0] == "**" {
		for i := 0; i <= len(comps); i++ {
			if matchPrefix(pat[1:], comps[i:]) {
				return true
			}
		}
		return false
	}
	if len(comps) == 0 {
		return false
	}
	if ok, err := path.Match(pat[0], comps[0]); err != nil || !ok {
		return false
	}
	return matchPrefix(pat[1:], comps[1:])
}
