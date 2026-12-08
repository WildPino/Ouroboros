package space

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
)

func TestUnusual(t *testing.T) {
	tg := NewTargets(config.Default().Space, 1000*GB) // factor 10, min 1% = 10 GB
	if tg.SurgeFactor != 10 || tg.SurgeMin != 10*GB {
		t.Fatalf("targets %+v", tg)
	}
	tests := []struct {
		added, typical uint64
		want           bool
	}{
		{added: 11 * GB, typical: 0, want: true},      // no regular run: only the minimum
		{added: 10 * GB, typical: 0, want: false},     // not above the minimum
		{added: 30 * GB, typical: 2 * GB, want: true}, // 15 × usual
		{added: 19 * GB, typical: 2 * GB, want: false},
		{added: 200 * GB, typical: 30 * GB, want: false}, // below 10 × usual
		{added: 301 * GB, typical: 30 * GB, want: true},
	}
	for _, tt := range tests {
		if got := tg.Unusual(tt.added, tt.typical); got != tt.want {
			t.Errorf("Unusual(%d GB, %d GB) = %v", tt.added/GB, tt.typical/GB, got)
		}
	}
	tg.SurgeFactor = 0
	if tg.Unusual(900*GB, 0) {
		t.Fatal("check off")
	}
}

func TestTypical(t *testing.T) {
	if Typical(nil) != 0 {
		t.Fatal("no runs")
	}
	// 1000 is the 11th most recent run: outside the window.
	if got := Typical([]uint64{1000, 5, 6, 7, 8, 9, 10, 11, 12, 13, 4}); got != 13 {
		t.Fatalf("typical %d", got)
	}
}

func TestReclaimOnHoldForgetsNothing(t *testing.T) {
	s := newScripted(20, 10*MB)
	s.free = 50 * MB
	s.pending = 30 * MB // forgotten earlier, not pruned yet
	r := reclaimerFor(s)
	r.prunePending = true
	r.SetHold(true)
	rep, err := r.Reclaim(context.Background(), 10*MB)
	var he *OnHoldError
	if !errors.Is(err, ErrOnHold) || !errors.As(err, &he) || he.Missing != 50*MB {
		t.Fatalf("err %v", err)
	}
	// Unreferenced data is still pruned; no snapshot is forgotten.
	if len(s.forgets) != 0 || len(rep.Forgotten) != 0 || len(s.prunes) != 1 || s.free != 80*MB {
		t.Fatalf("forgets %v prunes %v free %d", s.forgets, s.prunes, s.free)
	}

	// Enough room: no error during a hold either.
	s.free = 500 * MB
	if _, err := r.Reclaim(context.Background(), 10*MB); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverFromFullDiskOnHold(t *testing.T) {
	s := newScripted(10, 20*MB)
	s.ballast = 30 * MB
	s.free = 5 * MB
	s.pending = 8 * MB
	r := reclaimerFor(s)
	r.BallastSize = 30 * MB
	r.SetHold(true)
	rep, err := r.RecoverFromFullDisk(context.Background(), 15*MB)
	if !errors.Is(err, ErrOnHold) {
		t.Fatalf("err %v", err)
	}
	if len(s.forgets) != 0 || s.events[0] != "ballast delete" || s.events[1] != "prune" || !rep.BallastDeleted {
		t.Fatalf("events %v report %+v", s.events, rep)
	}
}

func TestApplyRetentionOnHold(t *testing.T) {
	s := newScripted(10, MB)
	r := reclaimerFor(s)
	r.SetHold(true)
	rep, err := r.ApplyRetention(context.Background(), KeepRules{Daily: 1}, time.UTC)
	if err != nil || len(rep.Forgotten) != 0 || len(s.forgets) != 0 {
		t.Fatalf("rep %+v err %v", rep, err)
	}
}
