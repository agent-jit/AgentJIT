package compile

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/ingest"
	"github.com/agent-jit/agentjit/internal/ir"
	"github.com/agent-jit/agentjit/internal/search"
	"github.com/agent-jit/agentjit/internal/trace"
)

// SessionSummary is a lightweight summary of a single session log file.
type SessionSummary struct {
	SessionID        string   `json:"session_id"`
	Date             string   `json:"date"`
	FilePath         string   `json:"file_path"`
	EventCount       int      `json:"event_count"`
	ToolNames        []string `json:"tool_names"`
	WorkingDirectory string   `json:"working_directory"`
}

// Manifest is the concise overview given to the compiler.
type Manifest struct {
	LogsDir           string            `json:"logs_dir"`
	SkillsDir         string            `json:"skills_dir"`
	ExistingSkillsDir string            `json:"existing_skills_dir,omitempty"`
	LocalOutputs      map[string]string `json:"local_outputs,omitempty"`
	TotalSessions     int               `json:"total_sessions"`
	TotalEvents       int               `json:"total_events"`
	DateRange         [2]string         `json:"date_range"`
	Sessions          []SessionSummary  `json:"sessions"`
}

// BuildManifest scans log directories and produces a lightweight manifest
// instead of loading all events into memory.
func BuildManifest(paths config.Paths) (Manifest, error) {
	marker, _ := ReadMarker(paths.CompileMarker)

	m := Manifest{
		LogsDir:   paths.Logs,
		SkillsDir: paths.Skills,
	}

	dateDirs, err := os.ReadDir(paths.Logs)
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return m, fmt.Errorf("reading logs dir: %w", err)
	}

	sort.Slice(dateDirs, func(i, j int) bool {
		return dateDirs[i].Name() < dateDirs[j].Name()
	})

	for _, dateDir := range dateDirs {
		if !dateDir.IsDir() {
			continue
		}
		dateName := dateDir.Name()

		// Skip dirs before marker date
		if !marker.IsZero() {
			dirDate, err := time.Parse("2006-01-02", dateName)
			if err != nil {
				continue
			}
			if dirDate.Before(marker.Truncate(24 * time.Hour)) {
				continue
			}
		}

		dirPath := filepath.Join(paths.Logs, dateName)
		sessionFiles, err := os.ReadDir(dirPath)
		if err != nil {
			continue
		}

		for _, sf := range sessionFiles {
			if filepath.Ext(sf.Name()) != ".jsonl" {
				continue
			}

			filePath := filepath.Join(dirPath, sf.Name())
			summary := summarizeSession(filePath, dateName)
			if summary.EventCount == 0 {
				continue
			}

			m.Sessions = append(m.Sessions, summary)
			m.TotalEvents += summary.EventCount
		}
	}

	m.TotalSessions = len(m.Sessions)
	if m.TotalSessions > 0 {
		m.DateRange = [2]string{m.Sessions[0].Date, m.Sessions[m.TotalSessions-1].Date}
	}

	return m, nil
}

// summarizeSession reads a JSONL file and extracts a lightweight summary
// without keeping all events in memory.
func summarizeSession(filePath, date string) SessionSummary {
	sessionID := strings.TrimSuffix(filepath.Base(filePath), ".jsonl")
	summary := SessionSummary{
		SessionID: sessionID,
		Date:      date,
		FilePath:  filePath,
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		return summary
	}

	toolSet := make(map[string]bool)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	summary.EventCount = len(lines)

	for _, line := range lines {
		var partial struct {
			ToolName         string `json:"tool_name"`
			WorkingDirectory string `json:"working_directory"`
		}
		if json.Unmarshal([]byte(line), &partial) == nil {
			if partial.ToolName != "" {
				toolSet[partial.ToolName] = true
			}
			if partial.WorkingDirectory != "" && summary.WorkingDirectory == "" {
				summary.WorkingDirectory = partial.WorkingDirectory
			}
		}
	}

	for tool := range toolSet {
		summary.ToolNames = append(summary.ToolNames, tool)
	}
	sort.Strings(summary.ToolNames)

	return summary
}

