package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/lock"
	"github.com/WildPino/ouroboros/internal/state"
)

func newReleaseHoldCmd(opts *options) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "release-hold [--dry-run]",
		Short: "Allow automatic deletion again after an unusual backup",
		Long: "A backup that adds far more than usual (surge_factor, surge_min) stops every\n" +
			"automatic deletion of old versions, because damaged or encrypted files look the\n" +
			"same. If the change was expected, this command lets Ouroboros delete the oldest\n" +
			"versions again when room is needed. If it was not, restore your files from a\n" +
			"version made before the unusual backup first.\n\n" +
			"--dry-run shows the hold and the versions that would be deleted now to restore\n" +
			"the free space target. Must be run as Administrator, and not during a backup.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReleaseHold(cmd.Context(), opts, defaultRepoDeps(), dryRun)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show the hold and what would be deleted")
	return supportsJSON(cmd)
}

// holdOut is the deletion hold in "status --json" and "release-hold --json".
type holdOut struct {
	Job          string    `json:"job"`
	Since        time.Time `json:"since"`
	SnapshotID   string    `json:"snapshot_id,omitempty"`
	AddedBytes   uint64    `json:"added_bytes"`
	TypicalBytes uint64    `json:"typical_bytes"`
}

func holdJSON(h *state.Hold) *holdOut {
	if h == nil {
		return nil
	}
	return &holdOut{Job: h.Job, Since: h.Since.UTC(), SnapshotID: h.SnapshotID, AddedBytes: h.AddedBytes, TypicalBytes: h.TypicalBytes}
}

// Schema of "release-hold --json"; documented in docs/JSON.md.
type releaseHoldOut struct {
	// Hold is the hold found, null when none was active.
	Hold     *holdOut `json:"hold"`
	Released bool     `json:"released"`
	// The plan of a dry run: free space missing now, and the versions
	// that would be deleted first, oldest first.
	MissingBytes *uint64       `json:"missing_bytes,omitempty"`
	WouldDelete  []snapshotOut `json:"would_delete,omitempty"`
}

func runReleaseHold(ctx context.Context, opts *options, d repoDeps, dryRun bool) error {
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		return err
	}
	elevated, err := d.isElevated()
	if err != nil {
		return fmt.Errorf("check privileges: %w", err)
	}
	if !elevated {
		return fmt.Errorf("release-hold must be run as Administrator: %w", errAdminRequired)
	}
	statePath := filepath.Join(filepath.Dir(opts.configPath), state.StateFile)

	if dryRun {
		st, err := state.Load(statePath)
		if err != nil {
			return err
		}
		return writeHoldPlan(ctx, opts, d, st.Hold)
	}

	// A run saves the state at its end: releasing during one would be
	// overwritten, and the run may be deciding on a deletion right now.
	l, err := d.acquire()
	if errors.Is(err, lock.ErrLocked) {
		return errRunInProgress
	}
	if err != nil {
		return err
	}
	defer l.Release()
	st, err := state.Load(statePath)
	if err != nil {
		return err
	}
	h := st.Hold
	if h != nil {
		st.Hold = nil
		if err := state.Save(statePath, st); err != nil {
			return fmt.Errorf("save state: %w", err)
		}
		log, closeLog := openLog(cfg, opts.configPath, io.Discard, d.openEvents)
		log.Info("deletion hold released; old versions are deleted again when room is needed",
			"job", h.Job, "since", h.Since, "added", h.AddedBytes)
		closeLog()
		publishNotices(cfg, opts.configPath, d.openEvents, time.Now(), opts.stderr, nil)
	}
	if opts.out != nil {
		opts.out.result(releaseHoldOut{Hold: holdJSON(h), Released: h != nil})
		return nil
	}
	if h == nil {
		fmt.Fprintln(opts.stdout, "No deletion hold is active.")
		return nil
	}
	fmt.Fprintln(opts.stdout, "Deletion hold released: old versions are deleted again when room is needed.")
	return nil
}

// writeHoldPlan shows the hold and what a reclaim would delete now.
func writeHoldPlan(ctx context.Context, opts *options, d repoDeps, h *state.Hold) error {
	if h == nil {
		if opts.out != nil {
			opts.out.result(releaseHoldOut{})
			return nil
		}
		fmt.Fprintln(opts.stdout, "No deletion hold is active.")
		return nil
	}
	// Planning only reads, so it works during a run.
	s, err := openRepo(ctx, opts, d, "release-hold", false)
	if err != nil {
		return err
	}
	defer s.release()
	r, err := newReclaimer(s.cfg, s.backend, s.host)
	if err != nil {
		return err
	}
	plan, err := r.Plan(ctx, 0)
	if err != nil {
		return err
	}
	if opts.out != nil {
		out := releaseHoldOut{Hold: holdJSON(h), MissingBytes: ptr(plan.Missing), WouldDelete: []snapshotOut{}}
		if plan.Missing > 0 || plan.OverMaxRepoSize {
			out.WouldDelete = snapshotList(plan.Selection.Candidates)
		}
		opts.out.result(out)
		return nil
	}
	writeHold(opts.stdout, h)
	fmt.Fprintln(opts.stdout)
	fmt.Fprintln(opts.stdout, "After the release, a reclaim now would do this:")
	writePlan(opts.stdout, plan, r.Targets)
	return nil
}

// writeHold describes a hold for people.
func writeHold(w io.Writer, h *state.Hold) {
	fmt.Fprintf(w, "Deletion hold since %s: a backup of %s added %s, usually about %s.\n",
		formatTime(h.Since), h.Job, formatBytes(h.AddedBytes), formatBytes(h.TypicalBytes))
	if h.SnapshotID == "" {
		fmt.Fprintln(w, "It filled the backup drive and was stopped.")
	} else {
		fmt.Fprintf(w, "Its snapshot is %s.\n", shortID(h.SnapshotID))
	}
	fmt.Fprintln(w, "Automatic deletion of old versions is stopped. If you did not expect this change,")
	fmt.Fprintf(w, "restore your files from a version made before %s.\n", formatTime(h.Since))
	fmt.Fprintln(w, `If it was expected: "ouroboros release-hold".`)
}
