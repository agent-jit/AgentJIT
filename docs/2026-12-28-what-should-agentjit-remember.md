# What should AgentJIT remember?

*Engineering notes · 28 December 2026*

All 24 Go test projects compiled after AgentJIT ran its migration script. Only eight had the right edits.

AgentJIT turns an agent’s repeated actions into reusable skills. A script that repeats the wrong edit can earn an excellent success rate if we only record whether it ran. AgentJIT should remember which tool worked, when it worked and how to check the result.

The project’s early benchmarks measured token savings. At comparable accuracy, `shellseq` and `aksops` showed no clear savings. A handwritten `migrate` skill used about 25% more tokens. One `nullcheck` run was inconclusive. We wondered whether AgentJIT could instead save the time an agent spends repeating a failed attempt.

## Learning when to stop

Our simulated Azure Kubernetes runbook allowed retries on temporary read failures. It prohibited repeating a write. We checked the order, arguments and number of commands, including when the script should stop.

Qwen2.5-Coder 1.5B passed 9 of 19 cases on its first try. Asked to rewrite the whole policy, it kept repeating a rejected answer. Showing it the expected and actual call counts for each error brought the score to 18. A deterministic program using the same evidence produced an identical script.

On a harder set, two policies both scored 30 out of 42. Retrying every failed read caused unnecessary retries in 12 cases. Stopping on unknown errors gave up too soon in 12 others.

A checker built from 12 accepted traces caught all 54 deliberately broken traces. The old check missed 42. Cross-checking the model’s error classifications resolved 40 of the 42 harder cases and handed two back to the agent. On a separate test with new error names, it stopped too early twice.

## What survived a restart

Saving the model’s first answers produced 46 wrong decisions in 201 scenarios. We then tested retrying and stopping offline without a model, keeping choices that passed on a second input. After a restart, those rules produced 78 completions, 93 correct stops and 30 handoffs. We observed no wrong decisions in that run.

Table lookup and compiled scripts made identical decisions. Compilation cut shell launches by 36.8% but elapsed time by only 1%. When we changed what some errors meant, stale rules made 45 mistakes. Retesting and relearning the affected rules restored the original results.

---

## Where reuse saved time

On the 24 Go migrations, exact line replacements got 16 right. A handwritten tool that resolved each Go symbol got all 24. Our experimental runtime remembered which tool passed on different inputs, checked each new result and withdrew that choice on failure.

How much did remembering the tool save? That depended on which one a fresh run tried first.

| First tool tried | Attempts, fresh / reuse | Fresh time | Reuse time | Time saved |
| --- | ---: | ---: | ---: | ---: |
| Compiled script | 40 / 24 | 30.486 s | 21.492 s | 29.5% |
| Go symbol tool | 24 / 24 | 22.295 s | 22.217 s | 0.35% |

*Attempts are per 24 projects. Times cover two passes with the measurement order reversed, excluding learning. Both strategies verified all outputs in each pass.*

Reuse avoided 16 failed attempts per pass when the script came first. Charging all six setup runs to reuse reduced the saving to 9.3%. With the better tool first, setup made reuse slower. If the best tool is obvious, call it directly and keep the checks.

## A verifier can learn the wrong lesson

Our first tests let six of nine faulty tools qualify for reuse. Limiting the scope of edits cut that to two. Tests for the missed paths caught all nine. Would a model learn to catch unfamiliar errors?

We asked the model to write rules for a migration that renamed direct calls while preserving references to the function itself.

```go
u := OldName(t)    // Rename this call.
f := OldName       // Keep this function value.
```

Feedback alone failed to produce a usable rule in four of five runs. When we narrowed the possible checks, the model classified all 26 training examples correctly. Yet it caught only 24 to 32 of 48 unfamiliar errors. All five runs missed an incorrect rename of the function value above.

We added a second question to the verifier. Alongside **what must change**, it checked **what may change** against a list learned from correct edits. Together the checks caught all 48 unfamiliar errors and all 16 familiar ones, while accepting all 24 valid edits. Deterministic search matched that result. The list alone would have allowed a tool that changed nothing.

Then Go generics broke the checker. It misread `OldName[int](v)` as a function value and caught only 4 of 16 bad edits. We fixed the Go analysis by hand and left the rules frozen. The checker then caught all 16 errors, accepted all 16 valid edits and handled 40 additional mixed cases correctly.

---

## Can a model find new mistakes?

A challenger tries to break a tool or slip a bad edit past a verifier. We compared seven strategies on both tasks, with 12 attempts per seed and five seeds. That gave us 840 attempts at varying compute cost.

Open generation with feedback yielded no usable proposals in 120 tries. The model hit its token limit 94 times. A Go grammar helped with syntax but left many repeats. We then let the model choose among six options per attempt.

One choice changed `f := OldName` to `f := Alt`. Three checks passed even though a function now returned 12 instead of 18. A rule-based generator found the same edit under another seed.

We counted each missed error once per verifier and edit location in each round. The rules exposed 13.6 such gaps on average. Model selection exposed 8.2 and random selection 7.4.

We also counted only errors that changed behavior. In four of five rounds, the model exposed a gap that the rules missed that round. Across all rounds, the rules exposed 18 gaps, including all 10 the model found. No model strategy found a new error category outside the full rule library.

## What to build next

**1. Record verified outcomes.** The [skill tracker](https://github.com/agent-jit/AgentJIT/blob/5947d538c87d19047383da2226410b5b809386c1/internal/stats/skill_tracker.go) gives a skill credit when the tool reports success. Extend `aj stats` to distinguish execution, verification and handoff. Track retries, rejected outputs and elapsed time. Replace headline savings estimates in the README with measured results.

**2. Make reuse opt-in and reversible.** Let `aj compile` propose candidates. Test trusted local edits on distinct inputs and known failures in disposable copies. Recheck every use. Save failures and suspend reuse when a check fails or the tool, verifier or environment changes. Exclude external writes from replay.

**3. Test against the best fixed tool.** Replay real migrations in date order. Pick the baseline tool using only earlier runs. Give both paths identical checks. Expand reuse only if it reduces retries and total time, including setup and review, without increasing wrong outputs or handoffs.

In the next model experiment, hide entire classes of known failures. Ask a stronger model to invent tests. Measure which missing classes it recovers beyond the rules and how often it rejects valid work.

*Scope and sources. Six local experiments used simulated operations and synthetic Go packages. Model-assisted trials used Qwen2.5-Coder 1.5B Instruct. The prototypes remain separate from [AgentJIT main at 5947d53](https://github.com/agent-jit/AgentJIT/tree/5947d538c87d19047383da2226410b5b809386c1). The [earlier token study](https://github.com/agent-jit/AgentJIT/blob/5947d538c87d19047383da2226410b5b809386c1/docs/superpowers/specs/2026-07-06-benchmark-findings.md) used Claude Code. These results do not estimate production performance.*
