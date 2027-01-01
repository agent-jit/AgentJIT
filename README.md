<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/agentjit-dark.svg">
    <img src="docs/assets/agentjit.svg" alt="AgentJIT" width="248">
  </picture>
</h1>

**Compile experience into programs.**

If you keep asking Claude Code to run the same sequence of commands, AgentJIT (`aj`) can learn the sequence from tool history and turn it into a skill with a script you can inspect. You can start with the sessions you already have.

For example, imagine checking a deployment after every rollout. The namespace changes, but the commands to check rollout status and list pods stay the same. AgentJIT looks for that pattern across sessions, identifies changing arguments and can generate a Bash or PowerShell script. Check the script and its arguments before using it on a real cluster.

[Quick start](#quick-start) · [Offline demo](#try-the-offline-demo) · [Installation](#installation) · [How it works](#architecture) · [Experiments](#what-the-experiments-showed) · [Design](docs/verified-programs.md)

## Quick start

[Install `aj`](#installation) and put Claude Code on your `PATH`. In a project where you want to collect tool calls, run the following command.

```bash
aj init --local
```

Use `aj init` for global hooks. The next Claude Code session starts the daemon. The hooks record tool results in `~/.aj/` by default. You can also import earlier sessions with `aj bootstrap`.

Repeat a workflow in at least three sessions with the default settings. Inspect the patterns, compile and list the results. Compilation is manual by default. It may call Claude Code and incur model costs.

```bash
aj trace
aj compile
aj skills list
aj stats
```

Review the generated files in `~/.aj/skills/` before running them. `aj stats` tracks whether a skill invocation succeeded. Use project tests or a task-specific checker to confirm the result.

When a repeated workflow writes and runs a small program, AgentJIT can bundle its source with the skill. Use `aj run NAME` to run a reviewed bundle. With a trusted replay checker, the calling agent can fix a failure once and AgentJIT can verify and install the revision at session end. See the [two-file demo and SkillLearnBench results](docs/program-repair.md).

For a bundled skill, you can also [generate a shadow evaluator](docs/shadow-evaluator.md) from three example outputs and their requests. Compare exit status and inferred rules with checks written by a coding agent, then challenge the checks once. An optional [independent check and calibration](docs/shadow-evaluator.md#add-an-independent-check) can catch errors shared by the program and the original checker. Shadow results never trigger repairs or installation.

## Try the offline demo

[PR #23](https://github.com/agent-jit/AgentJIT/pull/23) includes a rollout example you can try without a model, an account or a real cluster. In a checkout that includes that change, use Go 1.24+, Bash and Python 3 on Linux or macOS.

```bash
go build -o ./aj ./cmd/aj
python3 examples/rollout/demo.py ./aj
```

The demo compiles four simulated sessions into a Bash script. Watch the original script ignore a new replica count, then see two deterministic edits fix the argument and reject bad inputs. The selected script runs against three unseen cases. The demo uses a temporary home and deletes it on exit.

## Improving a skill

The first question is whether the skill does the right work on a new input. A command can exit successfully after editing the wrong file. A rollout script that restarts after a read error can accidentally repeat a write.

For some fixed Bash workflows, ordinary `aj compile` infers read checks from successful history. When a read fails, the current agent gets the error. If it safely finishes the remaining reads in order, AgentJIT can learn to retry that exact read once on the same failure in a later session. It never repeats a write as part of recovery. This needs no custom evaluator or second agent. See [supported commands, limits and offline results](docs/trace-recovery.md).

Teams with independent checks can use [`aj compile --search plan.json`](docs/skill-search.md). It compares revisions of a single skill and reports the result. Add `--apply` to install the winner of a new run. Only use a trusted plan because its commands run with your permissions.

The [design notes](docs/verified-programs.md) explain how the same engine can compare larger programs.

## What the experiments showed

| Question | Result |
| --- | --- |
| Does a successful build prove the migration worked? | All 24 synthetic Go projects built. The compiled script edited 8 correctly. A handwritten Go tool got all 24 right. |
| When did reuse save time? | When a fresh run tried the script first, reuse avoided 16 failed attempts per 24 projects and saved 29.5% of elapsed time. With the better tool first, it saved 0.35%. Both figures exclude initial learning. |
| Does a compiled skill save tokens? | The [original benchmarks](docs/superpowers/specs/2026-07-06-benchmark-findings.md) found no consistent savings at comparable accuracy. |

The six local experiments used simulated operations and synthetic projects. The best migration tool in these experiments was handwritten. We still need to test generated alternatives on real projects.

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
| `aj evaluator build NAME` | Infer output rules and optionally generate a shadow evaluator |
| `aj evaluator check NAME` | Compare shadow checks on an existing result |
| `aj evaluator calibrate NAME CASES.json` | Measure an independent checker on labeled input groups |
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
