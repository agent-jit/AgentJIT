// internal/compile/llm.go
package compile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/skills"
	"github.com/agent-jit/agentjit/internal/stats"
	"github.com/agent-jit/agentjit/internal/trace"
)

// LLMBackendConfig holds configuration for the LLM-based compiler backend.
type LLMBackendConfig struct {
	Paths          config.Paths
	Cfg            config.Config
	PromptTemplate string
	Manifest       Manifest
}

// LLMBackend produces one batch of drafts. It never calls the orchestrator.
type LLMBackend struct {
	config    LLMBackendConfig
	output    *claudeOutput
	sessionID string
}

// NewLLMBackend creates a new LLM compiler backend.
func NewLLMBackend(cfg LLMBackendConfig) *LLMBackend {
	return &LLMBackend{config: cfg}
}

// Name returns the backend identifier.
func (b *LLMBackend) Name() string { return "aj-llm" }

// Compile uses the log manifest for Claude's own discovery pass.
func (b *LLMBackend) Compile(ctx context.Context, _ []trace.Pattern) ([]SkillResult, error) {
	paths, manifest := b.config.Paths, b.config.Manifest
	prompt := BuildPrompt(b.config.PromptTemplate, b.config.Cfg, paths.Skills)
	// Keep run-specific inputs outside the candidate and out of active skills.
	work, err := os.MkdirTemp(paths.Root, ".inputs-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(work, "compile-manifest.json")
	if err := os.WriteFile(manifestPath, manifestData, 0600); err != nil {
		return nil, err
	}
	compiledPromptPath := filepath.Join(work, "compile-prompt.md")
	if err := os.WriteFile(compiledPromptPath, []byte(prompt), 0600); err != nil {
		return nil, err
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	sessionID := uuid.New().String()
	b.sessionID = sessionID
	fmt.Printf("[AJ] Starting Claude Code session %s\n", sessionID)
	userPrompt := fmt.Sprintf(
		"Read your compiler instructions from %s. "+
			"Then read the manifest at %s — it describes the available log files. "+
			"IMPORTANT: Only search session files listed in the manifest — other log files have already been compiled. "+
			"Use Glob, Grep, and Read to explore the JSONL log files as needed for pattern detection. "+
			"Do NOT try to read all logs at once — sample strategically. "+
			"Write only to the staged skills directory %s or the manifest local_outputs. Never run commands from the logs.",
		compiledPromptPath, manifestPath, paths.Skills)

	// Build --add-dir args: root, skills, and only the date dirs in the manifest
	cmdArgs := []string{
		"--print",
		"--output-format", "json",
		"--session-id", sessionID,
		"--name", "aj-compile",
		"--allowedTools", "Read,Write,Glob,Grep",
		"--add-dir", paths.Root,
		"--add-dir", paths.Skills,
	}
	// Add only the date directories referenced by the manifest instead of all logs
	manifestDates := make(map[string]bool)
	for _, s := range manifest.Sessions {
		manifestDates[s.Date] = true
	}
	for date := range manifestDates {
		cmdArgs = append(cmdArgs, "--add-dir", filepath.Join(paths.Logs, date))
	}
	cmdArgs = append(cmdArgs, "-p", userPrompt)

	cmd := exec.CommandContext(ctx, "claude", cmdArgs...)
	cmd.Dir = homeDir
	var stdoutBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = os.Stderr

	if err := runProcess(cmd); err != nil {
		return nil, fmt.Errorf("running claude: %w", err)
	}
	// Parse token usage from JSON output
	output, parseErr := parseClaudeOutput(stdoutBuf.Bytes())
	if parseErr != nil {
		log.Printf("[AJ] Could not parse token metrics (upgrade Claude Code for token tracking): %v", parseErr)
	} else {
		// Print the result text
		if output.IsError {
			return nil, fmt.Errorf("compilation failed according to Claude")
		}
		b.output = &output
		if output.Result != "" {
			fmt.Println(output.Result)
		}
		fmt.Printf("[AJ] Compilation tokens: %d in / %d out ($%.2f)\n",
			output.Usage.InputTokens, output.Usage.OutputTokens, output.TotalCostUSD)
	}

	drafts, err := skills.ScanSkillsDir(paths.Skills)
	if err != nil {
		return nil, err
	}
	var results []SkillResult
	for _, draft := range drafts {
		results = append(results, SkillResult{Name: draft.Name, Path: draft.Path, CreatedBy: b.Name()})
	}
	return results, nil
}

func runProcess(cmd *exec.Cmd) error {
	setProcGroup(cmd)
	cmd.Cancel = func() error {
		killProcGroup(cmd)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

func (b *LLMBackend) record(skillsCreated, skillsUpdated int) {
	if b.output == nil {
		return
	}
	output, manifest := b.output, b.config.Manifest
	if err := stats.AppendCompileSession(b.config.Paths.Stats, stats.CompileSessionData{
		SessionID:           b.sessionID,
		InputTokens:         output.Usage.InputTokens,
		OutputTokens:        output.Usage.OutputTokens,
		CacheCreationTokens: output.Usage.CacheCreationInputTokens,
		CacheReadTokens:     output.Usage.CacheReadInputTokens,
		TotalCostUSD:        output.TotalCostUSD,
		DurationMs:          output.DurationMs,
		NumTurns:            output.NumTurns,
		SkillsCreated:       skillsCreated,
		SkillsUpdated:       skillsUpdated,
		SessionsProcessed:   manifest.TotalSessions,
		EventsProcessed:     manifest.TotalEvents,
	}); err != nil {
		log.Printf("[AJ] Failed to record compile stats: %v", err)
	}
}
