package compile

import (
	"path/filepath"
	"slices"

	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/agent-jit/agentjit/internal/recovery"
	"github.com/agent-jit/agentjit/internal/trace"
)

// A graph edge can span intervening calls or a failed command. Go back to
// the actual events before allowing a workflow to learn from recovery.
func historyContract(p trace.Pattern, events []ingest.Event) *recovery.Contract {
	if len(p.SessionIDs) < 3 {
		return nil
	}
	var commands []string
	for _, step := range p.Steps {
		if step.ToolName != "Bash" || len(step.Parameters) != 0 {
			return nil
		}
		commands = append(commands, step.Template)
	}
	want := map[string][]recovery.Call{}
	for _, id := range p.SessionIDs {
		want[id] = nil
	}
	var project string
	for _, e := range events {
		calls, ok := want[e.SessionID]
		if !ok || e.EventType == "session_start" || e.EventType == "session_end" {
			continue
		}
		if e.SessionID == "" || e.Harness != "claude-code" {
			return nil
		}
		if !filepath.IsAbs(e.WorkingDirectory) || e.EventType != "post_tool_use" || e.ToolName != "Bash" || e.Error != "" ||
			(e.BootstrapSource != "" && e.ToolResponseSummary == "" && e.StdoutDigest == "") || (e.ExitCode != nil && *e.ExitCode != 0) {
			// Preserve a gap without excluding an unrelated call outside the sequence.
			want[e.SessionID] = append(calls, recovery.Call{})
			continue
		}
		if project == "" {
			project = filepath.Clean(e.WorkingDirectory)
		}
		if project != filepath.Clean(e.WorkingDirectory) {
			return nil
		}
		cmd, _ := e.ToolInput["command"].(string)
		want[e.SessionID] = append(calls, recovery.Call{Command: cmd, Output: e.StdoutDigest})
	}
	var rows [][]recovery.Call
	for _, calls := range want {
		// Require contiguous evidence. Unrelated commands before or after the
		// observed workflow do not become part of the recovery.
		found := false
		for i := 0; i+len(commands) <= len(calls); i++ {
			if slices.EqualFunc(calls[i:i+len(commands)], commands, func(c recovery.Call, cmd string) bool { return c.Command == cmd }) {
				rows = append(rows, calls[i:i+len(commands)])
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return recovery.Infer(project, commands, rows)
}

// Run the original argv once. Only a trusted local decision may request a
// second attempt. Keep output byte-for-byte on handoff. An unavailable aj,
// partial output, or a failed retry must never restart the entire workflow.
const guardedRead = `__aj_key=
__aj_tmp=
__aj_read() {
  local status=0 decision=
  if [[ -z $__aj_tmp ]] && { ! command -v aj >/dev/null || ! __aj_tmp=$(mktemp -d); }; then
    "$@"
    return
  fi
  "$@" >"$__aj_tmp/out" 2>"$__aj_tmp/err" || status=$?
  if (( status != 0 )) && [[ -z $__aj_key && ! -s "$__aj_tmp/out" ]]; then
    decision=$(command aj _read "$0" "$__aj_step" "$status" "$@" <"$__aj_tmp/err" 2>/dev/null) || decision=
    if [[ $decision =~ ^retry:([0-9a-f]{64})$ ]]; then
      __aj_key=${decision#retry:}
      status=0
      "$@" >"$__aj_tmp/out" 2>"$__aj_tmp/retry" || status=$?
      if (( status == 0 )); then : >"$__aj_tmp/err"; fi
      cat "$__aj_tmp/retry" >>"$__aj_tmp/err"
    fi
  fi
  if [[ -n $__aj_key ]]; then
    if (( status == 0 )) && ! command aj _read verify "$__aj_key" "$__aj_step" <"$__aj_tmp/out" 2>/dev/null; then
      printf '\n[AgentJIT] recovery check failed; inspect state\n' >&2
      status=65
    fi
    if (( status != 0 )); then
      command aj _read suspend "$__aj_key" >/dev/null 2>&1 || :
    fi
  fi
  cat "$__aj_tmp/err" >&2
  cat "$__aj_tmp/out"
  if [[ $decision =~ ^observe:[0-9a-f]{64}:[A-Z2-7]+$ ]]; then
    printf '\n[AgentJIT] %s\n' "$decision" >&2
  fi
  return "$status"
}

`
