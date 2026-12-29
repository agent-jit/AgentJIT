package bench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agent-jit/agentjit/internal/stats"
)

// Only the tools and the caller are simulated. Each invocation uses a new
// process, the real CLI, the default compiler, the generated script and normal
// hook JSON. The external checks below are never supplied to the compiler.
type hookCaller struct {
	dir, home, script string
	env               []string
	steps             []string
}

func putFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (h hookCaller) aj(t *testing.T, input any, args ...string) string {
	t.Helper()
	cmd := exec.Command(filepath.Join(h.home, "bin", "aj"), args...)
	cmd.Dir, cmd.Env = h.dir, h.env
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = bytes.NewReader(raw)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("aj %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (h hookCaller) tool(t *testing.T, id, command string, want int) string {
	t.Helper()
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir, cmd.Env = h.dir, h.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
		t.Fatalf("%s: %v, expected exit %d\n%s\n%s", command, err, want, stdout.String(), stderr.String())
	}
	hook := map[string]any{"cwd": h.dir, "session_id": id, "hook_event_name": "PostToolUse",
		"tool_name": "Bash", "tool_input": map[string]string{"command": command},
		"tool_response": map[string]any{"stdout": stdout.String(), "exit_code": want}}
	if want != 0 {
		hook["hook_event_name"], hook["error"] = "PostToolUseFailure", stderr.String()
	}
	h.aj(t, hook, "ingest")
	return stderr.String()
}

func (h hookCaller) end(t *testing.T, id string) {
	t.Helper()
	h.aj(t, map[string]string{"cwd": h.dir, "session_id": id, "hook_event_name": "SessionEnd"}, "ingest")
}

// Keep the audit log separate from the simulated remote state. A scale can
// take effect even when its acknowledgement is lost.
const localOps = `#!/bin/sh
set -eu
tool=$0
if [ "$0" = "$HOME/bin/kubectl" ]; then tool=kubectl; fi
echo "$tool $*" >> calls
if [ "$1" = scale ]; then
  echo "$3" > desired
  rm -f ready
fi
if [ -s fault ]; then
  read -r op mode code < fault
  if [ "$op" = "$1" ] || [ "$op" = "$2" ]; then
    if [ "$mode" != persistent ]; then rm fault; fi
    if [ "$mode" = partial ]; then echo "partial result"; fi
    if [ "$mode" = mismatch ]; then touch mismatch; fi
    if [ "$mode" = tail ]; then touch tail; fi
    echo "HTTP $code" >&2
    exit 28
  fi
fi
if [ -f mismatch ]; then rm mismatch; echo "unexpected result"; exit 0; fi
case "$1 $2" in
  "rollout status") cp desired ready; echo 'rollout complete' ;;
  "get pods") cat ready ;;
  "get deployments")
    if [ -f tail ]; then echo stale; else cat ready; fi ;;
  "run list") echo '123 failed' ;;
  "run view") echo 'test suite failed' > report; cat report ;;
esac
`

func newCaller(t *testing.T, aj string, steps []string) hookCaller {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, err := (AKSOpsFixture{}).Generate(home, 2)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(aj, filepath.Join(bin, "aj")); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(bin, "claude"), "#!/bin/sh\ntouch \"$HOME/unexpected-model-call\"\nexit 1\n")
	h := hookCaller{dir: task.RepoDir, home: home, steps: steps,
		env: []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home}}
	for _, tool := range []string{"az", "kubectl", "gh"} {
		putFile(t, filepath.Join(h.dir, "bin", tool), localOps)
	}
	putFile(t, filepath.Join(bin, "kubectl"), localOps)
	h.aj(t, nil, "init", "--local")
	for i := range 4 {
		id := fmt.Sprintf("history-%d", i)
		for _, step := range steps {
			h.tool(t, id, step, 0)
		}
		h.end(t, id)
	}
	out := h.aj(t, nil, "compile")
	scripts, err := filepath.Glob(filepath.Join(home, ".aj", "skills", "*", "scripts", "*.sh"))
	if err != nil || len(scripts) != 1 {
		t.Fatalf("scripts=%v err=%v\n%s", scripts, err, out)
	}
	h.script = scripts[0]
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(home, "unexpected-model-call")); !os.IsNotExist(err) {
			t.Error("unexpected model call")
		}
	})
	return h
}

