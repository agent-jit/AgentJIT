# An open framework for verified programs

**Design proposal · 28 December 2026**

[AgentJIT](../README.md) currently turns tool traces into skills. This proposal extends the same idea to a program that an agent, developer or CI job can build once and use on new inputs. The public adapter interface and the reuse loop described below are still under design. [Try the existing benchmark](#what-you-can-try-today) to get started with a project-defined check.

## Start with a task that repeats

A team is replacing a deprecated Go API across twenty repositories. The first repository supplies a few examples of correct changes. The team wants a command it can run on the other nineteen, with an explanation whenever the command cannot handle a case.

A generator could produce a Go module with a CLI, a package that resolves symbols, a rewriter and tests. AgentJIT would build that module once per revision and run the same binary against different repositories. A shell script, an existing tool and the generated module could all enter the same evaluation.

A useful boundary is whether we can describe the inputs, run the program again and check the output independently. A multi-file migration tool meets that test. A service that needs live production traffic and irreversible writes is a poor first target.

## Two ways to use the framework

- **Call AgentJIT as a tool.** An agent or CI job supplies a task directly, even with no session history. It receives a machine-readable decision, the artifact reference if accepted, verification results, attempts and cost. A skill produced by `aj compile` could also serve as a starting candidate.
- **Bring your own tools.** A project registers executables for generation, building, running and verification. It can change the model, use a deterministic generator or skip generation and supply an existing program. An optional challenger proposes difficult inputs and deliberately wrong outputs to test the verifier.

Start with a versioned JSON protocol over standard input and output. Adapters can be written in any language. An SDK or an MCP server could wrap the same protocol later.

## A proposed integration

The following example sketches a task description. The project supplies the named adapters and case sets.

```json
{
  "version": 1,
  "task": "go-api-migration",
  "goal": "Rename direct calls of the package function OldName to NewName. Preserve other references.",
  "examples": "cases/development",
  "generator": "coding-agent",
  "build": "build-go-cli",
  "run": "apply-migration",
  "verify": "check-go-migration",
  "max_attempts": 4
}
```

| Step | Input | Output |
| --- | --- | --- |
| Generate | Goal, development examples, previous candidate and failure details | A source directory or a patch to the previous candidate |
| Build | Candidate source and a pinned toolchain | A runnable artifact and its digest, or diagnostics |
| Run | Artifact and a fresh copy of one input | Proposed edits, logs and exit status |
| Verify | Original input, proposed result and project-owned checks | Pass, fail with a counterexample, or an inconclusive result |

### How a candidate earns reuse

```mermaid
flowchart TD
    A["Task and examples"] --> B["Generate or revise"]
    B --> C["Build and run"]
    C --> D{"Development checks"}
    D -->|"Failure with budget left"| B
    D -->|"Inconclusive or final failure"| H["Hand back to caller"]
    D -->|"Pass"| E["Freeze artifact"]
    E --> F{"Held-out checks"}
    F -->|"Fail or inconclusive"| H
    F -->|"Pass"| G["Offer for opt-in reuse"]
```

AgentJIT would enforce the attempt budget and reject revisions that break previously passing cases. Build errors and failed development checks can guide a repair. Freeze the selected artifact before evaluating held-out cases. Keep those cases out of the repair loop. If the artifact fails the final check, return the failure to the caller and keep the artifact inactive.

## What verification would mean

For the migration, check that every targeted call resolves to the new package function. Also check that unrelated names, function values, comments and files stay unchanged. Test the verifier itself with known mistakes, including a local variable that shadows the new name. A tool that changes nothing should fail on an unmigrated input and succeed on an already migrated one.

Keep the verifier and its fixtures outside the candidate’s writable workspace. Run untrusted builds and programs in an isolated runner without production credentials. A temporary directory alone does not isolate a process. The first integration should export a reviewable diff and leave external writes to the caller.

Reuse is opt-in. Record the artifact, verifier and environment versions alongside the evidence. Check each new result and suspend reuse on a mismatch or failure. Retain a minimal, reviewed counterexample for the next regression test.

## What you can try today

The current benchmark accepts a JSONL task with a project-defined check. For example, in a trusted Go test project with a failing migration test, put the following line in `tasks.jsonl`.

```json
{"id":"rename-api","prompt":"Migrate direct calls of OldName to NewName. Preserve function values.","verify":{"command":["go","test","./..."]}}
```

Run the benchmark from the test project. This invokes Claude Code for each attempt and may incur model costs.

```bash
aj bench --tasks tasks.jsonl --rollouts 3 --json
```

This measures whether an agent completes the task. It does not produce a reusable migration tool. Today the agent and the verifier share a copy of the project, so a test stored there can change during the run. See [benchmark isolation and accounting](../bench/README.md) before running a suite.

## First experiment

The [earlier migration experiment](2026-12-28-what-should-agentjit-remember.md#where-reuse-saved-time) selected a handwritten Go tool. Automatic generation of a comparable tool remains unproven.

Compare a fresh coding agent per repository, the best existing tool selected from earlier runs and a generated program reused across projects. Use the same independent checks. Count generation, builds, failed attempts, review time and handoffs. Report incorrect outputs and rejected valid results separately. Expand reuse only if it saves total work without sacrificing correctness or shifting the work to reviewers.

The current [compiler backend](../internal/compile/backend.go), [benchmark runner](../internal/bench/runner.go) and [command verifier](../internal/bench/verifier.go) are starting points. A public adapter contract would let external tools participate without importing AgentJIT’s internal Go packages.