// BuildPrompt takes a prompt template string and replaces config variables.
func BuildPrompt(promptTemplate string, cfg config.Config, globalSkillsDir string) string {
	prompt := promptTemplate

	platform := cfg.Compile.ResolvePlatform()
	shell := "bash"
	if platform == "windows" {
		shell = "powershell"
	}

	replacements := map[string]string{
		"{{MIN_PATTERN_FREQUENCY}}":    strconv.Itoa(cfg.Compile.MinPatternFrequency),
		"{{MIN_TOKEN_SAVINGS}}":        strconv.Itoa(cfg.Compile.MinTokenSavings),
		"{{DEPRECATE_AFTER_SESSIONS}}": strconv.Itoa(cfg.Compile.DeprecateAfterSessions),
		"{{GLOBAL_SKILLS_DIR}}":        globalSkillsDir,
		"{{GLOBAL_CLI_TOOLS}}":         strings.Join(cfg.Scope.GlobalCLITools, ", "),
		"{{PLATFORM}}":                 platform,
		"{{SHELL}}":                    shell,
	}

	for key, val := range replacements {
		prompt = strings.ReplaceAll(prompt, key, val)
	}

	return prompt
}

// claudeOutput is the JSON envelope from `claude --print --output-format json`.
type claudeOutput struct {
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Usage        struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	} `json:"usage"`
	NumTurns   int    `json:"num_turns"`
	DurationMs int64  `json:"duration_ms"`
	SessionID  string `json:"session_id"`
}

// parseClaudeOutput parses the JSON output from `claude --print --output-format json`.
func parseClaudeOutput(data []byte) (claudeOutput, error) {
	var out claudeOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("parsing claude output: %w", err)
	}
	return out, nil
}

// RunCompile is shared by the command and the daemon. Search is deliberately
// one-shot here. Neither trigger can opt into project commands or extra turns.
func RunCompile(paths config.Paths, cfg config.Config, promptTemplate string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return compileOnce(ctx, paths, cfg, promptTemplate)
}

