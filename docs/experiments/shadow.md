# Can a generated checker catch new errors?

One challenger revision increased explicit detections from 59 to 67 out of 78 faulty variants. It also accepted a real scheduling error that shared the solver's mistaken assumption. Keep [generated checks](../shadow-evaluator.md) in shadow mode.

## What was held out

We used [SkillLearnBench at 1015ac8](https://github.com/cxcscmu/SkillLearnBench/tree/1015ac8628f715057cb1e4cf28be56c44d9720d7) and five task families. The first four families had already appeared in our [repair experiment](../program-repair.md). Schedule planning was new.

1. For each family, tasks 1–3 supplied three synthetic hook histories from real program runs. A successful process and a nonempty output qualified an example. The generator prompt contained the inferred output rules and the three task descriptions. We froze the first version before applying three development mutations per family and revising the checker once. We treated the original development results as good until grading revealed two scheduling errors.
2. We froze both versions before opening scheduling tasks 4–5 or constructing the evaluation mutations. We ran 28 original cases in fresh directories and added four repaired controls from the previous experiment. We used the repaired parent for each of the four known failures. The old failures stayed separate.
3. For each of 13 parent cases, we tried malformed, stale and neutral transformations plus five family-specific edits. Examples include changing a valid security identifier, removing a middle row of a frontier and shifting a meeting by one minute. After removing one exact duplicate within a case, 103 variations remained. Their simulated process exit was always zero. The test focuses on silent errors.
4. We recorded A–D on identical artifacts before running the upstream pytest checks. We remapped container paths locally and set working-directory variables for scheduling. A passing test suite defines a correct artifact throughout. We counted output-related parser failures as incorrect and used the grader's labels even when it tolerated extra content. This local comparison is outside the official leaderboard.

The coding agent in the same session supplied Python source through `--prompt` and `--stdin` and wrote the challenger and held-out mutation code. It had prior context about the older tasks. The scripts use separate development and evaluation examples. The author was shared. A sandbox restriction prevented a separate Codex CLI session. Replaying saved messages through `--generator` and `--challenger` reproduced all five profiles. We measured the behavior of these frozen programs. We did not measure independent model generations, fully unattended builds or performance on an unseen population of workflows.

## Paired results

The main comparison uses the 95 variations of the 12 parents that passed upstream grading. This isolates newly introduced errors. The eight variations of the already-wrong scheduling parent are reported separately in the [full results](shadow-verdicts.csv). With all 103 variations, 86 were wrong and A/B/C/D flagged 0/13/65/74 of those explicitly.

| Arm | Fail on wrong (78) | Pass on wrong | Unknown on wrong | Fail on correct (17) | Pass on correct | Unknown on correct | p50 / p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| A · exit | 0 | 78 | 0 | 0 | 17 | 0 | <0.01 / <0.01 |
| B · exit + inferred rules | 12 | 66 | 0 | 0 | 17 | 0 | 0.03 / 0.28 |
| C · B + generated checker | 59 | 14 | 5 | 6 | 10 | 1 | 85.96 / 237.01 |
| D · B + revised checker | 67 | 2 | 9 | 5 | 10 | 2 | 154.90 / 3017.74 |

An abstention counts separately. On the 66 wrong results that passed structural checks, C detected 47 and D detected 55. D retained all 59 C detections, caught eight additional errors and moved four other errors from pass to unknown. A hypothetical policy escalating every failure and abstention would request 0, 12, 71 and 83 reviews out of 95 respectively. Both C and D would escalate 7 of 17 correct variations. No shadow decision triggered a real agent handoff. This intentionally error-heavy set cannot estimate production intervention rates.

| Family | Faulty variants | C caught | D caught | D abstained | D missed |
| --- | ---: | ---: | ---: | ---: | ---: |
| Offer letters | 21 | 16 | 18 | 3 | 0 |
| Earthquake distances | 21 | 19 | 19 | 2 | 0 |
| Financial analysis (13F) | 17 | 13 | 17 | 0 | 0 |
| DBSCAN tuning | 12 | 5 | 6 | 4 | 2 |
| Schedule planning | 7 | 6 | 7 | 0 | 0 |

- D recomputed 13F rankings. It caught substitutions with valid but incorrect managers and securities. A full table scan raised tail latency. Three extra unasked answers and two duplicate frontier rows account for all five false alarms under the upstream tests.
- The DBSCAN checker recomputed only the top configuration. Removing a middle row or changing its shape weight on task 5 passed. On task 4 the checker abstained on an unsupported metric. Other abstentions involved a plate selection rule and a damaged DOCX document.
- On the 12 correct unmodified or repaired parents, D accepted 10, abstained on two and rejected none. C rejected one and abstained on one. On the four known failures A/B caught two and C/D caught all four. These are regressions.

### The strongest counterexample

The new scheduling tasks yielded one correct result (#4) and one wrong result (#5). All four arms passed both. The first proposed slot on #5 was 15:00–16:00, while the grader required 15:45–16:45. A post-grading diagnostic found a concrete scheduling conflict. The solver and D both divided the span of 96 grid lines into 96 intervals. There are 95 intervals. Measuring adjacent lines independently put a busy block at 14:00 instead of 14:15. A proposed 13:30–14:15 meeting overlapped it by 15 minutes. The same issue was visible on development case #2. The diagnostic did not change the frozen checkers or scores.

The next useful test is to require an independent measurement for each critical constraint, then hold out entire task families and rerun generation in isolated sessions. Repeated agreement with the solver can hide shared mistakes.

## Audit and cost

Each variant ran through three fresh CLI processes. All 103 repeated verdict vectors agreed, with 341 comparisons including 32 originals and controls. A separate four-worker build replay encountered a 13F runner failure and correctly returned unknown. At two workers a fresh rebuild reproduced all 540 individual labels across 135 results. Timing is local, first trial per artifact, cumulative within each arm, including the checker process when applicable. It excludes program execution, model generation and official grading. The 95 variations share 12 parent cases and cannot be treated as 95 independent tasks.

Using `o200k_base` on saved text across five families gives 7,365 prompt and 2,439 source tokens for C, plus 11,240 prompt and 4,078 source tokens for the revision. Actual session usage, challenger authoring, reasoning and dollar costs were unavailable. Repeated checks used no model calls.

The CSV records family, task number, transformation, group, exit, official result, agreement, repetition count, decisions, microseconds and artifact digest. `variant` selects the main comparison. `invalid_base` marks descendants of the failed parent, `clean` covers all 13 parent outputs, `known` the four earlier failures and `dev` the 15 development cases. Recount from the repository root with Python 3.

```python
import csv
from collections import Counter

with open("docs/experiments/shadow-verdicts.csv") as f:
    rows = list(csv.DictReader(f))
assert len(rows) == 135 and sum(int(r["repeats"]) for r in rows) == 341
for arm in "ABCD":
    print(arm, Counter((r["ok"], r[arm]) for r in rows if r["kind"] == "variant"))
```

The SHA-256 digests of the frozen file manifest, mutation script and prediction manifest are `a6006de7aebd3e157ed2d9d86e54b0ecc1743f255ad93c90a625ac9d0030b92d`, `9ddc6ce130fe95fb5e126a66fa788e0bca3a51b6927931264c500b504df0a943` and `9d727cb45d5405bddecc6d384b2ecb369ce4529b4616abb503254f158cf5a406`. The repository includes measurements and an offline CLI demo. It omits upstream inputs, prompts, reference solutions and task-specific checkers.