func (h hookCaller) invoke(t *testing.T, id, fault string, code int, expected ...int) string {
	t.Helper()
	putFile(t, filepath.Join(h.dir, "calls"), "")
	putFile(t, filepath.Join(h.dir, "fault"), fault+"\n")
	msg := h.tool(t, id, fmt.Sprintf("bash %q", h.script), code)
	got := strings.Split(strings.TrimSpace(readFile(t, filepath.Join(h.dir, "calls"))), "\n")
	var want []string
	for _, n := range expected {
		want = append(want, h.steps[n-1])
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s calls %q, want %q", id, got, want)
	}
	return msg
}

func (h hookCaller) checkStats(t *testing.T, learned, matched, suspended int) {
	t.Helper()
	var got stats.Aggregated
	data := h.aj(t, nil, "stats", "--json")
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("stats %s: %v", data, err)
	}
	if got.RecoveryLearned != learned || got.RecoveryMatched != matched || got.RecoverySuspended != suspended || got.SkillSuccesses != 0 {
		t.Fatalf("unexpected stats: %s", data)
	}
}

func TestAKSOpsRecovery(t *testing.T) {
	h := newCaller(t, buildAJ(t), (AKSOpsFixture{}).commands(2))
	const fault = "rollout once 503"
	for i := range 5 {
		id := fmt.Sprintf("baseline-%d", i)
		h.invoke(t, id, fault, 28, 1, 2, 3)
		h.end(t, id)
	}
	t.Log("aksops: 0/5 automatic completions before a repair")
	// Same budget and fault with no completed repair. Repeated failures alone
	// must never unlock a retry. Each bad repair must leave the next run cold.
	for i, repair := range [][]int{nil, {3}, {3, 3, 4}, {2, 3, 4}, {3, 4}} {
		id := fmt.Sprintf("control-%d", i)
		msg := h.invoke(t, id, fault, 28, 1, 2, 3)
		if !strings.Contains(msg, "HTTP 503") || !strings.Contains(msg, "failed_step=3 total=4 completed=2 exit=28") {
			t.Fatal(msg)
		}
		if i == 4 {
			// Exit zero with an output that differs from the training reads.
			putFile(t, filepath.Join(h.dir, "mismatch"), "")
			putFile(t, filepath.Join(h.dir, "ready"), "--replicas=4\n")
		}
		for _, step := range repair {
			h.tool(t, id, h.steps[step-1], 0)
		}
		h.end(t, id)
	}
	h.checkStats(t, 0, 0, 0)
	const id = "caller-recovery"
	h.invoke(t, id, fault, 28, 1, 2, 3)
	if got := readFile(t, filepath.Join(h.dir, "desired")); got != "--replicas=4\n" {
		t.Fatal(got)
	}
	h.aj(t, map[string]any{"cwd": h.dir, "session_id": id, "hook_event_name": "PostToolUse",
		"tool_name": "Read", "tool_input": map[string]string{"file_path": h.script}, "tool_response": readFile(t, h.script)}, "ingest")
	for _, cmd := range h.steps[2:] {
		h.tool(t, id, cmd, 0)
	}
	h.checkStats(t, 0, 0, 0)
	h.end(t, id)

	for i := range 5 {
		id := fmt.Sprintf("reuse-%d", i)
		if msg := h.invoke(t, id, fault, 0, 1, 2, 3, 3, 4); msg != "" {
			t.Fatalf("unexpected error after recovery: %s", msg)
		}
		if got := readFile(t, filepath.Join(h.dir, "ready")); got != "--replicas=4\n" {
			t.Fatal(got)
		}
		h.end(t, id)
	}
	t.Log("aksops: learned once, 5/5 fresh processes recovered with exactly one scale and ready=4")
	for i, other := range []string{"rollout once 504", "rollout once 403", "rollout partial 503"} {
		h.invoke(t, fmt.Sprintf("unseen-%d", i), other, 28, 1, 2, 3)
	}
	h.invoke(t, "write-lost", "scale once 503", 28, 1, 2)
	h.invoke(t, "other-read", "get once 503", 28, 1, 2, 3, 4)
	// A different executable, script or configuration must get a cold result.
	for i, path := range []string{filepath.Join(h.dir, "bin", "kubectl"), h.script} {
		original := readFile(t, path)
		putFile(t, path, original+"\n# revised\n")
		h.invoke(t, fmt.Sprintf("changed-%d", i), fault, 28, 1, 2, 3)
		putFile(t, path, original)
	}
	other := h
	other.env = append(slices.Clone(h.env), "KUBECONFIG=/tmp/other-context")
	other.invoke(t, "changed-env", fault, 28, 1, 2, 3)
	other.env = []string{"HOME=" + h.home, "PATH=/usr/bin:/bin"}
	other.invoke(t, "missing-aj", fault, 28, 1, 2, 3)
	h.invoke(t, "persistent", "rollout persistent 503", 28, 1, 2, 3, 3)
	h.invoke(t, "suspended", fault, 28, 1, 2, 3)
	h.checkStats(t, 1, 5, 1)
}

