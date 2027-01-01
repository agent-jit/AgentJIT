package compile

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/agent-jit/agentjit/internal/trace"
)

const programManifest = "program.json"

var (
	sourcePath   = regexp.MustCompile(`^([a-zA-Z0-9_-][a-zA-Z0-9._-]*/)*[a-zA-Z0-9_-][a-zA-Z0-9._-]*\.(py|js|mjs|cjs|sh)$`)
	hereDoc      = regexp.MustCompile(`^cat +> *([^ ]+) +<<'([a-zA-Z_][a-zA-Z0-9_]*)'$`)
	invocation   = regexp.MustCompile(`^(python3?|node|bash) ([a-zA-Z0-9_./-]+)$`)
	guardCommand = regexp.MustCompile(`^(ls -1|test -[efs]) [a-zA-Z0-9_./-]+$`)
)

func field(e ingest.Event, key string) string {
	s, _ := e.ToolInput[key].(string)
	return s
}

// Only reconstruct bytes recorded by the harness. Never resolve a source
// against the compiler's filesystem, even for an Edit without a prior Write.
func applySource(files map[string]string, e ingest.Event) bool {
	path := field(e, "file_path")
	content, ok := e.ToolInput["content"].(string)
	if e.ToolName == "Bash" {
		head, rest, found := strings.Cut(field(e, "command"), "\n")
		m := hereDoc.FindStringSubmatch(head)
		if !found || m == nil {
			return false
		}
		path = m[1]
		content, ok = strings.CutSuffix(strings.TrimSuffix(rest, "\n"), m[2])
		if !ok || !strings.HasSuffix(content, "\n") || strings.Contains("\n"+content, "\n"+m[2]+"\n") {
			return false
		}
	}
	if filepath.IsAbs(path) {
		var err error
		path, err = filepath.Rel(e.WorkingDirectory, path)
		if err != nil {
			return false
		}
	}
	path = filepath.ToSlash(path)
	if !sourcePath.MatchString(path) || !filepath.IsLocal(path) {
		return false
	}
	switch e.ToolName {
	case "Edit":
		before, exists := files[path]
		old := field(e, "old_string")
		next, valid := e.ToolInput["new_string"].(string)
		all, _ := e.ToolInput["replace_all"].(bool)
		if !exists || !valid || old == "" || !strings.Contains(before, old) || (!all && strings.Count(before, old) != 1) {
			return false
		}
		content = strings.ReplaceAll(before, old, next)
	case "Write", "Bash":
		if !ok {
			return false
		}
	default:
		return false
	}
	files[path] = content
	size := 0
	for _, s := range files {
		size += len(s)
	}
	return size <= 1<<20 && len(files) <= 64 && !strings.ContainsRune(content, 0)
}

func succeeded(e ingest.Event) bool {
	return e.EventType == "post_tool_use" && e.Error == "" && (e.ExitCode == nil || *e.ExitCode == 0)
}

// A graph may collapse adjacent Writes into a single node. Recover the
// actual sequence from each contributing session and require all Bash steps
// to match. Ambiguous or partial traces cannot become shell-only programs.
func reconstruct(events []ingest.Event, steps []trace.PatternStep) (*trace.Program, bool) {
	p := &trace.Program{Sources: map[string]string{}}
	outputs := 0
	i := 0
	for _, e := range events {
		if e.EventType == "post_tool_use_failure" {
			return nil, false
		}
		if e.EventType != "post_tool_use" {
			continue
		}
		if !succeeded(e) || e.WorkingDirectory != events[0].WorkingDirectory {
			return nil, false
		}
		cmd := field(e, "command")
		switch {
		case sourceStep(e.ToolName, cmd):
			if p.Command != "" || !applySource(p.Sources, e) {
				return nil, false
			}
		case e.ToolName == "Bash" && i < len(steps) && steps[i].Template == cmd:
			if m := invocation.FindStringSubmatch(cmd); m != nil {
				if _, ok := p.Sources[m[2]]; !ok || p.Command != "" || strings.HasPrefix(m[2], "-") {
					return nil, false
				}
				p.Command = cmd
			} else if !guardCommand.MatchString(cmd) || !filepath.IsLocal(strings.Fields(cmd)[2]) {
				return nil, false
			}
			if output, ok := strings.CutPrefix(cmd, "test -s "); ok && p.Command != "" {
				outputs++
				if outputs == 1 {
					p.Output = output
				} else {
					p.Output = ""
				}
			}
			i++
		default:
			return nil, false
		}
	}
	return p, p.Command != "" && i == len(steps)
}

