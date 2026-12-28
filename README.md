# AgentJIT

**Turn recurring work into programs you can verify and reuse.**

AgentJIT (`aj`) is a just-in-time compiler for coding agents. Our goal is an **open framework for program generation, verification and reuse**. A developer, coding agent or CI job should be able to submit a task, examples and an independent check, then get back a program and the evidence for when to use it.

Today, AgentJIT observes Claude Code tool calls, finds recurring sequences and compiles them into skills. For supported patterns it can generate parameterized Bash and PowerShell scripts locally.

[Quick start](#quick-start) · [Installation](#installation) · [Experiment report](docs/2026-12-28-what-should-agentjit-remember.md) · [Framework proposal](docs/verified-programs.md)

## From scripts to programs

Suppose twenty repositories need the same API migration. A text replacement can rename a local function by mistake and still leave the project building. A Go tool can inspect which symbol each call refers to. An independent checker can then verify that every required call changed and every unrelated reference stayed intact.

In the [proposed framework](docs/verified-programs.md), a project could plug in its own generator, build tools and verifier through a JSON interface. The generator could produce a CLI and supporting packages. AgentJIT would build the program, test it on fresh inputs, feed failures back for repair and verify the result on every reuse.

> **Project status**
>
> Multi-file program generation, third-party adapters and automatic verification on reuse are proposed features. Today, you can use `aj bench` to test an agent against a project-defined verification command.

## What the experiments showed

| Question | Result |
| --- | --- |
| Does a successful build prove the migration worked? | All 24 synthetic Go projects built. The compiled script edited 8 correctly. A handwritten Go tool got all 24 right. |
| When did reuse save time? | When a fresh run tried the script first, reuse avoided 16 failed attempts per 24 projects and saved 29.5% of elapsed time. With the better tool first, it saved 0.35%. Both figures exclude initial learning. |
| Does a compiled skill save tokens? | The [original benchmarks](docs/superpowers/specs/2026-07-06-benchmark-findings.md) found no consistent savings at comparable accuracy. |

The six local experiments used simulated operations and synthetic projects. The next test is whether AgentJIT can generate a tool that holds up against the best existing option on real repositories.

Read [What should AgentJIT remember?](docs/2026-12-28-what-should-agentjit-remember.md) for the methods, failure cases and trade-offs. See the [benchmark guide](bench/README.md) for how `aj bench` counts attempts, verification and cost.

## Supported Agent Harnesses

| Harness | Status | Hook Mechanism | Notes |
|---------|--------|----------------|-------|
| [Claude Code](https://claude.ai/code) | **Supported** | Native hooks for tool results and session events | Install with `aj init` |
| [Codex](https://github.com/openai/codex) | Planned | — | — |
| [Gemini CLI](https://github.com/google-gemini/gemini-cli) | Planned | — | — |
| [GitHub Copilot](https://github.com/features/copilot) | Planned | — | — |
| [Cursor](https://cursor.com) | Planned | — | — |

> Want support for another harness? Open an issue.

## Installation

### Homebrew (macOS / Linux)

```bash
brew install agent-jit/tap/aj
```

### Shell Script (macOS / Linux)

```bash
curl -fsSL https://raw.githubusercontent.com/agent-jit/AgentJIT/main/install.sh | sh
```

### Manual Download

Download the binary for your platform from [Releases](https://github.com/agent-jit/AgentJIT/releases) and place it on your `PATH`.

```bash
# macOS (Apple Silicon)
curl -Lo aj.tar.gz https://github.com/agent-jit/AgentJIT/releases/latest/download/aj_$(curl -s https://api.github.com/repos/agent-jit/AgentJIT/releases/latest | grep tag_name | cut -d '"' -f4 | tr -d v)_darwin_arm64.tar.gz
tar xzf aj.tar.gz aj
sudo mv aj /usr/local/bin/
rm aj.tar.gz

# macOS (Intel)
curl -Lo aj.tar.gz https://github.com/agent-jit/AgentJIT/releases/latest/download/aj_$(curl -s https://api.github.com/repos/agent-jit/AgentJIT/releases/latest | grep tag_name | cut -d '"' -f4 | tr -d v)_darwin_amd64.tar.gz
tar xzf aj.tar.gz aj
sudo mv aj /usr/local/bin/
rm aj.tar.gz

# Linux (x86_64)
curl -Lo aj.tar.gz https://github.com/agent-jit/AgentJIT/releases/latest/download/aj_$(curl -s https://api.github.com/repos/agent-jit/AgentJIT/releases/latest | grep tag_name | cut -d '"' -f4 | tr -d v)_linux_amd64.tar.gz
tar xzf aj.tar.gz aj
sudo mv aj /usr/local/bin/
rm aj.tar.gz
```

**Windows (PowerShell)**

```powershell
$release = Invoke-RestMethod "https://api.github.com/repos/agent-jit/AgentJIT/releases/latest"
$version = $release.tag_name -replace '^v', ''
$url = "https://github.com/agent-jit/AgentJIT/releases/latest/download/aj_${version}_windows_amd64.zip"
Invoke-WebRequest -Uri $url -OutFile aj.zip
Expand-Archive aj.zip -DestinationPath .
Move-Item aj.exe "$env:LOCALAPPDATA\Microsoft\WindowsApps\aj.exe" -Force
Remove-Item aj.zip
```

### Go Install

```bash
go install github.com/agent-jit/agentjit/cmd/aj@latest
```

### Build from Source

Use Go 1.24 or later.

```bash
git clone https://github.com/agent-jit/AgentJIT.git
cd AgentJIT
make install    # builds and copies to /usr/local/bin/aj
```

## Quick start

Install `aj` and make sure Claude Code is on your `PATH`. Run the following command in a project where you want to collect tool calls.

```bash
aj init --local
```

Use `aj init` for global hooks. The next Claude Code session starts the daemon. The hooks record tool results in `~/.aj/` by default. You can also import earlier sessions with `aj bootstrap`.

After repeating a workflow across sessions, inspect the patterns and trigger compilation.

```bash
aj trace
aj compile
aj skills list
aj stats
```

Review the generated files in `~/.aj/skills/` before running them. `aj stats` tracks whether a skill invocation succeeded. Use project tests or a task-specific checker to confirm the result.

## Architecture

### How compilation works today

1. **Collect events.** Claude Code hooks send tool results and session-end events to `aj ingest`. AgentJIT writes normalized events to JSONL logs.
2. **Find repeated work.** The compiler builds a trace graph, ranks recurring sequences and identifies arguments that vary across runs.
3. **Generate skills.** The deterministic compiler emits scripts for supported, high-confidence patterns. AgentJIT can also invoke Claude Code to analyze logs and write skills.
4. **Track use.** The [skill tracker](internal/stats/skill_tracker.go) records execution outcomes and reads estimated savings from skill metadata. Benchmark tasks can use a separate [verification command](internal/bench/verifier.go).

Compilation is manual by default. The daemon also supports `interval` and `event_count` triggers. Set `AJ_HOME` to change the data directory.

### Filesystem Layout

```
~/.aj/
├── config.json                 # Configuration with sensible defaults
├── daemon.pid                  # Daemon process ID
├── daemon.sock                 # IPC endpoint (Unix socket; named pipe on Windows)
├── logs/                       # Date/session-partitioned JSONL
│   └── 2026-04-01/
│       └── session_abc123.jsonl
├── skills/                     # Compiled skills (auto-generated)
├── stats.jsonl                 # Token usage and skill execution metrics
├── compile-log.jsonl           # Compiler activity log
└── last_compile_marker         # Timestamp of last compile run
```

## Configuration

Selected [defaults](internal/config/config.go) in `~/.aj/config.json` control how often a pattern must occur and when compilation runs.

```json
{
  "daemon": { "idle_timeout_minutes": 30 },
  "ingestion": { "max_response_bytes": 512, "log_retention_days": 30 },
  "compile": {
    "trigger_mode": "manual",
    "trigger_interval_minutes": 30,
    "trigger_event_threshold": 100,
    "min_pattern_frequency": 3,
    "min_token_savings": 500,
    "deterministic_threshold": 0.6
  },
  "scope": {
    "global_cli_tools": ["kubectl", "az", "gh", "docker", "aws", "gcloud", "terraform", "helm", "ssh", "scp"],
    "cross_project_threshold": 2
  }
}
```

Use dot notation to inspect or update settings.

```bash
aj config get compile.trigger_mode
aj config set compile.min_pattern_frequency 5
aj config reset
```

## CLI Reference

| Command | Description |
|---------|-------------|
| `aj init` | Create `~/.aj/`, install hooks, write config |
| `aj init --local` | Install hooks into project-local settings |
| `aj init uninstall` | Remove global hooks and keep recorded data |
| `aj daemon start` | Start background daemon |
| `aj daemon stop` | Stop daemon gracefully |
| `aj daemon status` | Show PID, uptime, event count |
| `aj compile` | Manually trigger compilation |
| `aj trace` | Interactive TUI for exploring trace graph and hot paths |
| `aj bootstrap` | Import historical Claude Code transcripts |
| `aj config get [KEY]` | Read config values |
| `aj config set KEY VAL` | Write config values |
| `aj skills list` | List generated skills, frequency and estimated savings |
| `aj skills remove NAME` | Remove a compiled skill |
| `aj stats` | Show usage statistics and estimated savings |
| `aj stats --json` | Output stats as JSON |
| `aj stats reset` | Clear recorded statistics |
| `aj bench --help` | Explore task suites, fixtures and baseline comparisons |
| `aj ingest` | Receive hook JSON from stdin |

## Development

```bash
make build        # Build binary to ./aj
make test         # Run all tests
make clean        # Remove build artifacts
make install      # Install to /usr/local/bin/aj
```

## License

[MIT](LICENSE)
