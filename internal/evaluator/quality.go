package evaluator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Each group represents one input, with both correct outputs and silent
// errors labeled by a trusted external oracle. Never count mutants as
// independent inputs, or give the checker a label or group identifier.
type suite struct {
	Inputs []string `json:"inputs"`
	Groups []struct {
		Valid   []string `json:"valid"`
		Invalid []string `json:"invalid"`
	} `json:"groups"`
}

type Quality struct {
	Profile              string `json:"profile_sha256"`
	Runner               string `json:"runner_sha256"`
	Manifest             string `json:"manifest_sha256"`
	Groups               int    `json:"groups"`
	Valid                int    `json:"valid"`
	Invalid              int    `json:"invalid"`
	Caught               int    `json:"caught"`
	FalseAlarms          int    `json:"false_alarms"`
	UnknownGood          int    `json:"unknown_good"`
	UnknownBad           int    `json:"unknown_bad"`
	CorrectedMissGroups  int    `json:"corrected_miss_groups"`
	CorrectedAlarmGroups int    `json:"corrected_alarm_groups"`
	Status               string `json:"status"`
}

func (p Profile) identity() string {
	data, _ := json.Marshal(p)
	return digest(data)
}

func qualityName(p Profile) string { return "quality-" + p.identity() + ".json" }

func runnerDigest(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("set AJ_SHADOW_RUNNER to an absolute executable")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("expected a regular runner executable")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Three clean groups enable a shadow comparison only. With zero errors
// in n independent groups, 1 - .05^(1/n) is the one-sided 95% upper bound
// on group error probability. Independence is a caller assumption.
func (q Quality) status() string {
	if q.Groups < 3 || q.Valid < q.Groups || q.Invalid < q.Groups {
		return "insufficient"
	}
	if q.FalseAlarms != 0 || q.Caught != q.Invalid || q.UnknownGood != 0 || q.UnknownBad != 0 {
		return "rejected"
	}
	if 1-math.Pow(.05, 1/float64(q.Groups)) <= .05 {
		return "reviewable"
	}
	return "shadow"
}

func groupKey(dir, output string, names []string) (string, error) {
	h := sha256.New()
	for _, name := range names {
		if name == output {
			return "", errors.New("output cannot be an input key")
		}
		data, err := readFile(dir, name, maxArtifact)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		h.Write(sum[:])
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (p Profile) reference(r Report) Result {
	if p.Revised != "" {
		return r.D
	}
	return r.C
}

func (p Profile) measure(ctx context.Context, runner, base string, s suite, call Invoke, q *Quality) error {
	seen := map[string]bool{}
	dirs := map[string]bool{}
	for i, g := range s.Groups {
		if len(g.Valid) == 0 || len(g.Invalid) == 0 {
			return fmt.Errorf("group %d needs both valid and invalid examples", i+1)
		}
		var key string
		var miss, alarm bool
		for j, rel := range append(g.Valid, g.Invalid...) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(dirs) >= 512 || !filepath.IsLocal(rel) {
				return errors.New("expected at most 512 local case directories")
			}
			dir, err := filepath.EvalSymlinks(filepath.Join(base, rel))
			if err != nil {
				return err
			}
			path, err := filepath.Rel(base, dir)
			if err != nil || !filepath.IsLocal(path) || dirs[dir] {
				return errors.New("duplicate or external case directory")
			}
			dirs[dir] = true
			k, err := groupKey(dir, p.Rules.Output, s.Inputs)
			if err != nil {
				return err
			}
			if seen[k] || (key != "" && key != k) {
				return errors.New("duplicate group or inconsistent inputs within group")
			}
			key = k
			// Only structurally valid answers count towards semantic quality.
			r := p.Check(ctx, runner, dir, 0, call)
			if r.B.Label != Pass {
				return fmt.Errorf("group %d contains a structural failure", i+1)
			}
			a, b := p.reference(r).Label, r.Independent.Label
			if j < len(g.Valid) {
				q.Valid++
				if b == Fail {
					q.FalseAlarms++
				}
				if b == Unknown {
					q.UnknownGood++
				}
				alarm = alarm || (a == Fail && b == Pass)
			} else {
				q.Invalid++
				if b == Fail {
					q.Caught++
				}
				if b == Unknown {
					q.UnknownBad++
				}
				miss = miss || (a == Pass && b == Fail)
			}
		}
		seen[key] = true
		if miss {
			q.CorrectedMissGroups++
		}
		if alarm {
			q.CorrectedAlarmGroups++
		}
		q.Groups++
	}
	return nil
}

// Calibrate runs the actual checkers. Only aggregate counts and hashes are
// persisted, separately from the reviewed skill and the generated source.
func Calibrate(ctx context.Context, root, skill, runner, file string, call Invoke) (Quality, error) {
	var q Quality
	p, err := Load(root, skill)
	if err != nil {
		return q, err
	}
	if p.Independent == "" || p.Initial == "" {
		return q, errors.New("build an independent checker first")
	}
	q.Profile = p.identity()
	q.Runner, err = runnerDigest(runner)
	if err != nil {
		return q, err
	}
	data, err := readFile(filepath.Dir(file), filepath.Base(file), 1<<20)
	if err != nil {
		return q, err
	}
	var s suite
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || len(s.Groups) == 0 || len(s.Inputs) == 0 || len(s.Inputs) > 16 {
		return q, errors.New("invalid calibration suite")
	}
	base, err := filepath.Abs(filepath.Dir(file))
	if err != nil {
		return q, err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return q, err
	}
	q.Manifest = digest(data)
	p.quality = nil
	if err = p.measure(ctx, runner, base, s, call, &q); err != nil {
		return q, err
	}
	if id, err := runnerDigest(runner); err != nil || id != q.Runner {
		return q, errors.New("runner changed during calibration")
	}
	q.Status = q.status()
	out, err := json.Marshal(q)
	if err != nil {
		return q, err
	}
	return q, saveFile(ctx, filepath.Join(root, skill), qualityName(p), out)
}

// Disagreements are eligible for a shadow recommendation only in directions
// where a correction was demonstrated on at least two distinct inputs.
func (p Profile) compare(ctx context.Context, runner, dir string, call Invoke, r *Report) {
	e := p.semantic(ctx, runner, dir, p.Independent, r.B, call)
	if r.B.Label == Pass && e.Label == Fail && strings.TrimSpace(e.Reason) == "" {
		e.Verdict = Verdict{Unknown, "missing independent failure evidence"}
	}
	r.Independent = &e
	ref := p.reference(*r)
	f := Result{Verdict: Verdict{Unknown, "insufficient calibration evidence"}, Elapsed: e.Elapsed + ref.Elapsed - r.B.Elapsed}
	r.Calibrated = &f
	r.Quality = "unrated"
	if r.B.Label != Pass {
		f = r.B
		return
	}
	q := p.quality
	if q == nil || q.Profile != p.identity() {
		return
	}
	if id, err := runnerDigest(runner); err != nil || id != q.Runner {
		return
	}
	r.Quality = q.status()
	if r.Quality != "shadow" && r.Quality != "reviewable" {
		return
	}
	if e.Label == Unknown || ref.Label == Unknown {
		f.Verdict = Verdict{Unknown, "one or more checks abstained"}
		return
	}
	if (ref.Label == Fail && e.Label == Pass && q.CorrectedAlarmGroups < 2) ||
		(ref.Label == Pass && e.Label == Fail && q.CorrectedMissGroups < 2) {
		f.Verdict = Verdict{Unknown, "unsupported disagreement"}
		return
	}
	f.Verdict = e.Verdict
}
