package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndependentPromptAndSources(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	o := Options{Output: "out.json", Examples: histories(t), Source: strings.NewReader("old-secret")}
	put(t, o.Examples[0], "request.md", "Double the input")
	if _, err := Build(ctx, root, "v1", o, nil); err != nil {
		t.Fatal(err)
	}
	put(t, root, "feedback", "hidden development feedback")
	o.Feedback = filepath.Join(root, "feedback")
	o.Source = strings.NewReader("revision-secret")
	if _, err := Build(ctx, root, "v1", o, nil); err != nil {
		t.Fatal(err)
	}
	o.Independent = true
	o.PromptOnly = true
	if _, err := Build(ctx, root, "v1", o, nil); err == nil {
		t.Fatal("prior feedback entered independent build")
	}
	o.Feedback = ""
	o.ProgramSources = map[string]string{"program.py": "solver-secret\n"}
	prompt, err := Build(ctx, root, "v1", o, nil)
	if err != nil || !strings.Contains(string(prompt), "Double the input") || strings.Contains(string(prompt), "secret") || strings.Contains(string(prompt), "hidden development") {
		t.Fatalf("unexpected prompt, err=%v", err)
	}
	o.PromptOnly = false
	for _, s := range []string{"old-secret", "revision-secret", "solver-secret"} {
		o.Source = strings.NewReader(" " + s + "\n")
		if _, err := Build(ctx, root, "v1", o, nil); err == nil {
			t.Fatalf("accepted duplicate of %s", s)
		}
	}
	o.Source = nil
	o.Generator = filepath.Join(root, "generator")
	gen := func(_ context.Context, _ string, received []byte) ([]byte, error) {
		if string(received) != string(prompt) {
			t.Error("different generator input")
		}
		return []byte("independent"), nil
	}
	if _, err := Build(ctx, root, "v1", o, gen); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(root, "v1")
	if err != nil || saved.Independent != "independent" || saved.Revised != "revision-secret" || saved.Initial != "old-secret" {
		t.Fatal("lost originals")
	}
	put(t, o.Examples[0], "request.md", "new task")
	if _, err := Build(ctx, root, "v1", o, gen); err == nil {
		t.Fatal("mixed examples from another task")
	}
}

func TestCalibratePairedInputs(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	p := Profile{Version: 1, SkillDigest: "v1", Initial: "old", Revised: "same-bug", Independent: "alternate", Rules: Rules{Output: "out", Format: "file"}}
	if _, err := p.save(ctx, root); err != nil {
		t.Fatal(err)
	}
	put(t, root, "runner", "v1")
	runner := filepath.Join(root, "runner")
	manifest := filepath.Join(root, "cases.json")
	var groups []string
	for i := 1; i <= 3; i++ {
		for _, kind := range []string{"valid", "invalid"} {
			d := filepath.Join(root, fmt.Sprintf("%s%d", kind, i))
			if err := os.Mkdir(d, 0700); err != nil {
				t.Fatal(err)
			}
			put(t, d, "input", fmt.Sprint(i))
			put(t, d, "out", kind)
		}
		groups = append(groups, fmt.Sprintf(`{"valid":["valid%d"],"invalid":["invalid%d"]}`, i, i))
	}
	put(t, root, "cases.json", `{"inputs":["input"],"groups":[`+strings.Join(groups, ",")+`]}`)
	run := func(_ context.Context, _ string, raw []byte) ([]byte, error) {
		var q request
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatal(err)
		}
		val, err := os.ReadFile(filepath.Join(q.Directory, "out"))
		if err != nil {
			t.Fatal(err)
		}
		// Both ordinary checkers invert the answer on every input.
		if (string(val) == "valid") == (q.Source == "alternate") {
			return []byte(`{"verdict":"pass"}`), nil
		}
		return []byte(`{"verdict":"fail","reason":"private observation"}`), nil
	}
	check := func(name, wantStatus, want string) Report {
		t.Helper()
		profile, err := Load(root, "v1")
		if err != nil {
			t.Fatal(err)
		}
		result := profile.Check(ctx, runner, filepath.Join(root, name), 0, run)
		if result.Quality != wantStatus || result.Calibrated.Label != want {
			t.Fatalf("status=%s, result=%+v", result.Quality, result.Calibrated)
		}
		return result
	}
	check("invalid1", "unrated", Unknown)
	q, err := Calibrate(ctx, root, "v1", runner, manifest, run)
	if err != nil || q.Caught != 3 || q.CorrectedMissGroups != 3 || q.CorrectedAlarmGroups != 3 || q.Status != "shadow" {
		t.Fatal(q, err)
	}
	check("valid1", "shadow", Pass)
	report := check("invalid1", "shadow", Fail)
	if err := report.Record(root); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "v1", "shadow.jsonl"))
	if err != nil || strings.Contains(string(b), "private observation") || report.Independent.Reason == "" || report.Calibrated.Reason == "" {
		t.Fatal("record mutated caller or exposed reasons")
	}
	put(t, root, "runner", "v2")
	check("invalid1", "unrated", Unknown)
	put(t, root, "runner", "v1")
	for _, values := range [][2]string{{"2", "2"}, {"4", "5"}} {
		put(t, filepath.Join(root, "valid3"), "input", values[0])
		put(t, filepath.Join(root, "invalid3"), "input", values[1])
		if _, err := Calibrate(ctx, root, "v1", runner, manifest, run); err == nil {
			t.Error("duplicate or mismatched group counted")
		}
	}
	put(t, root, "cases.json", `{"inputs":["input"],"groups":[{"valid":["valid1"],"invalid":["valid1"]}]}`)
	if _, err := Calibrate(ctx, root, "v1", runner, manifest, run); err == nil {
		t.Fatal("same case accepted twice")
	}
	p.Independent = "other"
	if _, err := p.save(ctx, root); err != nil {
		t.Fatal(err)
	}
	check("invalid1", "unrated", Unknown)
}

