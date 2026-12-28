package search

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeID(_ context.Context, dir string, step Step, _ Verdict) error {
	return os.WriteFile(filepath.Join(dir, "version"), []byte(fmt.Sprint(step.ID)), 0600)
}

func version(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "version"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOneShot(t *testing.T) {
	r, err := Run(t.Context(), t.TempDir(), Plan{}, writeID, nil)
	if err != nil || r.Selected != 1 || len(r.Attempts) != 1 || r.Attempts[0].Development != nil || r.Holdout != nil {
		t.Fatalf("unverified result %+v, %v", r, err)
	}
	if _, err := Run(t.Context(), t.TempDir(), Plan{Rounds: 1, Width: 1}, writeID, nil); err == nil {
		t.Fatal("unchecked search")
	}
}

func TestSelectionAndFreshCopies(t *testing.T) {
	var parents []int
	var checked []string
	generate := func(ctx context.Context, dir string, s Step, prev Verdict) error {
		parents = append(parents, s.Parent)
		if s.Parent != 0 {
			if got := version(t, dir); got != fmt.Sprint(s.Parent) || prev.Feedback != "from "+got {
				t.Fatalf("wrong parent or feedback: %+v, %q, %+v", s, got, prev)
			}
		}
		return writeID(ctx, dir, s, prev)
	}
	evaluate := func(_ context.Context, dir string, phase Phase) (Verdict, error) {
		id := version(t, dir)
		checked = append(checked, string(phase)+"/"+id)
		// Evaluator build products and edits must not contaminate the next parent.
		if err := os.Remove(filepath.Join(dir, "version")); err != nil {
			t.Fatal(err)
		}
		scores := map[string]float64{"1": 99, "2": -4, "3": -3, "4": 100, "5": -3}
		return Verdict{Pass: id != "1" && id != "4", Score: scores[id], Feedback: "from " + id}, nil
	}
	root := t.TempDir()
	r, err := Run(t.Context(), root, Plan{Rounds: 2, Width: 2}, generate, evaluate)
	if err != nil || r.Selected != 3 || r.Holdout == nil || !r.Holdout.Pass {
		t.Fatalf("result %+v, %v", r, err)
	}
	if !reflect.DeepEqual(parents, []int{0, 1, 1, 3, 3}) || !reflect.DeepEqual(checked, []string{"development/1", "development/2", "development/3", "development/4", "development/5", "holdout/3"}) {
		t.Fatalf("parents %v, checks %v", parents, checked)
	}
	winner := r.Attempts[r.Selected-1]
	if err := os.WriteFile(filepath.Join(winner.Dir(root), "version"), []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := winner.CopyTo(root, t.TempDir()); err == nil {
		t.Fatal("accepted changed winner")
	}
}

func TestTargetAndRejection(t *testing.T) {
	target := 2.0
	for _, valid := range []bool{true, false} {
		n := 0
		check := func(_ context.Context, dir string, phase Phase) (Verdict, error) {
			n++
			return Verdict{Pass: valid && phase == Development, Score: float64(n)}, nil
		}
		r, err := Run(t.Context(), t.TempDir(), Plan{Rounds: 3, Width: 1, Target: &target}, writeID, check)
		if err != nil || r.Selected != 0 {
			t.Fatalf("exported rejected result %+v, %v", r, err)
		}
		if valid && (n != 3 || r.Holdout == nil || r.Holdout.Pass) {
			t.Fatalf("expected one failed final check, got %+v", r)
		}
		if !valid && (n != 4 || r.Holdout != nil) {
			t.Fatalf("invalid seed reached target or final check: %+v", r)
		}
	}
}

func TestAbortWithoutSelection(t *testing.T) {
	for _, reason := range []string{"error", "nan", "cancel", "holdout"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			check := func(_ context.Context, dir string, phase Phase) (Verdict, error) {
				switch reason {
				case "cancel":
					cancel()
				case "error":
					return Verdict{}, errors.New("failed to run")
				case "nan":
					return Verdict{Pass: true, Score: math.NaN()}, nil
				case "holdout":
					if phase == Holdout {
						return Verdict{}, errors.New("unavailable")
					}
				}
				return Verdict{Pass: true}, nil
			}
			r, err := Run(ctx, t.TempDir(), Plan{}, writeID, check)
			if err == nil || r.Selected != 0 {
				t.Fatalf("unexpected result %+v, %v", r, err)
			}
		})
	}
}

func TestUnchangedCandidateCostsAnAttemptButNoExtraCheck(t *testing.T) {
	checks := 0
	gen := func(_ context.Context, dir string, _ Step, _ Verdict) error {
		return os.WriteFile(filepath.Join(dir, "version"), []byte("same"), 0600)
	}
	check := func(_ context.Context, _ string, _ Phase) (Verdict, error) {
		checks++
		return Verdict{Pass: true, Score: float64(checks)}, nil
	}
	r, err := Run(t.Context(), t.TempDir(), Plan{Rounds: 2, Width: 2}, gen, check)
	if err != nil || r.Selected != 1 || len(r.Attempts) != 5 || checks != 2 {
		t.Fatalf("result %+v, %d checks, %v", r, checks, err)
	}
	for _, a := range r.Attempts[1:] {
		if a.DuplicateOf != 1 || a.Development.Score != 1 {
			t.Fatalf("unexpected duplicate %+v", a)
		}
	}
}
