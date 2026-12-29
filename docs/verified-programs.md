# Improving a generated skill

**Design proposal · 28 December 2026**

A developer asks a coding agent to check a rollout in several namespaces. The agent runs the same commands each time. [AgentJIT](../README.md) can already find that sequence and generate a skill. The developer should be able to review it without writing a task specification, building a test harness or choosing a search strategy.

What happens when a read times out halfway through? The skill might stop too early. It might also restart the whole sequence and repeat a write. A project with a simulated cluster can compare different ways to handle the timeout before anyone uses the script on a real cluster.

## One default and an optional improvement loop

| | Everyday compilation | Project-defined evaluation |
| --- | --- | --- |
| Input | Repeated tool calls | A skill, a budget and independent checks |
| Generation | Deterministic where possible, one Claude Code fallback when needed | Start with the skill, then revise it using development feedback |
| Execution | Generate files for review | The project evaluator decides how to test a copy |
| Evidence | Generated, with [history checks](trace-recovery.md) for eligible reads | Development scores and a separate final check |
| Cost | No additional model calls for search | Explicit limit on revisions and elapsed time |

The first column is the default. [PR #23](https://github.com/agent-jit/AgentJIT/pull/23) implements the second for one existing AgentJIT skill. See the [offline demo](../README.md#try-the-offline-demo). Neither mode should replay recorded commands against live services. A successful invocation in `aj stats` tells us that the tool reported success. It cannot establish that an operation changed the intended resource.

## How selection works

In [Beating Neural Nets with Code](https://trinkle23897.github.io/beating-neural-nets/), each round of ImageNet experiments started several attempts from the same program. The best development result became the starting point for the next round. We can use that idea for scripts as long as a faster or more ambitious program cannot win by breaking a required behavior.

```mermaid
flowchart TD
    A["Generated skill"] --> B["Check a copy on development cases"]
    B --> C{"Required checks pass?"}
    C -->|Yes| D["Compare with the best valid version"]
    C -->|No| E["Keep diagnostics for repair"]
    D --> F{"More attempts?"}
    E --> F
    F -->|Yes| G["Revise copies of the same parent"]
    G --> B
    F -->|No| H{"Valid candidate?"}
    H -->|No| I["Keep prior skill"]
    H -->|Yes| J["Freeze winner and check unseen inputs"]
    J -->|Fail or unknown| I
    J -->|Pass| K["Offer checked version"]
```

For the rollout example, require the correct resource and argument order, at most one write and a safe stop on an unknown error. Among candidates that meet those constraints, prefer the one that completes more recoverable cases within the retry budget. A failing program may supply useful repair feedback. It can never displace a valid program. Keep the incumbent on a tie.

A single attempt preserves today's cost. One revision per round supports sequential repair. Several revisions per round let independent proposals compete. Bound the number of attempts even when every one fails. Stop early if a valid candidate reaches the project's target. The final check sees only the selected version, once. Keep its examples and diagnostics out of the search.

## What belongs in the product

**Workflow discovery** reads traces, identifies repeated work and proposes parameters. It knows about Claude Code sessions and the existing deterministic compiler.

**Program search** needs a directory of files, a way to propose changes and a way to evaluate them. It records parent versions, constraints, scores and costs. It should know nothing about shell syntax, session logs or skill packaging.

**Skill export** turns the selected directory into the files the agent uses. Keep candidates outside the active skills directory. A failed or interrupted search must leave the previous version available. Associate any verification claim with the exact version and the checks that ran.

A project can supply a trusted generator or evaluator as a command using versioned JSON over standard input and output. A generator edits its own copy. The evaluator owns any build, simulation or replay. Keep test fixtures and production credentials out of the candidate workspace. A temporary directory does not isolate an untrusted process. Use a separate sandbox for untrusted programs and adapters.

## Can the same engine improve a larger program?

Consider a Go migration that must change direct calls of `OldName` while preserving function values and unrelated symbols. A candidate directory could contain a Go module, a CLI, a symbol resolver and tests. A project can build that directory and run the binary against disposable copies of several repositories.

Require every targeted call to change and every unrelated reference to stay intact. Then compare coverage or elapsed time. Use the strongest existing tool as a baseline and charge for generation, builds, failed attempts, review and handoffs. In [our earlier experiment](2026-12-28-what-should-agentjit-remember.md#where-reuse-saved-time), the best fixed tool was already competitive. A general-purpose CLI or SDK can wait until another application demonstrates a need for it.

## What you can try today

The existing benchmark accepts a JSONL task with a project-defined check. In a trusted Go test project with a failing migration test, put the following line in `tasks.jsonl`.

```json
{"id":"rename-api","prompt":"Migrate direct calls of OldName to NewName. Preserve function values.","verify":{"command":["go","test","./..."]}}
```

Run the benchmark from the test project. It invokes Claude Code for each attempt and may incur model costs.

```bash
aj bench --tasks tasks.jsonl --rollouts 3 --json
```

This measures task completion. It produces no reusable migration tool. The agent and verifier share a project copy, so a test stored there can change during a run. See [benchmark isolation and accounting](../bench/README.md).

## Delivery and acceptance

1. Keep the [existing compiler](../internal/compile/compiler.go) usable with its current flags, triggers and skill layout. Compare generated scripts with the current release on the same traces and count model invocations.
2. Move generation and selection into a shared engine. Exercise it on the simulated rollout and a multi-file example. Check that one broken revision cannot damage its parent.
3. Offer an explicit way to improve a skill with project checks. Test failures, cancellation and stale versions before relying on the result. Track wrong outputs and handoffs alongside time saved.
4. Consider automatic reuse only after measuring it separately. Recheck each new result and suspend reuse when the tool, evaluator or environment changes.