func TestQualityRequiresEnoughEvidence(t *testing.T) {
	q := Quality{Groups: 2, Valid: 80, Invalid: 80, Caught: 80}
	if q.status() != "insufficient" {
		t.Fatal("inflated support from repeats")
	}
	q.Groups = 58
	if q.status() != "shadow" {
		t.Fatal("early readiness")
	}
	q.Groups++
	if q.status() != "reviewable" {
		t.Fatal("missing review signal")
	}
	for _, breakIt := range []func(*Quality){
		func(q *Quality) { q.FalseAlarms++ }, func(q *Quality) { q.Caught-- },
		func(q *Quality) { q.UnknownGood++ }, func(q *Quality) { q.UnknownBad++ },
	} {
		c := q
		breakIt(&c)
		if c.status() != "rejected" {
			t.Fatal("accepted incorrect or uncertain evidence", c)
		}
	}
}

func TestUnknownAndUnsupportedDisagreement(t *testing.T) {
	root := t.TempDir()
	put(t, root, "runner", "stub")
	runner := filepath.Join(root, "runner")
	put(t, root, "out", "result")
	p := Profile{Rules: Rules{Output: "out", Format: "file"}, Initial: "old", Independent: "new"}
	id, err := runnerDigest(runner)
	if err != nil {
		t.Fatal(err)
	}
	p.quality = &Quality{Profile: p.identity(), Runner: id, Valid: 3, Invalid: 3, Caught: 3, Groups: 3, CorrectedMissGroups: 1}
	verdict := func(v string) Invoke {
		return func(_ context.Context, _ string, b []byte) ([]byte, error) {
			var r request
			if err := json.Unmarshal(b, &r); err != nil {
				t.Fatal(err)
			}
			if r.Source == "old" {
				return []byte(`{"verdict":"pass"}`), nil
			}
			return []byte(v), nil
		}
	}
	for _, raw := range []string{`{"verdict":"fail"}`, `{"verdict":"unknown"}`, `{"verdict":"fail","reason":"proof"}`} {
		result := p.Check(context.Background(), runner, root, 0, verdict(raw))
		if result.Calibrated.Label != Unknown {
			t.Fatal("unsupported override", raw)
		}
	}
	p.quality.CorrectedMissGroups++
	result := p.Check(context.Background(), runner, root, 0, verdict(`{"verdict":"fail","reason":"proof"}`))
	if result.Calibrated.Label != Fail || result.C.Label != Pass || result.D.Label != Unknown {
		t.Fatal("missing independent detection")
	}
	if p.Check(context.Background(), runner, root, 2, nil).Calibrated.Label != Fail {
		t.Fatal("nonzero exit changed")
	}
}