func TestGHRunRecovery(t *testing.T) {
	h := newCaller(t, buildAJ(t), []string{"./bin/gh run list", "./bin/gh run view 123 --log-failed"})
	const fault = "view once 429"
	for i := range 5 {
		id := fmt.Sprintf("baseline-%d", i)
		h.invoke(t, id, fault, 28, 1, 2)
		h.end(t, id)
	}
	t.Log("gh run: 0/5 automatic completions before a repair")
	h.invoke(t, "repair", fault, 28, 1, 2)
	h.tool(t, "repair", h.steps[1], 0)
	h.end(t, "repair")
	for i := range 5 {
		if err := os.Remove(filepath.Join(h.dir, "report")); err != nil {
			t.Fatal(err)
		}
		h.invoke(t, fmt.Sprintf("replay-%d", i), fault, 0, 1, 2, 2)
		if got := readFile(t, filepath.Join(h.dir, "report")); got != "test suite failed\n" {
			t.Fatal(got)
		}
	}
	t.Log("gh run: learned once, 5/5 fresh processes retrieved the expected failure log")
	h.invoke(t, "silent-wrong", "view mismatch 429", 65, 1, 2, 2)
	h.invoke(t, "suspended", fault, 28, 1, 2)
	h.checkStats(t, 1, 5, 1)
}

// Local analogue of K8s AI Bench tasks/scale-deployment. The upstream task
// starts with one replica and requires two available. This exercises a
// different namespace, program, step number and a PATH-resolved CLI. It
// does not run the upstream benchmark or connect to Kubernetes.
func TestScaleRecovery(t *testing.T) {
	h := newCaller(t, buildAJ(t), []string{
		"kubectl scale deployment/web-app --replicas=2 -n scale-test",
		"kubectl rollout status deployment/web-app -n scale-test",
		"kubectl get deployments -n scale-test",
	})
	const fault = "rollout once 503"
	reset := func() {
		putFile(t, filepath.Join(h.dir, "desired"), "--replicas=1\n")
		putFile(t, filepath.Join(h.dir, "ready"), "--replicas=1\n")
	}
	for i := range 5 {
		reset()
		id := fmt.Sprintf("baseline-%d", i)
		h.invoke(t, id, fault, 28, 1, 2)
		h.end(t, id)
	}
	reset()
	h.invoke(t, "cold", fault, 28, 1, 2)
	for _, cmd := range h.steps[1:] {
		h.tool(t, "cold", cmd, 0)
	}
	h.end(t, "cold")
	for i := range 5 {
		reset()
		h.invoke(t, fmt.Sprintf("reuse-%d", i), fault, 0, 1, 2, 2, 3)
		if got := readFile(t, filepath.Join(h.dir, "ready")); got != "--replicas=2\n" {
			t.Fatal(got)
		}
	}
	t.Log("local scale-deployment: 0/5 before repair, 5/5 after, one scale and ready=2")
	h.invoke(t, "tail", "rollout tail 503", 65, 1, 2, 2, 3)
	h.invoke(t, "after-tail", fault, 28, 1, 2)
	h.checkStats(t, 1, 5, 1)
}
