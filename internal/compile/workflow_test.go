//go:build !windows

package compile

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/search"
	"github.com/agent-jit/agentjit/prompts"
)

func testFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSingleClaudeInvocationAndStaging(t *testing.T) {
	for _, fail := range []bool{true, false} {
		name := "success"
		if fail {
			name = "error"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			paths := config.PathsFromRoot(filepath.Join(home, "agent jit"))
			t.Setenv("AJ_HOME", paths.Root)
			t.Setenv("PATH", home+":"+os.Getenv("PATH"))
			project := filepath.Join(home, "project")
			if err := os.Mkdir(project, 0700); err != nil {
				t.Fatal(err)
			}
			event, err := json.Marshal(map[string]string{"session_id": "s1", "timestamp": "2026-01-02T01:01:01Z", "tool_name": "Read", "working_directory": project})
			if err != nil {
				t.Fatal(err)
			}
			testFile(t, paths.SessionLogFile("2026-01-02", "s1"), string(event)+"\n")
			testFile(t, filepath.Join(home, "claude"), `#!/bin/sh
set -eu
echo called >> "$HOME/calls"
for arg in "$@"; do
  case "$arg" in "$AJ_HOME"/.compile-*/1/skills) out=$arg ;; esac
done
test ! -e "$AJ_HOME/skills/demo"
for dir in "$out/demo" "$out/../local/0/local-demo"; do
  mkdir -p "$dir"
  echo test > "$dir/SKILL.md"
  echo '{"generated_by":"aj"}' > "$dir/metadata.json"
done
test ! -e "$AJ_HOME/skills/demo"
echo '{"result":"complete","usage":{"input_tokens":17}}'
exit "${EXIT_CODE:-0}"
`)
			if fail {
				t.Setenv("EXIT_CODE", "1")
			}
			err = compileOnce(t.Context(), paths, config.DefaultConfig(), prompts.Compiler)
			if (err != nil) != fail {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := readTestFile(t, filepath.Join(home, "calls")); got != "called\n" {
				t.Fatalf("calls %q", got)
			}
			for _, p := range []string{paths.CompileMarker, paths.Stats, filepath.Join(paths.Skills, "demo", "SKILL.md"), filepath.Join(project, ".claude", "skills", "local-demo", "SKILL.md")} {
				if _, err := os.Stat(p); fail && !os.IsNotExist(err) || !fail && err != nil {
					t.Errorf("stat %s: %v", p, err)
				}
			}
			if !fail && !strings.Contains(readTestFile(t, paths.Stats), `"input_tokens":17`) {
				t.Fatal("lost usage")
			}
			if entries, _ := filepath.Glob(filepath.Join(paths.Root, ".compile-*")); len(entries) > 0 {
				t.Fatalf("leaked %v", entries)
			}
		})
	}
}

func TestExportKeepsPreviousVersion(t *testing.T) {
	root := t.TempDir()
	draft, dst := filepath.Join(root, "draft"), filepath.Join(root, "skills", "demo")
	for _, dir := range []string{draft, dst} {
		testFile(t, filepath.Join(dir, "SKILL.md"), "original")
		testFile(t, filepath.Join(dir, "metadata.json"), `{"generated_by":"aj"}`)
	}
	prior, err := previousVersion(dst)
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(draft, "SKILL.md"), "replacement")
	want, err := search.Digest(draft)
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(dst, "SKILL.md"), "manual edit")
	if err := install(t.Context(), draft, dst, prior, want); err == nil {
		t.Fatal("overwrote stale seed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := install(ctx, draft, dst, prior, want); err == nil {
		t.Fatal("ignored cancellation")
	}
	testFile(t, filepath.Join(draft, "SKILL.md"), "mutated")
	if err := install(t.Context(), draft, dst, prior, want); err == nil {
		t.Fatal("accepted changed draft")
	}
	if got := readTestFile(t, filepath.Join(dst, "SKILL.md")); got != "manual edit" {
		t.Fatalf("lost edit %q", got)
	}
	if err := os.Symlink(dst, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := previousVersion(filepath.Join(root, "link")); err == nil {
		t.Fatal("followed link")
	}
}