func compileOnce(ctx context.Context, paths config.Paths, cfg config.Config, promptTemplate string) error {
	start := time.Now()
	root, err := filepath.Abs(paths.Root)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(paths.Root) {
		paths = config.PathsFromRoot(root)
	}
	manifest, err := BuildManifest(paths)
	if err != nil {
		return fmt.Errorf("building manifest: %w", err)
	}
	if manifest.TotalSessions == 0 {
		fmt.Println("[AJ] No new sessions to process")
		return nil
	}
	fmt.Printf("[AJ] %d sessions, %d events (%s to %s)\n", manifest.TotalSessions, manifest.TotalEvents, manifest.DateRange[0], manifest.DateRange[1])
	var analysis TraceAnalysisResult
	if cfg.Compile.DeterministicThreshold < 1 {
		analysis, err = RunTraceAnalysis(paths, cfg)
		if err != nil {
			fmt.Printf("[AJ] Trace analysis failed: %v\n", err)
		}
	}
	if analysis.PatternsFound > 0 && len(analysis.Deterministic) == 0 && analysis.LLMCount == 0 {
		return fmt.Errorf("cannot safely reconstruct program from recorded writes")
	}
	useModel := len(analysis.Deterministic) == 0 || analysis.LLMCount > 0
	work, err := os.MkdirTemp(paths.Root, ".compile-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	var model *LLMBackend
	generate := func(ctx context.Context, dir string, _ search.Step, _ search.Verdict) error {
		staged := paths
		staged.Skills = filepath.Join(dir, "skills")
		if err := os.MkdirAll(staged.Skills, 0700); err != nil {
			return err
		}
		if len(analysis.Deterministic) > 0 {
			backend := NewDeterministicBackend(staged, cfg.Compile.ResolvePlatform())
			backend.history = analysis.history
			if _, err := backend.Compile(ctx, analysis.Deterministic); err != nil {
				return err
			}
		}
		if !useModel {
			return nil
		}
		manifest.ExistingSkillsDir = paths.Skills
		manifest.SkillsDir = staged.Skills
		manifest.LocalOutputs = localOutputs(manifest.Sessions, dir)
		model = NewLLMBackend(LLMBackendConfig{Paths: staged, Cfg: cfg, PromptTemplate: promptTemplate, Manifest: manifest})
		_, err := model.Compile(ctx, nil)
		return err
	}
	r, err := search.Run(ctx, work, search.Plan{}, generate, nil)
	if err != nil {
		return err
	}
	selected := r.Attempts[r.Selected-1]
	created, updated, err := exportBatch(ctx, paths, selected.Dir(work), manifest.LocalOutputs)
	if err != nil {
		return err
	}
	if model != nil {
		model.record(created, updated)
	} else {
		fmt.Println("[AJ] All patterns compiled deterministically — skipping LLM (zero tokens)")
	}
	if err := WriteMarker(paths.CompileMarker, start.UTC()); err != nil {
		return fmt.Errorf("writing marker: %w", err)
	}
	fmt.Printf("[AJ] Generated %d new and %d updated skills (behavior unverified). Review before running.\n", created, updated)
	return nil
}

// TraceAnalysisResult describes the routing decision without writing skills.
type TraceAnalysisResult struct {
	history       []ingest.Event
	PatternsFound int
	Deterministic []trace.Pattern
	LLMCount      int
}

// RunTraceAnalysis discovers and parameterizes patterns for the generator.
func RunTraceAnalysis(paths config.Paths, cfg config.Config) (TraceAnalysisResult, error) {
	var result TraceAnalysisResult

	events, err := GatherUnprocessedLogs(paths, cfg.Compile.MaxContextLines)
	if err != nil {
		return result, fmt.Errorf("gathering events: %w", err)
	}
	if len(events) == 0 {
		return result, nil
	}

	// Load IR catalog if available
	var irMatcher *ir.Matcher
	if _, statErr := os.Stat(paths.IRCatalog); statErr == nil {
		cat, loadErr := ir.LoadCatalog(paths.IRCatalog)
		if loadErr == nil {
			irMatcher = ir.NewMatcher(cat)
		}
	}

	// Build trace graph
	var g *trace.TraceGraph
	if irMatcher != nil {
		g = BuildGraphWithIR(events, irMatcher)
	} else {
		g = trace.BuildGraph(events)
	}
	if len(g.Nodes) == 0 {
		return result, nil
	}

	// Detect data-flow edges
	trace.DetectDataFlowEdges(g, events, 5)

	// Find hot paths
	hotPaths := trace.FindHotPaths(g, cfg.Compile.MinPatternFrequency, 2, 20)
	if len(hotPaths) == 0 {
		return result, nil
	}

	// Rank and take top N
	ranked := trace.RankHotPaths(hotPaths)
	maxPatterns := cfg.Compile.MaxPatternsPerCompile
	if maxPatterns <= 0 {
		maxPatterns = 10
	}
	topPaths := make([]trace.HotPath, 0, maxPatterns)
	for i := 0; i < len(ranked) && i < maxPatterns; i++ {
		topPaths = append(topPaths, ranked[i].HotPath)
	}

	// Parameterize
	patterns := trace.Parameterize(topPaths, events, g)
	result.PatternsFound = len(patterns)
	patterns = bundlePatterns(patterns, events)
	if n := result.PatternsFound - len(patterns); n > 0 {
		fmt.Printf("[AJ] Skipped %d incomplete or inconsistent source patterns\n", n)
	}

	// Score with data-flow bonus and route
	detBatch, llmBatch := routePatternsWithDataFlow(patterns, cfg.Compile.DeterministicThreshold, g)
	result.history = events
	result.Deterministic = detBatch
	result.LLMCount = len(llmBatch)
	return result, nil
}

// routePatternsWithDataFlow routes patterns using data-flow-enhanced scoring.
func routePatternsWithDataFlow(patterns []trace.Pattern, threshold float64, g *trace.TraceGraph) (deterministic, llm []trace.Pattern) {
	for _, p := range patterns {
		dfCount := 0
		for i := 0; i < len(p.Steps)-1; i++ {
			fromID := p.Steps[i].NodeID
			toID := p.Steps[i+1].NodeID
			if adj, ok := g.Edges[fromID]; ok {
				if edge, ok := adj[toID]; ok && edge.DataFlow {
					dfCount++
				}
			}
		}
		score := trace.ScorePatternWithDataFlow(p, dfCount)
		if score >= threshold && !unresolvedWrites(p) {
			deterministic = append(deterministic, p)
		} else {
			llm = append(llm, p)
		}
	}
	return
}
