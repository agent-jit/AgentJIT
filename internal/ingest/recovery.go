package ingest

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/recovery"
)

// SessionEnd provides a boundary: a failed correction, unrelated operation
// or repeated write anywhere after handoff invalidates the proposed repair.
// Read the original log without a compile marker or another model call.
func learnRecovery(paths config.Paths, file string, end Event) error {
	if end.Harness != "claude-code" || end.SessionID == "" || !filepath.IsAbs(end.WorkingDirectory) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(paths.Root, "recovery")); os.IsNotExist(err) {
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1024*1024)
	var invocation, failure string
	var repaired []recovery.Call
	finished := false
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil
		}
		if e.SessionID != end.SessionID || e.Harness != end.Harness || finished {
			return nil
		}
		if e.EventType == "session_end" {
			finished = true
			continue
		}
		cmd, _ := e.ToolInput["command"].(string)
		if failure == "" {
			if e.EventType == "post_tool_use_failure" && e.ToolName == "Bash" && e.WorkingDirectory == end.WorkingDirectory && strings.Contains(e.Error, "[AgentJIT] observe:") {
				invocation, failure = cmd, e.Error
			}
			continue
		}
		if e.WorkingDirectory != end.WorkingDirectory || e.EventType != "post_tool_use" ||
			e.Error != "" || (e.ExitCode != nil && *e.ExitCode != 0) {
			return nil
		}
		// The skill asks the caller to inspect the failed step. Reading the
		// companion script itself adds no operation to the learned policy.
		if e.ToolName == "Read" && len(repaired) == 0 && e.ToolInput["file_path"] == recovery.ScriptPath(invocation) {
			continue
		}
		if e.ToolName != "Bash" || len(repaired) >= 20 || cmd == "" {
			return nil
		}
		repaired = append(repaired, recovery.Call{Command: cmd, Output: e.StdoutDigest})
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !finished || failure == "" || len(repaired) == 0 {
		return nil
	}
	return recovery.Observe(paths, end.WorkingDirectory, invocation, failure, repaired)
}
