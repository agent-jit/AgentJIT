package compile

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/evaluator"
	"github.com/agent-jit/agentjit/internal/trace"
)

func profileRoot(paths config.Paths, name string) string {
	return filepath.Join(paths.Root, "evaluators", name)
}

func programVersion(paths config.Paths, name string) (string, *trace.Program, error) {
	if !skillID.MatchString(name) {
		return "", nil, errors.New("invalid skill name")
	}
	dir := filepath.Join(paths.Skills, name)
	id, err := previousVersion(dir)
	if err != nil {
		return "", nil, err
	}
	program, err := readProgram(dir)
	if err != nil {
		return "", nil, err
	}
	return id, program, nil
}

// Limit the agent/runner response even when it emits unbounded output.
type boundedOutput struct{ buf bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 65536 {
		return 0, errors.New("evaluator response too large")
	}
	return b.buf.Write(p)
}

func invokeEvaluator(ctx context.Context, exe string, input []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdin = bytes.NewReader(input)
	var output boundedOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	if err := runProcess(cmd); err != nil {
		return nil, err
	}
	return output.buf.Bytes(), nil
}

func BuildEvaluator(ctx context.Context, paths config.Paths, name string, opt evaluator.Options) ([]byte, error) {
	id, program, err := programVersion(paths, name)
	if err != nil {
		return nil, err
	}
	if opt.Output == "" {
		opt.Output = program.Output
	}
	if opt.Output == "" {
		return nil, errors.New("no single output inferred, specify --output")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	opt.ProgramSources = program.Sources
	return evaluator.Build(ctx, profileRoot(paths, name), id, opt, invokeEvaluator)
}

func CheckEvaluator(ctx context.Context, paths config.Paths, name, runner, dir string, exit int) (evaluator.Report, error) {
	id, _, err := programVersion(paths, name)
	if err != nil {
		return evaluator.Report{}, err
	}
	p, err := evaluator.Load(profileRoot(paths, name), id)
	if err != nil {
		return evaluator.Report{}, err
	}
	return p.Check(ctx, runner, dir, exit, invokeEvaluator), nil
}

func observeShadow(ctx context.Context, paths config.Paths, name, id, cwd, runner string, exit int) {
	root := profileRoot(paths, name)
	p, err := evaluator.Load(root, id)
	if err != nil {
		return
	}
	report := p.Check(ctx, runner, cwd, exit, invokeEvaluator)
	_ = report.Record(root)
}

func CalibrateEvaluator(ctx context.Context, paths config.Paths, name, file string) (evaluator.Quality, error) {
	id, _, err := programVersion(paths, name)
	if err != nil {
		return evaluator.Quality{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return evaluator.Calibrate(ctx, profileRoot(paths, name), id, os.Getenv("AJ_SHADOW_RUNNER"), file, invokeEvaluator)
}
