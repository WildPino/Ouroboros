package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/WildPino/ouroboros/internal/backend"
	"github.com/WildPino/ouroboros/internal/backend/restic"
	"github.com/WildPino/ouroboros/internal/config"
)

// restoreGroup is the selected entries of one folder, restored in one
// restic call.
type restoreGroup struct {
	folder string
	names  []string
}

// originalGroups checks the paths given to --original and groups them by
// the folder that holds them.
func originalGroups(paths []string) ([]restoreGroup, error) {
	if len(paths) == 0 {
		return nil, errors.New("--original needs at least one --include with a full path")
	}
	var groups []restoreGroup
	index := map[string]int{}
	for _, p := range paths {
		if len(p) < 4 || !isDriveLetter(p[0]) || p[1] != ':' || p[2] != '\\' || strings.ContainsFunc(p, unicode.IsControl) {
			return nil, fmt.Errorf(`--original needs full paths such as C:\Users\me\file.txt, not %q`, p)
		}
		clean := filepath.Clean(p)
		folder, name := filepath.Dir(clean), filepath.Base(clean)
		if config.IsRoot(clean) || name == "." || name == ".." {
			return nil, fmt.Errorf("cannot restore %s to its original place: choose files or folders inside it", p)
		}
		// restic reads include paths as patterns: a name with these
		// characters could also match other entries, which would then be
		// replaced.
		if strings.ContainsAny(name, "*?[") {
			return nil, fmt.Errorf("cannot restore %s to its original place: its name contains *, ? or [", p)
		}
		key := strings.ToLower(folder)
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, restoreGroup{folder: folder})
		}
		groups[i].names = append(groups[i].names, name)
	}
	return groups, nil
}

func isDriveLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// runRestoreOriginal restores each selected path into the folder it came
// from. Each folder is restored from the snapshot's copy of that folder
// with only the selected names included, so nothing above or beside the
// selection is touched.
func runRestoreOriginal(ctx context.Context, opts *options, d repoDeps, ref string, ro restoreOptions) error {
	if ro.target != "" {
		return errors.New("--original and --target cannot be used together")
	}
	groups, err := originalGroups(ro.include)
	if err != nil {
		return err
	}
	s, err := openRepo(ctx, opts, d, "restore", false)
	if err != nil {
		return err
	}
	defer s.release()
	for _, g := range groups {
		if err := checkRestoreTarget(g.folder, s.cfg.Repository.Path, true); err != nil {
			return err
		}
	}
	snaps, err := s.backend.Snapshots(ctx, backend.SnapshotFilter{})
	if err != nil {
		return err
	}
	sn, err := resolveSnapshot(snaps, ref)
	if err != nil {
		return err
	}
	var total backend.RestoreResult
	for i, g := range groups {
		bo := backend.RestoreOptions{SnapshotID: sn.ID, Subfolder: restic.SnapshotPath(g.folder), Target: g.folder}
		for _, n := range g.names {
			bo.Include = append(bo.Include, "/"+n)
		}
		if opts.out != nil {
			done, step := total, float64(i)
			bo.Progress = func(p backend.RestoreProgress) {
				opts.out.event("restore", restoreProgressOut{
					PercentDone:   (step + p.PercentDone) / float64(len(groups)),
					FilesRestored: done.FilesRestored + p.FilesRestored, TotalFiles: done.TotalFiles + p.TotalFiles,
					BytesRestored: done.BytesRestored + p.BytesRestored, TotalBytes: done.TotalBytes + p.TotalBytes,
				})
			}
		}
		res, err := s.backend.Restore(ctx, bo)
		if err != nil {
			return fmt.Errorf("%s: %w", g.folder, err)
		}
		total.TotalFiles += res.TotalFiles
		total.FilesRestored += res.FilesRestored
		total.TotalBytes += res.TotalBytes
		total.BytesRestored += res.BytesRestored
	}
	if opts.out != nil {
		opts.out.result(restoreOut{
			SnapshotID: sn.ID, Job: sn.Job(), Time: sn.Time.UTC(), Original: true,
			TotalFiles: total.TotalFiles, FilesRestored: total.FilesRestored,
			TotalBytes: total.TotalBytes, BytesRestored: total.BytesRestored,
		})
		return nil
	}
	fmt.Fprintf(opts.stdout, "Restored %d files and folders of snapshot %s (%s, %s) to their original place\n",
		total.FilesRestored, shortID(sn.ID), sn.Job(), sn.Time.Local().Format(time.DateTime))
	return nil
}
