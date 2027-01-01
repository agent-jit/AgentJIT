package compile

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
)

// The caller supplies one trusted executable. No command, evaluator or project
// path from a trace is executed during learning.
type replayRequest struct {
	Version int    `json:"version"`
	Op      string `json:"op"`
	Skill   string `json:"skill"`
	Workdir string `json:"workdir"`
	Exit    *int   `json:"exit,omitempty"`
	Case    string `json:"case,omitempty"`
	Dir     string `json:"dir,omitempty"`
}

type reply struct {
	Pass        *bool    `json:"pass"`
	Case        string   `json:"case,omitempty"`
	Regressions []string `json:"regressions,omitempty"`
}

type receipt struct {
	Created                                          time.Time
	Skill, Base, Project, Adapter, AdapterHash, Case string
	Regressions                                      []string
}

func adapterHash(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("AJ_REPLAY requires an absolute executable path")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("AJ_REPLAY must be a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return hashBytes(data), nil
}

func (r receipt) ask(ctx context.Context, req replayRequest) (reply, error) {
	var v reply
	if hash, err := adapterHash(r.Adapter); err != nil || hash != r.AdapterHash {
		return v, errors.New("replay adapter changed")
	}
	req.Skill, req.Version = r.Skill, 1
	data, err := json.Marshal(req)
	if err != nil {
		return v, err
	}
	out, err := runAdapter(ctx, filepath.Dir(r.Adapter), []string{r.Adapter}, data)
	if err != nil {
		return v, err
	}
	if err := decode(out, &v); err != nil || v.Pass == nil {
		return v, errors.New("invalid replay verdict")
	}
	return v, nil
}

func (r receipt) validCases() bool {
	if r.Case == "" || strings.TrimSpace(r.Case) != r.Case || len(r.Regressions) == 0 || len(r.Regressions) > 64 {
		return false
	}
	seen := map[string]bool{r.Case: true}
	for _, id := range r.Regressions {
		if id == "" || strings.TrimSpace(id) != id || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

var skillID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// RunProgram executes a reviewed bundle in the caller's project. A negative
// outcome (including a bad answer with exit 0) goes to the original harness.
func RunProgram(ctx context.Context, paths config.Paths, name, adapter string) error {
	if !skillID.MatchString(name) {
		return errors.New("invalid skill name")
	}
	dir := filepath.Join(paths.Skills, name)
	base, err := previousVersion(dir)
	if err != nil {
		return err
	}
	if _, err := readProgram(dir); err != nil {
		return fmt.Errorf("load bundled program: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	r := receipt{Skill: name, Project: cwd, Base: base, Adapter: adapter}
	if adapter != "" {
		r.AdapterHash, err = adapterHash(adapter)
		if err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "bash", "--", filepath.Join(dir, "scripts", name+".sh"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	runErr := runProcess(cmd)
	// Observe after the authoritative result, never feed a shadow verdict
	// into the failure marker, repair search or installation decision.
	if cmd.ProcessState != nil {
		defer observeShadow(ctx, paths, name, base, cwd, os.Getenv("AJ_SHADOW_RUNNER"), cmd.ProcessState.ExitCode())
	}
	if adapter == "" || ctx.Err() != nil || cmd.ProcessState == nil {
		return runErr
	}
	exit := cmd.ProcessState.ExitCode()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	v, err := r.ask(ctx, replayRequest{Op: "check", Workdir: cwd, Exit: &exit})
	if err != nil {
		return err
	}
	if runErr == nil && *v.Pass {
		return nil
	}
	r.Case, r.Regressions, r.Created = v.Case, v.Regressions, time.Now().UTC()
	if !r.validCases() {
		return errors.New("program failed, no distinct regression cases available for repair")
	}
	root := filepath.Join(paths.Root, "repairs")
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	ticket := rand.Text()
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, ticket+".json"), data, 0600); err != nil {
		return err
	}
	return fmt.Errorf("[AgentJIT] repair=%s exit=%d check=%t", ticket, exit, *v.Pass)
}
