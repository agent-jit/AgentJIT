//go:build !windows

package compile

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
)

// A local stand-in checks stdin, feedback, working directory and file edits
// without requiring any account, network or model.
func TestImprovementProtocol(t *testing.T) {
	for _, mode := range []string{"preview", "apply", "holdout", "broken", "missing", "unknown", "mutate", "timeout", "claude"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			paths := config.PathsFromRoot(home)
			t.Setenv("AJ_HOME", home)
			t.Setenv("MODE", mode)
			t.Setenv("PATH", home+":"+os.Getenv("PATH"))
			dir := filepath.Join(paths.Skills, "demo")
			skill := filepath.Join(dir, "SKILL.md")
			testFile(t, skill, "seed")
			testFile(t, filepath.Join(dir, "metadata.json"), `{"generated_by":"aj"}`)
			testFile(t, paths.CompileMarker, "keep")
			configDir := filepath.Join(home, "plan files")
			file := filepath.Join(configDir, "plan.json")
			plan := map[string]any{"version": 1, "skill": "demo", "goal": "fix demo", "generator": []string{"./revise"}, "evaluator": []string{"./check"}, "rounds": 1, "width": 1, "timeout_seconds": 10}
			if mode == "claude" {
				delete(plan, "generator")
				plan["use_claude"] = true
			}
			if mode == "unknown" {
				plan["roundz"] = 2
			}
			data, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			testFile(t, file, string(data))
			// The injected test path contains no escaped quotes.
			getDir := `#!/bin/sh
set -eu
request=$(cat)
dir=$(printf '%s' "$request" | sed 's/.*"dir":"\([^"]*\)".*/\1/')
test -f "$dir/SKILL.md"
`
			testFile(t, filepath.Join(configDir, "revise"), getDir+`
case "$request" in *"repair this"*) ;; *) exit 5 ;; esac
echo fixed > "$dir/SKILL.md"
`)
			testFile(t, filepath.Join(home, "claude"), `#!/bin/sh
set -eu
case "$*" in *"repair this"*) ;; *) exit 5 ;; esac
echo fixed > SKILL.md
echo '{"total_cost_usd":0.25}'
`)
			testFile(t, filepath.Join(configDir, "check"), getDir+`
case "$MODE" in
 timeout) exec sleep 10 ;;
 broken) exit 3 ;;
 missing) echo '{"pass":true}'; exit 0 ;;
esac
if grep -q seed "$dir/SKILL.md"; then
 echo '{"pass":false,"score":99,"feedback":"repair this"}'
else
 case "$request" in
  *holdout*)
    echo checked >> checks
    if [ "$MODE" = holdout ]; then echo '{"pass":false,"score":0}'; exit 0; fi
    if [ "$MODE" = mutate ]; then echo changed > "$AJ_HOME/skills/demo/SKILL.md"; fi ;;
 esac
 echo '{"pass":true,"score":1}'
fi
echo scratch > "$dir/build-output"
`)
			ctx := t.Context()
			if mode == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			report, err := Improve(ctx, paths, file, mode != "preview")
			if report.Directory != "" {
				var saved ImprovementReport
				if decodeErr := json.Unmarshal([]byte(readTestFile(t, filepath.Join(report.Directory, "result.json"))), &saved); decodeErr != nil || saved.Applied != report.Applied || saved.Selected != report.Selected || (saved.Failure != "") != (err != nil) {
					t.Fatalf("saved record %+v: %v", saved, decodeErr)
				}
			}
			ok := mode == "apply" || mode == "preview" || mode == "claude"
			if ok != (err == nil) {
				t.Fatalf("report %+v error %v", report, err)
			}
			if mode == "timeout" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("timeout: %v", err)
			}
			if ok || mode == "holdout" || mode == "mutate" {
				if got := readTestFile(t, filepath.Join(configDir, "checks")); got != "checked\n" {
					t.Fatalf("holdout ran more than once: %q", got)
				}
			}
			if mode == "claude" && (report.ClaudeCalls != 1 || report.ModelCostUSD != .25) {
				t.Fatalf("costs: %+v", report)
			}
			if ok && report.Selected != 2 {
				t.Fatalf("selection: %+v", report)
			}
			expected := "seed"
			if mode == "apply" || mode == "claude" {
				expected = "fixed"
			}
			if mode == "mutate" {
				expected = "changed"
			}
			if got := strings.TrimSpace(readTestFile(t, skill)); got != expected || report.Applied != (expected == "fixed") {
				t.Fatalf("result %q, %+v", got, report)
			}
			if _, err := os.Stat(filepath.Join(dir, "build-output")); !os.IsNotExist(err) {
				t.Fatal("published scratch files")
			}
			if readTestFile(t, paths.CompileMarker) != "keep" {
				t.Fatal("consumed new logs")
			}
		})
	}
}

func TestRejectInvalidPlan(t *testing.T) {
	for _, arg := range []string{
		`"skill":"../escape"`, `"skill":"/tmp/x"`, `"skill":"x","rounds":1,"width":1`,
		`"skill":"x","rounds":-1`, `"skill":"x","rounds":2,"width":2000,"generator":["echo"],"goal":"fix"`,
		`"skill":"x","rounds":1,"width":1,"use_claude":true,"generator":["echo"],"goal":"fix"`,
	} {
		file := filepath.Join(t.TempDir(), "plan.json")
		testFile(t, file, `{"version":1,"evaluator":["echo"],"timeout_seconds":30,`+arg+"}")
		if _, err := readImprovement(file); err == nil {
			t.Errorf("accepted %s", arg)
		}
	}
}