func unresolvedWrites(p trace.Pattern) bool {
	return slices.ContainsFunc(p.Steps, func(s trace.PatternStep) bool { return s.ToolName == "Write" || s.ToolName == "Edit" })
}

func sourceStep(tool, command string) bool {
	return tool == "Write" || tool == "Edit" || (tool == "Bash" && strings.HasPrefix(command, "cat ") && strings.Contains(command, "<<"))
}

func bundlePatterns(patterns []trace.Pattern, events []ingest.Event) []trace.Pattern {
	history := map[string][]ingest.Event{}
	hasSource := map[string]bool{}
	for _, e := range events {
		if e.EventType == "post_tool_use" || e.EventType == "post_tool_use_failure" {
			history[e.SessionID] = append(history[e.SessionID], e)
			if sourceStep(e.ToolName, field(e, "command")) {
				hasSource[e.SessionID] = true
			}
		}
	}
	var out []trace.Pattern
	for _, p := range patterns {
		// A shorter hot path can start after the source writes.
		hasFiles := slices.ContainsFunc(p.SessionIDs, func(id string) bool { return hasSource[id] })
		runsCode := slices.ContainsFunc(p.Steps, func(s trace.PatternStep) bool {
			if s.ToolName != "Bash" {
				return false
			}
			tool, _, _ := strings.Cut(s.Template, " ")
			return tool == "python" || tool == "python3" || tool == "node" || tool == "bash" || sourceStep(s.ToolName, s.Template)
		})
		if !hasFiles || !runsCode {
			out = append(out, p)
			continue
		}
		steps := slices.DeleteFunc(slices.Clone(p.Steps), func(s trace.PatternStep) bool { return sourceStep(s.ToolName, s.Template) })
		for _, sid := range p.SessionIDs {
			program, ok := reconstruct(history[sid], steps)
			if !ok || (p.Program != nil && (p.Program.Command != program.Command || !maps.Equal(p.Program.Sources, program.Sources))) {
				p.Program = nil
				break
			}
			p.Program = program
		}
		if p.Program != nil {
			p.Steps = steps
			out = append(out, p)
		}
	}
	return out
}

type manifestProgram struct {
	Version int               `json:"version"`
	Command string            `json:"command"`
	Files   map[string]string `json:"files"`
	Output  string            `json:"output,omitempty"`
	Parent  string            `json:"parent,omitempty"`
}

func hashBytes(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func writeProgram(dir string, p *trace.Program, parent string) error {
	m := manifestProgram{Version: 1, Command: p.Command, Files: map[string]string{}, Parent: parent, Output: p.Output}
	for path, src := range p.Sources {
		if !sourcePath.MatchString(path) || !filepath.IsLocal(path) {
			return fmt.Errorf("invalid program path %q", path)
		}
		file := filepath.Join(dir, "program", path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(src), 0600); err != nil {
			return err
		}
		m.Files[path] = hashBytes([]byte(src))
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, programManifest), b, 0600)
}

func readProgram(dir string) (*trace.Program, error) {
	data, err := os.ReadFile(filepath.Join(dir, programManifest))
	if err != nil {
		return nil, err
	}
	var m manifestProgram
	if err := decode(data, &m); err != nil {
		return nil, err
	}
	command := invocation.FindStringSubmatch(m.Command)
	if m.Version != 1 || command == nil || m.Files[command[2]] == "" {
		return nil, fmt.Errorf("invalid program manifest")
	}
	p := &trace.Program{Command: m.Command, Output: m.Output, Sources: map[string]string{}}
	for path, hash := range m.Files {
		if !sourcePath.MatchString(path) || !filepath.IsLocal(path) {
			return nil, fmt.Errorf("invalid program path")
		}
		src, err := os.ReadFile(filepath.Join(dir, "program", path))
		if err != nil || hashBytes(src) != hash {
			return nil, fmt.Errorf("program source changed: %s", path)
		}
		p.Sources[path] = string(src)
	}
	return p, nil
}

func programSteps(p trace.Pattern, powershell bool) []trace.PatternStep {
	if p.Program == nil {
		return p.Steps
	}
	steps := slices.Clone(p.Steps)
	for i, s := range steps {
		if s.Template != p.Program.Command {
			continue
		}
		runtime, file, _ := strings.Cut(s.Template, " ")
		if strings.HasPrefix(runtime, "python") {
			runtime += " -B"
		}
		root := `$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)`
		if powershell {
			root = "$PSScriptRoot"
		}
		steps[i].Template = fmt.Sprintf(`%s "%s/../program/%s"`, runtime, root, file)
	}
	return steps
}
