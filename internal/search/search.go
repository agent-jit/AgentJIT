// Package search selects versions of a program directory under a fixed budget.
// It has no dependency on a model, shell, agent harness or skill format.
package search

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

// Plan counts revisions after the seed. Width 1 gives sequential refinement.
// All siblings start from the same parent, even when evaluated serially.
type Plan struct {
	Rounds int      `json:"rounds"`
	Width  int      `json:"width"`
	Target *float64 `json:"target,omitempty"`
}

type Verdict struct {
	Pass     bool    `json:"pass"`
	Score    float64 `json:"score"` // Higher is better, but only after required checks.
	Feedback string  `json:"feedback,omitempty"`
}

type Step struct {
	ID     int `json:"id"`
	Round  int `json:"round"`
	Parent int `json:"parent,omitempty"`
}

type Candidate struct {
	Step
	Digest      string   `json:"digest"`
	DuplicateOf int      `json:"duplicate_of,omitempty"`
	Development *Verdict `json:"development,omitempty"`
}

func (c Candidate) Dir(root string) string {
	return filepath.Join(root, strconv.Itoa(c.ID))
}

// Generate edits a fresh directory for the seed or a copy of the parent.
// Only the parent's development results are available for revision.
type Generate func(ctx context.Context, dir string, step Step, previous Verdict) error

type Phase string

const (
	Development Phase = "development"
	Holdout     Phase = "holdout"
)

// Evaluate receives a disposable copy. A negative verdict is repairable.
// An error means the check itself did not run reliably and aborts the search.
type Evaluate func(ctx context.Context, dir string, phase Phase) (Verdict, error)

type Result struct {
	Attempts []Candidate `json:"attempts"`
	Holdout  *Verdict    `json:"holdout,omitempty"`
	Selected int         `json:"selected,omitempty"` // One-based. Zero means no export.
}

// Run requires a fresh workspace owned by the caller. A one-shot run without
// checks can produce an unverified candidate. Revisions always require checks.
func Run(ctx context.Context, root string, plan Plan, generate Generate, evaluate Evaluate) (Result, error) {
	var result Result
	if plan.Rounds < 0 || plan.Width < 0 || (plan.Rounds > 0 && (plan.Width == 0 || evaluate == nil)) ||
		(plan.Target != nil && evaluate == nil) || generate == nil {
		return result, fmt.Errorf("invalid search plan: revisions require positive width and an evaluator")
	}
	var best Candidate
	seen := make(map[string]int)
	for round := 0; round <= plan.Rounds; round++ {
		parent := best
		width := plan.Width
		if round == 0 {
			width = 1
		}
		for range width {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			c := Candidate{Step: Step{ID: len(result.Attempts) + 1, Round: round, Parent: parent.ID}}
			dir := c.Dir(root)
			if err := os.Mkdir(dir, 0700); err != nil {
				return result, err
			}
			var previous Verdict
			if parent.ID != 0 {
				previous = *parent.Development
				if err := parent.CopyTo(root, dir); err != nil {
					return result, err
				}
			}
			if err := generate(ctx, dir, c.Step, previous); err != nil {
				return result, fmt.Errorf("generate candidate %d: %w", c.ID, err)
			}
			if err := ctx.Err(); err != nil {
				return result, err
			}
			digest, err := Digest(dir)
			if err != nil {
				return result, err
			}
			c.Digest = digest
			// Count unchanged proposals against the generator budget but do
			// not let a lucky rerun of the same files displace another candidate.
			if first := seen[digest]; first != 0 {
				c.DuplicateOf = first
				c.Development = result.Attempts[first-1].Development
			} else if evaluate != nil {
				seen[digest] = c.ID
				c.Development, err = c.check(ctx, root, evaluate, Development)
				if err != nil {
					return result, err
				}
			}
			result.Attempts = append(result.Attempts, c)
			if evaluate == nil {
				result.Selected = c.ID
				return result, nil
			}
			if best.ID == 0 || better(*c.Development, *best.Development) {
				best = c
			}
		}
		if plan.Target != nil && best.Development.Pass && best.Development.Score >= *plan.Target {
			break
		}
	}
	if !best.Development.Pass {
		return result, nil
	}
	// Freeze the winner before consulting held-out cases. Never retry on this set.
	verdict, err := best.check(ctx, root, evaluate, Holdout)
	if err != nil {
		return result, err
	}
	result.Holdout = verdict
	if verdict.Pass {
		result.Selected = best.ID
	}
	return result, nil
}

func better(next, prev Verdict) bool {
	if next.Pass != prev.Pass {
		return next.Pass
	}
	return next.Score > prev.Score
}

func (c Candidate) check(ctx context.Context, root string, evaluate Evaluate, phase Phase) (*Verdict, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "check-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := c.CopyTo(root, dir); err != nil {
		return nil, err
	}
	v, err := evaluate(ctx, dir, phase)
	if err != nil {
		return nil, fmt.Errorf("%s check for candidate %d: %w", phase, c.ID, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if math.IsNaN(v.Score) || math.IsInf(v.Score, 0) {
		return nil, fmt.Errorf("non-finite %s score", phase)
	}
	return &v, nil
}
