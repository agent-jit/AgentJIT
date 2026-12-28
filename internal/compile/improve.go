package compile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/search"
)

// Improvement commands are read only from an explicitly named file. Neither
// automatic compilation nor a project's working directory can enable them.
type improvement struct {
	search.Plan
	Version        int      `json:"version"`
	Skill          string   `json:"skill"`
	Goal           string   `json:"goal"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	Generator      []string `json:"generator,omitempty"`
	Evaluator      []string `json:"evaluator"`
	UseClaude      bool     `json:"use_claude,omitempty"`
}

func decode(data []byte, v any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected a single JSON object")
	}
	return nil
}

func readImprovement(file string) (improvement, error) {
	var p improvement
	b, err := os.ReadFile(file)
	if err != nil {
		return p, err
	}
	if err := decode(b, &p); err != nil {
		return p, err
	}
	if p.Version != 1 || !validName(p.Skill) || len(p.Evaluator) == 0 || p.Evaluator[0] == "" {
		return p, errors.New("expected version 1, one skill name and an evaluator command")
	}
	if p.TimeoutSeconds <= 0 || p.TimeoutSeconds > 86400 {
		return p, errors.New("timeout_seconds must be between 1 and 86400")
	}
	if p.Rounds < 0 || p.Width < 0 || p.Rounds > 0 && (p.Width < 1 || p.Rounds > 1000/p.Width) {
		return p, errors.New("specify 0 to 1000 revisions using rounds and width")
	}
	if len(p.Generator) > 0 && p.Generator[0] == "" {
		return p, errors.New("empty generator command")
	}
	if p.Rounds > 0 && ((len(p.Generator) > 0) == p.UseClaude || strings.TrimSpace(p.Goal) == "") {
		return p, errors.New("revisions require a goal and exactly one of generator or use_claude")
	}
	return p, nil
}

type ImprovementReport struct {
	search.Result
	Skill        string  `json:"skill"`
	Directory    string  `json:"directory"`
	Applied      bool    `json:"applied"`
	DurationMS   int64   `json:"duration_ms"`
	ClaudeCalls  int     `json:"claude_calls"`
	ModelCostUSD float64 `json:"claude_cost_usd"`
	Failure      string  `json:"failure,omitempty"`
}

// Improve searches copies of one existing AJ skill without consuming logs.
// Only an explicit apply request can replace the installed version.
func Improve(ctx context.Context, paths config.Paths, file string, apply bool) (report ImprovementReport, err error) {
	start := time.Now()
	p, err := readImprovement(file)
	if err != nil {
		return report, fmt.Errorf("search plan: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSeconds)*time.Second)
	defer cancel()
	home, err := filepath.Abs(paths.Root)
	if err != nil {
		return report, err
	}
	active := filepath.Join(home, "skills", p.Skill)
	prior, err := previousVersion(active)
	if err != nil {
		return report, err
	}
	if prior == "" {
		return report, fmt.Errorf("no generated skill %q, run aj compile first", p.Skill)
	}
	runs := filepath.Join(home, "search")
	if err := os.MkdirAll(runs, 0700); err != nil {
		return report, err
	}
	root, err := os.MkdirTemp(runs, "run-")
	if err != nil {
		return report, err
	}
	report.Directory, report.Skill = root, p.Skill
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
		if err != nil {
			report.Failure = err.Error()
		}
		if saveErr := saveReport(report); saveErr != nil {
			log.Printf("[AJ] Could not save search report: %v", saveErr)
		}
	}()
	cwd := filepath.Dir(file)
	generate := func(ctx context.Context, dir string, s search.Step, prev search.Verdict) error {
		if s.Parent == 0 {
			if err := os.CopyFS(dir, os.DirFS(active)); err != nil {
				return err
			}
			got, err := search.Digest(dir)
			if err != nil {
				return err
			}
			if got != prior {
				return errors.New("skill changed while copying the seed")
			}
			return nil
		}
		if p.UseClaude {
			report.ClaudeCalls++
			cost, err := reviseClaude(ctx, dir, p.Goal, prev)
			report.ModelCostUSD += cost
			return err
		}
		data, err := json.Marshal(map[string]any{"version": 1, "dir": dir, "goal": p.Goal, "step": s, "previous": prev})
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, p.Generator[0], p.Generator[1:]...)
		cmd.Dir = cwd
		cmd.Stdin = bytes.NewReader(data)
		cmd.Stderr = os.Stderr
		return runProcess(cmd)
	}
	evaluate := func(ctx context.Context, dir string, phase search.Phase) (search.Verdict, error) {
		if err := checkSkill(dir); err != nil {
			return search.Verdict{Feedback: err.Error()}, nil
		}
		data, err := json.Marshal(map[string]any{"version": 1, "dir": dir, "phase": phase})
		if err != nil {
			return search.Verdict{}, err
		}
		out, err := runAdapter(ctx, cwd, p.Evaluator, data)
		if err != nil {
			return search.Verdict{}, err
		}
		var response struct {
			Pass     *bool    `json:"pass"`
			Score    *float64 `json:"score"`
			Feedback string   `json:"feedback"`
		}
		if err := decode(out, &response); err != nil {
			return search.Verdict{}, err
		}
		if response.Pass == nil || response.Score == nil {
			return search.Verdict{}, errors.New("evaluator must return pass and score")
		}
		return search.Verdict{Pass: *response.Pass, Score: *response.Score, Feedback: response.Feedback}, nil
	}
	report.Result, err = search.Run(ctx, root, p.Plan, generate, evaluate)
	if err != nil {
		return report, err
	}
	if report.Selected == 0 {
		return report, errors.New("no skill passed development and held-out checks")
	}
	winner := report.Attempts[report.Selected-1]
	got, err := search.Digest(winner.Dir(root))
	if err != nil || got != winner.Digest {
		report.Selected = 0
		return report, errors.New("selected skill changed during evaluation")
	}
	if !apply || winner.ID == 1 {
		return report, nil
	}
	if err := install(ctx, winner.Dir(root), active, prior, winner.Digest); err != nil {
		return report, err
	}
	report.Applied = true
	if os.Getenv("AJ_HOME") == "" {
		linkGlobal(paths, p.Skill)
	}
	return report, nil
}

func saveReport(report ImprovementReport) error {
	f, err := os.OpenFile(filepath.Join(report.Directory, "result.json"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(report), f.Close())
}

// Commands run directly, without shell expansion, in the plan's directory.
// They are trusted project code. A directory copy provides no OS isolation.
func runAdapter(ctx context.Context, cwd string, argv []string, request []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Stdin = bytes.NewReader(request)
	cmd.Stderr = os.Stderr
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := runProcess(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("running %q: %w", argv[0], err)
	}
	return out.Bytes(), nil
}

func reviseClaude(ctx context.Context, dir, goal string, previous search.Verdict) (float64, error) {
	prompt := fmt.Sprintf(`Revise the skill in this directory in place. Keep SKILL.md, metadata.json and the skill name. Only edit files here. Do not run commands.
Preserve the recovery instructions and return failures to the calling agent with the original stderr and exit status. Keep step numbers and totals accurate after edits. Do not launch an agent or automatically replay writes.
Goal: %s
Previous checks passed: %t. Score: %g. Development feedback: %s`, goal, previous.Pass, previous.Score, previous.Feedback)
	out, err := runAdapter(ctx, dir, []string{"claude", "--print", "--output-format", "json", "--tools", "Read,Write,Edit,Glob,Grep", "--allowedTools", "Read,Write,Edit,Glob,Grep", "-p", prompt}, nil)
	if err != nil {
		return 0, err
	}
	output, err := parseClaudeOutput(out)
	if err != nil {
		return 0, err
	}
	if output.IsError {
		return output.TotalCostUSD, errors.New("revision failed according to Claude")
	}
	return output.TotalCostUSD, nil
}
