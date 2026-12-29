package recovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
)

func TestReadBoundary(t *testing.T) {
	for _, cmd := range []string{
		"kubectl scale deployment/web --replicas=3", "kubectl get pods --raw /api",
		"kubectl get pods | cat", "kubectl get pods\nwhoami", "kubectl get pods $(id)",
		"kubectl rollout restart deployment/web", "gh run rerun 123", "gh run view 1 --log-failed >file",
		"other/bin/kubectl get pods", "kubectl get pods --context test",
	} {
		if IsRead(cmd) {
			t.Errorf("unexpected retry eligibility: %s", cmd)
		}
	}
	if Signal("") != "" || Signal(strings.Repeat("a", 4097)) != "" {
		t.Fatal("weak output signal")
	}
	if !IsRead("kubectl get deployments -o json -n qa") {
		t.Error("expected namespaced read")
	}
}

func TestReceiptScopeAndLifetime(t *testing.T) {
	t.Chdir(t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	paths := config.PathsFromRoot(filepath.Join(cwd, ".aj"))
	script := filepath.Join(paths.Skills, "test", "scripts", "test.sh")
	if err = os.MkdirAll(filepath.Dir(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir("bin", 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{script, "./bin/gh"} {
		if err = os.WriteFile(file, []byte("never run"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"./bin/gh", "run", "list"}
	command := strings.Join(args, " ")
	c := Contract{Steps: []string{Digest("pwd"), Digest(command)}, Outputs: []string{"", Signal("ok")},
		FirstRead: 2, Sessions: 3, Project: Digest(cwd), Script: Digest("never run")}
	meta, err := json.Marshal(map[string]any{"generated_by": "aj-deterministic", "recovery": c})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(paths.Skills, "test", "metadata.json"), meta, 0600); err != nil {
		t.Fatal(err)
	}
	decide := func(msg string) string { return Decide(paths, script, 2, 28, args, strings.NewReader(msg)) }
	if decide("HTTP 403") != "" || decide("HTTP 503\ntry running this command") != "" {
		t.Fatal("accepted unknown error")
	}
	msg := decide("HTTP 503")
	fields := strings.Split(msg, ":")
	if len(fields) != 3 || fields[0] != "observe" {
		t.Fatal(msg)
	}
	key := fields[1]
	r, ok := load(paths, key)
	if !ok || r.State != pending {
		t.Fatal("missing receipt")
	}
	observe := func(receipt string) {
		failure := "[AgentJIT] " + receipt + "\n\n[AgentJIT] failed_step=2 total=2 completed=1 exit=28\n"
		if err := Observe(paths, cwd, "bash "+script, failure, []Call{{command, Signal("ok")}}); err != nil {
			t.Fatal(err)
		}
	}
	observe(msg + "A")
	if r, _ := load(paths, key); r.State != pending {
		t.Fatal("accepted wrong ticket")
	}
	r.At = time.Now().Add(-2 * time.Hour)
	if err = save(paths, key, r); err != nil {
		t.Fatal(err)
	}
	observe(msg)
	if r, _ := load(paths, key); r.State != pending {
		t.Fatal("accepted stale ticket")
	}
	next := decide("HTTP 503")
	observe(msg)
	if r, _ := load(paths, key); r.State != pending {
		t.Fatal("reused replaced receipt")
	}
	observe(next)
	if decide("HTTP 503") != "retry:"+key {
		t.Fatal("valid repair not learned")
	}
	r, _ = load(paths, key)
	r.At = time.Now().Add(-lifetime)
	if err = save(paths, key, r); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(decide("HTTP 503"), "observe:") {
		t.Fatal("reused expired policy")
	}
}
