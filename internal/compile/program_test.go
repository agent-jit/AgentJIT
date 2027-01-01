package compile

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/agent-jit/agentjit/internal/trace"
)

func recorded(tool string, data map[string]any) ingest.Event {
	return ingest.Event{EventType: "post_tool_use", ToolName: tool, ToolInput: data}
}
func shellEvent(command string) ingest.Event {
	return recorded("Bash", map[string]any{"command": command})
}

func TestBundleRequiresConsistentHistory(t *testing.T) {
	// The hot path starts after a repeated Write. No source exists on disk.
	p := trace.Pattern{SessionIDs: []string{"one", "two", "three"}, Steps: []trace.PatternStep{
		{ToolName: "Bash", Template: "python3 work.py"}, {ToolName: "Bash", Template: "test -s out"},
	}}
	var events []ingest.Event
	for _, id := range p.SessionIDs {
		for _, e := range []ingest.Event{
			recorded("Write", map[string]any{"file_path": "work.py", "content": "from lib import helper"}),
			shellEvent("cat > lib/helper.py <<'END'\nvalue = 1\nEND"),
			recorded("Edit", map[string]any{"file_path": "lib/helper.py", "old_string": "1", "new_string": "2"}),
			shellEvent("python3 work.py"), shellEvent("test -s out"),
		} {
			e.SessionID = id
			events = append(events, e)
		}
	}
	got := bundlePatterns([]trace.Pattern{p}, events)
	if len(got) != 1 || got[0].Program == nil || got[0].Program.Sources["lib/helper.py"] != "value = 2\n" {
		t.Fatal("incomplete reconstruction")
	}
	dir := t.TempDir()
	if err := writeProgram(dir, got[0].Program, ""); err != nil {
		t.Fatal(err)
	}
	if loaded, err := readProgram(dir); err != nil || loaded.Output != "out" {
		t.Fatalf("expected inferred output to survive export, got %v, %v", loaded, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "program/work.py"), []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readProgram(dir); err == nil {
		t.Fatal("accepted modified source")
	}
	events[2].ToolInput["new_string"] = "3"
	if len(bundlePatterns([]trace.Pattern{p}, events)) != 0 {
		t.Fatal("accepted divergent source")
	}
	events[2].ToolInput["new_string"] = "2"
	events[3].EventType = "post_tool_use_failure"
	if len(bundlePatterns([]trace.Pattern{p}, events)) != 0 {
		t.Fatal("accepted failed history")
	}
}

func TestRejectUnsupportedSources(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"../work.py", "a/../work.py", "./work.py", ".git/config.py", "work.py;echo", "key.pem", filepath.Join(filepath.Dir(root), "outside.py")} {
		e := recorded("Write", map[string]any{"file_path": path, "content": "x"})
		e.WorkingDirectory = root
		if applySource(map[string]string{}, e) {
			t.Errorf("accepted %s", path)
		}
	}
	for _, e := range []ingest.Event{
		recorded("Edit", map[string]any{"file_path": "missing.py", "old_string": "x", "new_string": "y"}),
		recorded("Edit", map[string]any{"file_path": "work.py", "old_string": "x", "new_string": "y"}),
		shellEvent("cat > work.py <<END\n$HOME\nEND"),
		shellEvent("cat > work.py <<'END'\nx\nEND\necho nope\nEND"),
	} {
		if applySource(map[string]string{"work.py": "x x"}, e) {
			t.Errorf("accepted %v", e)
		}
	}
}

func TestRepairRequiresOneSuccessfulRetest(t *testing.T) {
	edit := recorded("Edit", map[string]any{"file_path": "work.py", "old_string": "x", "new_string": "y"})
	run := shellEvent("python3 work.py")
	end := ingest.Event{EventType: "session_end"}
	failed := run
	status := 1
	failed.ExitCode = &status
	extra := recorded("Write", map[string]any{"file_path": "extra.py", "content": "z"})
	for i, events := range [][]ingest.Event{
		{edit, run, end}, {edit, end}, {edit, failed, end}, {run, end}, {edit, run, extra, end}, {extra, run, end},
		{edit, run, run, end}, {edit, run}, {edit, shellEvent("python3 work.py && echo ok"), end},
	} {
		p := trace.Program{Command: "python3 work.py", Sources: map[string]string{"work.py": "x"}}
		if captureRepair(&p, events) != (i == 0) {
			t.Fatalf("unexpected capture in sequence %d", i)
		}
	}
}

func TestRepairReceiptGuards(t *testing.T) {
	paths := config.PathsFromRoot(t.TempDir())
	root := filepath.Join(paths.Root, "repairs")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("A", 26)
	path := filepath.Join(root, token+".json")
	r := receipt{Skill: "demo", Project: "p", Adapter: "/checker", Case: "new", Base: "changed", Created: time.Now().UTC()}
	for _, ids := range [][]string{nil, {"new"}, {"a", "a"}, {""}} {
		r.Regressions = ids
		if r.validCases() {
			t.Errorf("invalid regression list accepted: %q", ids)
		}
	}
	r.Regressions = []string{"old"}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	failure := shellEvent("aj run demo")
	failure.EventType = "post_tool_use_failure"
	failure.WorkingDirectory = "p"
	failure.SessionID = "s"
	failure.Timestamp = r.Created
	failure.Error = "[AgentJIT] repair=" + token
	end := failure
	end.EventType = "session_end"
	writer := ingest.NewWriter(paths)
	for _, e := range []ingest.Event{failure, end} {
		if err := writer.Write(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := FinishRepair(context.Background(), paths, end, "/other"); err != nil {
		t.Fatal(err)
	}
	if err := FinishRepair(context.Background(), paths, end, r.Adapter); err == nil || !strings.Contains(err.Error(), "base changed") {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("stale receipt consumed")
	}
}
