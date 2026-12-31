package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/search"
)

var observation = regexp.MustCompile(`(?m)^\[AgentJIT\] observe:([0-9a-f]{64}):([A-Z2-7]+)$`)

// ScriptPath recognizes a direct invocation or Bash plus a literal path.
// Never parse or expand an arbitrary shell command here.
func ScriptPath(invocation string) string {
	script := strings.TrimPrefix(invocation, "bash ")
	if len(script) > 1 && (script[0] == '\'' || script[0] == '"') && script[0] == script[len(script)-1] {
		script = script[1 : len(script)-1]
	}
	return script
}

// Observe is called on a complete, ordered handoff transcript. The script
// supplied an opaque receipt on the original failure. Only a completed
// recovery from that same script and directory can consume it.
func Observe(paths config.Paths, project, invocation, failure string, repaired []Call) error {
	matches := observation.FindAllStringSubmatch(failure, 2)
	if len(matches) != 1 {
		return nil
	}
	key, ticket := matches[0][1], matches[0][2]
	r, ok := load(paths, key)
	if !ok || r.Ticket != ticket || r.State != pending || time.Since(r.At) < 0 || time.Since(r.At) > time.Hour ||
		r.Contract.Project != Digest(project) || !r.Contract.canRetry(r.Step) {
		return nil
	}
	marker := fmt.Sprintf("[AgentJIT] failed_step=%d total=%d completed=%d exit=%d", r.Step, len(r.Contract.Steps), r.Step-1, r.Exit)
	if !strings.Contains(failure, matches[0][0]+"\n\n"+marker+"\n") && !strings.HasSuffix(strings.TrimSpace(failure), matches[0][0]+"\n\n"+marker) {
		return nil
	}
	script := ScriptPath(invocation)
	if !filepath.IsAbs(script) {
		return nil
	}
	name, c := active(paths, script)
	if name != r.Skill || c == nil || c.Script != r.Contract.Script || c.Project != r.Contract.Project ||
		!slices.Equal(c.Steps, r.Contract.Steps) || !slices.Equal(c.Outputs, r.Contract.Outputs) {
		return nil
	}

	selected, err := selectPolicy(filepath.Dir(statePath(paths, key)), *c, r.Step, repaired)
	if err != nil || !selected {
		return err
	}
	current, ok := load(paths, key)
	if !ok || current.Ticket != ticket || current.State != pending {
		return nil
	}
	r.State = enabled
	r.Ticket = ""
	r.At = time.Now().UTC()
	return save(paths, key, r)
}

// Compete the current stop policy against the observed read retry. Candidates
// contain digests only. Select on the ordered commands. Reserve the stable
// outputs for the final check. This separates two kinds of evidence from
// the same history, not two independent datasets.
func selectPolicy(parent string, c Contract, step int, repair []Call) (bool, error) {
	if !c.canRetry(step) {
		return false, nil
	}
	dir, err := os.MkdirTemp(parent, ".evaluate-")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	generate := func(_ context.Context, path string, s search.Step, _ search.Verdict) error {
		var actions []Call
		if s.Parent != 0 {
			for _, cmd := range repair {
				if !IsRead(cmd.Command) {
					actions = nil
					break
				}
				actions = append(actions, Call{Command: Digest(cmd.Command), Output: cmd.Output})
			}
		}
		data, err := json.Marshal(actions)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, "actions.json"), data, 0600)
	}
	evaluate := func(_ context.Context, path string, phase search.Phase) (search.Verdict, error) {
		data, err := os.ReadFile(filepath.Join(path, "actions.json"))
		if err != nil {
			return search.Verdict{}, err
		}
		var actions []Call
		if err = json.Unmarshal(data, &actions); err != nil {
			return search.Verdict{}, err
		}
		expected := c.Steps[step-1:]
		if len(actions) != len(expected) {
			return search.Verdict{Feedback: "incomplete or extra calls"}, nil
		}
		for i, call := range actions {
			if call.Command != expected[i] {
				return search.Verdict{Feedback: "unexpected read or order"}, nil
			}
			if phase == search.Holdout {
				if want := c.Outputs[step-1+i]; want != "" && want != call.Output {
					return search.Verdict{Feedback: "output disagrees with successful history"}, nil
				}
			}
		}
		return search.Verdict{Pass: true, Score: 1}, nil
	}
	result, err := search.Run(context.Background(), dir, search.Plan{Rounds: 1, Width: 1}, generate, evaluate)
	return result.Selected == 2, err
}
