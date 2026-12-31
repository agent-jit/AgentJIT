package compile

import (
	"slices"
	"testing"

	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/agent-jit/agentjit/internal/trace"
)

func TestHistoryContract(t *testing.T) {
	p := trace.Pattern{SessionIDs: []string{"a", "b", "c"}, Steps: []trace.PatternStep{
		{ToolName: "Bash", Template: "kubectl scale deployment/example --replicas=2"},
		{ToolName: "Bash", Template: "kubectl rollout status deployment/example"},
		{ToolName: "Bash", Template: "kubectl get pods -o wide"},
	}}
	dir := t.TempDir()
	var events []ingest.Event
	for _, id := range p.SessionIDs {
		for i, step := range p.Steps {
			event := ingest.Event{EventType: "post_tool_use", Harness: "claude-code", ToolName: "Bash",
				ToolInput: map[string]any{"command": step.Template}, WorkingDirectory: dir, SessionID: id}
			event.RecordOutput([]string{"scaled", "ready", "pod-" + id}[i])
			events = append(events, event)
		}
	}
	c := historyContract(p, events)
	if c == nil || c.FirstRead != 2 || c.Outputs[0] != "" || c.Outputs[1] == "" || c.Outputs[2] != "" {
		t.Fatalf("unexpected checks: %+v", c)
	}
	for _, mutate := range []func(*ingest.Event){
		func(e *ingest.Event) { e.EventType = "post_tool_use_failure" },
		func(e *ingest.Event) { code := 1; e.ExitCode = &code },
		func(e *ingest.Event) { e.WorkingDirectory = t.TempDir() },
		func(e *ingest.Event) { e.SessionID = "b" },
		func(e *ingest.Event) { e.StdoutDigest = "" },
		func(e *ingest.Event) { e.ToolInput = map[string]any{"command": "kubectl get services"} },
	} {
		bad := slices.Clone(events)
		mutate(&bad[1])
		if historyContract(p, bad) != nil {
			t.Fatalf("accepted inconsistent history: %+v", bad[1])
		}
	}
	read := ingest.Event{SessionID: "a", Harness: "claude-code", EventType: "post_tool_use", ToolName: "Read", WorkingDirectory: dir}
	if historyContract(p, slices.Insert(slices.Clone(events), 0, read)) == nil {
		t.Fatal("unrelated earlier tool rejected")
	}
	if historyContract(p, slices.Insert(slices.Clone(events), 1, read)) != nil {
		t.Fatal("gap inside trace ignored")
	}
	p.Steps[0].Parameters = []trace.Parameter{{Name: "REPLICAS"}}
	if historyContract(p, events) != nil {
		t.Fatal("inferred a fixed evaluator for parameterized steps")
	}
}
