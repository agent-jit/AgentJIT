package evaluator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	Pass    = "pass"
	Fail    = "fail"
	Unknown = "unknown"
)

type Verdict struct {
	Label  string `json:"verdict"`
	Reason string `json:"reason,omitempty"`
}

type Result struct {
	Verdict
	Elapsed int64  `json:"elapsed_us"`
	Source  string `json:"source_sha256,omitempty"`
}

type Report struct {
	Independent *Result   `json:"independent,omitempty"`
	Calibrated  *Result   `json:"calibrated,omitempty"`
	Quality     string    `json:"quality,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	Skill       string    `json:"skill_digest"`
	Exit        int       `json:"exit"`
	A           Result    `json:"exit_only"`
	B           Result    `json:"inferred"`
	C           Result    `json:"generated"`
	D           Result    `json:"challenged"`
}

type request struct {
	Version   int    `json:"version"`
	Directory string `json:"directory"`
	Output    string `json:"output"`
	Source    string `json:"source"`
	Digest    string `json:"source_sha256"`
}

func (p Profile) semantic(ctx context.Context, runner, dir, code string, base Result, call Invoke) Result {
	result := base
	if code != "" {
		result.Source = digest([]byte(code))
	}
	if base.Label != Pass {
		return result
	}
	if code == "" || !filepath.IsAbs(runner) {
		result.Verdict = Verdict{Unknown, "checker or trusted runner unavailable"}
		return result
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := json.Marshal(request{1, dir, p.Rules.Output, code, result.Source})
	data, err := call(ctx, runner, req)
	result.Elapsed += time.Since(start).Microseconds()
	var v Verdict
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err != nil || ctx.Err() != nil || dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF ||
		(v.Label != Pass && v.Label != Fail && v.Label != Unknown) || len(v.Reason) > 512 {
		v = Verdict{Unknown, "runner failure or invalid verdict"}
	}
	result.Verdict = v
	return result
}

// Check evaluates the same artifact with cumulative checks. A missing
// checker or failure of the runner never becomes semantic evidence.
func (p Profile) Check(ctx context.Context, runner, dir string, exit int, call Invoke) Report {
	start := time.Now()
	status := Verdict{Pass, "process succeeded"}
	if exit != 0 {
		status = Verdict{Fail, "process failed"}
	}
	r := Report{Timestamp: start.UTC(), Skill: p.SkillDigest, Exit: exit, A: Result{Verdict: status, Elapsed: time.Since(start).Microseconds()}}
	r.B = r.A
	if exit == 0 {
		r.B.Verdict = p.Rules.check(dir)
		r.B.Elapsed = time.Since(start).Microseconds()
	}
	r.C = p.semantic(ctx, runner, dir, p.Initial, r.B, call)
	r.D = p.semantic(ctx, runner, dir, p.Revised, r.B, call)
	if p.Independent != "" {
		p.compare(ctx, runner, dir, call, &r)
	}
	return r
}

func redacted(result *Result) *Result {
	if result == nil {
		return nil
	}
	clean := *result
	clean.Reason = ""
	return &clean
}

// Record persists only labels, timing and identities. Adapter diagnostics
// can contain sensitive data and are for explicit check output only.
func (r Report) Record(root string) error {
	r.A.Reason, r.B.Reason, r.C.Reason, r.D.Reason = "", "", "", ""
	r.Independent = redacted(r.Independent)
	r.Calibrated = redacted(r.Calibrated)
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(root, r.Skill, "shadow.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	return errors.Join(err, f.Close())
}
