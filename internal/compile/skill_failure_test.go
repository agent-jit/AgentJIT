package compile

import (
	"bytes"
	"os/exec"
	"testing"

	"github.com/agent-jit/agentjit/internal/trace"
)

func TestBashSkillReturnsErrorToCaller(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("requires Bash")
	}
	for _, tc := range []struct {
		name           string
		first, second  string
		code           int
		stdout, stderr string
	}{
		{"plain", "echo accepted", `bash -c 'echo "service unavailable" >&2; exit 28'`,
			28, "accepted\n", "service unavailable\n\n[AgentJIT] failed_step=2 total=3 completed=1 exit=28\n"},
		{"explicit-exit", `printf "no permission" >&2; exit 77`, "echo skipped",
			77, "", "no permission\n[AgentJIT] failed_step=1 total=3 completed=0 exit=77\n"},
		{"pipefail", "echo accepted", `(exit 34) | cat`,
			34, "accepted\n", "\n[AgentJIT] failed_step=2 total=3 completed=1 exit=34\n"},
		{"cleanup", `trap 'echo cleanup' EXIT`, "exit 44",
			44, "cleanup\n", ""},
		{"success", "echo accepted", `echo "notice" >&2`,
			0, "accepted\nlater\n", "notice\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := generateBashScript([]trace.PatternStep{
				{ToolName: "Bash", Template: tc.first},
				{ToolName: "Read", Template: "omitted"},
				{ToolName: "Bash", Template: tc.second},
				{ToolName: "Bash", Template: "echo later"},
			})
			cmd := exec.Command(bash, "--noprofile", "--norc", "-c", script, "skill", "private-value")
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PATH=/usr/bin:/bin"}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code ||
				string(stdout) != tc.stdout || stderr.String() != tc.stderr {
				t.Fatalf("got %v (err %v), stdout %q, stderr %q", cmd.ProcessState, err, stdout, stderr.String())
			}
		})
	}
}

func TestBashUsageFailureHasNoStep(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("requires Bash")
	}
	script := generateBashScript([]trace.PatternStep{{
		ToolName: "Bash", Template: "echo started", Parameters: []trace.Parameter{{Name: "NAME"}},
	}})
	cmd := exec.Command(bash, "--noprofile", "--norc", "-c", script, "skill")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err == nil || string(out) != "Usage: skill NAME\n" {
		t.Fatalf("expected only usage, got %q (%v)", out, err)
	}
}
