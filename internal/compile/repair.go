package compile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/agent-jit/agentjit/internal/search"
	"github.com/agent-jit/agentjit/internal/trace"
)

var repairMarker = regexp.MustCompile(`\[AgentJIT\] repair=([A-Z2-7]{26,64})\b`)

// FinishRepair runs only on the synchronous, caller-enabled SessionEnd path.
// A marker references a locally issued receipt. A command in a log cannot
// enable replay, choose the adapter, or change the regression set.
func FinishRepair(ctx context.Context, paths config.Paths, end ingest.Event, adapter string) error {
	if adapter == "" || end.EventType != "session_end" || !validName(end.SessionID) {
		return nil
	}
	events, err := readSession(paths.SessionLogFile(end.DateKey(), end.SessionID), time.Time{}, true)
	if err != nil {
		return err
	}
	var ticket string
	var start int
	for i, e := range events {
		if e.EventType == "session_end" && i != len(events)-1 {
			return nil
		}
		if e.EventType != "post_tool_use_failure" || e.ToolName != "Bash" {
			continue
		}
		match := repairMarker.FindAllStringSubmatch(e.Error, -1)
		if len(match) == 0 {
			match = repairMarker.FindAllStringSubmatch(e.ToolResponseSummary, -1)
		}
		if len(match) == 0 {
			continue
		}
		if ticket != "" || len(match) != 1 {
			return nil
		}
		ticket, start = match[0][1], i
	}
	if ticket == "" {
		return nil
	}
	root := filepath.Join(paths.Root, "repairs")
	path := filepath.Join(root, ticket+".json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var r receipt
	if err := decode(data, &r); err != nil {
		return err
	}
	failure := events[start]
	if !skillID.MatchString(r.Skill) || field(failure, "command") != "aj run "+r.Skill ||
		!r.validCases() || r.Adapter != adapter || r.Project != end.WorkingDirectory ||
		failure.Timestamp.Before(r.Created) || end.Timestamp.Before(failure.Timestamp) || end.Timestamp.Sub(r.Created) > time.Hour {
		return nil
	}
	for _, e := range events[start:] {
		if e.SessionID != end.SessionID || e.WorkingDirectory != r.Project || e.Harness != end.Harness {
			return nil
		}
	}
	active := filepath.Join(paths.Skills, r.Skill)
	if digest, err := previousVersion(active); err != nil || digest != r.Base {
		return errors.New("repair base changed")
	}
	p, err := readProgram(active)
	if err != nil {
		return err
	}
	if !captureRepair(p, events[start+1:]) {
		return nil
	}
	// Atomically consume the receipt once. Keep both versions and evidence
	// outside of the active skill, including on a failed regression.
	work, err := os.MkdirTemp(root, "trial-")
	if err != nil {
		return err
	}
	if err := os.Rename(path, filepath.Join(work, "receipt.json")); err != nil {
		_ = os.Remove(work)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return r.verify(ctx, work, active, p)
}

func captureRepair(p *trace.Program, events []ingest.Event) bool {
	before := maps.Clone(p.Sources)
	tested := false
	for _, e := range events {
		if e.EventType == "session_end" {
			return tested && len(before) == len(p.Sources) && !maps.Equal(before, p.Sources)
		}
		if !succeeded(e) {
			return false
		}
		if e.ToolName == "Read" {
			continue
		}
		if tested {
			return false
		}
		if e.ToolName == "Bash" && field(e, "command") == p.Command {
			tested = true
		} else if !applySource(p.Sources, e) {
			return false
		}
	}
	return false
}

func (r receipt) verify(ctx context.Context, work, active string, p *trace.Program) error {
	generate := func(_ context.Context, dir string, step search.Step, _ search.Verdict) error {
		if step.Round > 0 {
			return writeProgram(dir, p, r.Base)
		}
		if err := os.CopyFS(dir, os.DirFS(active)); err != nil {
			return err
		}
		if hash, err := search.Digest(dir); err != nil || hash != r.Base {
			return errors.New("repair base changed during copy")
		}
		return nil
	}
	evaluate := func(ctx context.Context, dir string, phase search.Phase) (search.Verdict, error) {
		ids := []string{r.Case}
		if phase == search.Holdout {
			ids = r.Regressions
		}
		for _, id := range ids {
			pass, err := r.replay(ctx, dir, id)
			if err != nil {
				return search.Verdict{}, err
			}
			if !pass {
				return search.Verdict{Feedback: "failed " + id}, nil
			}
		}
		return search.Verdict{Pass: true, Score: 1}, nil
	}
	target := 1.0
	result, err := search.Run(ctx, work, search.Plan{Rounds: 1, Width: 1, Target: &target}, generate, evaluate)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, "result.json"), data, 0600); err != nil {
		return err
	}
	if result.Selected != 2 {
		fmt.Fprintf(os.Stderr, "[AgentJIT] kept %s (repair unverified), see %s\n", r.Skill, work)
		return nil
	}
	next := result.Attempts[result.Selected-1]
	if err := install(ctx, next.Dir(work), active, r.Base, next.Digest); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "[AgentJIT] promoted %s after %d regression checks\n", r.Skill, len(r.Regressions))
	return nil
}

func (r receipt) replay(ctx context.Context, dir, id string) (bool, error) {
	root, err := os.MkdirTemp("", "aj-replay-")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(root) }()
	copyDir := filepath.Join(root, "skill")
	if err := os.CopyFS(copyDir, os.DirFS(dir)); err != nil {
		return false, err
	}
	cwd := filepath.Join(root, "work")
	if err := os.Mkdir(cwd, 0700); err != nil {
		return false, err
	}
	v, err := r.ask(ctx, replayRequest{Op: "replay", Case: id, Workdir: cwd, Dir: copyDir})
	if err != nil {
		return false, err
	}
	if v.Case != id {
		return false, errors.New("replay case mismatch")
	}
	return *v.Pass, nil
}
