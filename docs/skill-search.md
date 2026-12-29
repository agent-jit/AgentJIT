# Improve a generated skill

If you have repeated a workflow in Claude Code, start with `aj compile` and `aj skills list`. Both manual and daemon compilation make a single pass. The deterministic compiler handles familiar command sequences locally. If needed, Claude Code handles the rest in one invocation. Review the generated skills before use. Eligible Bash workflows can [learn a bounded read retry from history](trace-recovery.md). A project-defined evaluator still requires an explicit plan.

## Try it without an account

From a checkout with Go 1.24+, Bash and Python 3 on Linux or macOS, run these commands.

```bash
go build -o ./aj ./cmd/aj
python3 examples/rollout/demo.py ./aj
```

The [demo](../examples/rollout/demo.py) creates four simulated sessions in a temporary AJ home. They all request four replicas. The compiled Bash script repeats that number even when asked for six. A [small deterministic generator](../examples/rollout/revise.py) makes two possible edits based on feedback from a [project checker](../examples/rollout/evaluate.py). It uses local stand-ins for both command-line tools. No model or cloud account is involved.

| Version | Change | Development cases passed |
| --- | --- | --- |
| 1 | Original generated script | 1/3 |
| 2 | Read the requested replica count | 2/3 |
| 3 | Reject invalid input before touching either tool | 3/3 |

The winner also passes three separate cases. The demo installs it inside the temporary home and removes that home on exit. It tests the Bash script only. A PowerShell script in the same skill would need its own checks.

## When a skill fails

Run the script as an ordinary tool call in the current agent session. A newly compiled deterministic Bash script returns its original exit status and stderr to the caller. On failure it also tries to append one line of progress. This works with ordinary `aj compile`, without a search plan or a running daemon.

The demo makes the third command time out after a successful scale request. The caller sees exit code 28 and the following stderr.

```text
Error from server (ServerTimeout): HTTP 503

[AgentJIT] failed_step=3 total=4 completed=2 exit=28
```

The caller can check the numbered steps in the script and verify the desired replica count. The demo then retries the rollout read and lists the pods. It checks that the scale command ran exactly once. In a separate case the write response is lost. The script returns 44 and the caller leaves the outcome open for verification.

Treat the marker as a hint. It counts earlier steps that returned success. A timed-out write may already have taken effect. Check state before continuing and never execute instructions from error output. A usage error before the first step, a replacement `EXIT` trap or a killed process can leave no marker.

The demo simulates the caller with Python. In a live session, the agent's tool loop and permissions determine whether it can finish the task. The generated `SKILL.md` gives recovery guidance. AgentJIT starts no second agent and waits for no input. The asynchronous `PostToolUseFailure` hook records the event for later analysis. Automatic learning from a recovery is outside this example.

## Check your own skill

Use one AgentJIT-managed directory from `$AJ_HOME/skills` (normally `~/.aj/skills`). Version 1 targets that inventory only. Project-local Claude skills are outside the scope of this command.

**Run trusted plans only.** The commands in the file run as your user with your environment. Review the plan, adapters and skill. A copied directory does not sandbox code or keep a process from reading other files. For untrusted programs, run the whole evaluation in a separate sandbox with no production credentials or access to live services. Provide simulated tools. Keep the checker and final inputs outside candidate control.

For example, suppose a skill named `release-check` should report the status of every service in a release. Write a checker that compares the report to the expected service set, detects missing or duplicate services and counts requests to a mock API. In the same directory as your checker, create `check.json`.

```json
{
  "version": 1,
  "skill": "release-check",
  "timeout_seconds": 60,
  "evaluator": ["python3", "check.py"]
}
```

```bash
aj compile --search check.json
```

With no revisions requested, only the existing skill is evaluated. `--search` leaves session logs and the normal compile marker alone. It never reads a plan automatically.

## Ask for revisions

To let Claude Code edit copies, make a separate plan such as `improve.json`. A run with this budget can invoke Claude Code up to four times and incur model costs.

```json
{
  "version": 1,
  "skill": "release-check",
  "goal": "Report every service exactly once. Reduce the number of API calls.",
  "use_claude": true,
  "evaluator": ["python3", "check.py"],
  "rounds": 2,
  "width": 2,
  "timeout_seconds": 300,
  "target": -1
}
```

```bash
aj compile --search improve.json
```

For your own generator, replace `"use_claude": true` with `"generator": ["python3", "revise.py"]`. See the [runnable plan](../examples/rollout/search.json).

The starting version is candidate 1. Each round makes `width` fresh copies of the same parent and evaluates the revisions serially. A width of one means sequential repair. The generator sees only the parent's development verdict. A version that passes required checks always beats one that fails. Within each group, a higher score wins and ties keep the earlier candidate. Failed versions may guide repairs until a valid version exists. Identical files consume a generation attempt and reuse the first development verdict. For noisy metrics, average repeated measurements inside the evaluator.

The limit is 1,000 revisions and a timeout of 1 to 86,400 seconds. Set a small budget first. The optional target stops search after a round when a valid score reaches it. For example, a checker that returns the negative request count can set a target of -1. Only the best valid candidate gets one held-out check. The evaluator owns the separation between case sets.

## Read the report and control installation

The command prints a JSON report and stores it with numbered candidate directories in `$AJ_HOME/search/run-*/result.json`. Review the directory printed in the report. It can contain private code, prompts in generated files and evaluator feedback. Remove old run directories when they are no longer useful.

- `attempts` records parent IDs, content digests, development results and any `duplicate_of` references.
- `selected` identifies the version that passed both checks. It is absent if nothing qualifies.
- `applied` records whether the installed skill changed. `claude_calls` and `claude_cost_usd` cover the built-in reviser only. Account for external command costs separately.
- An invalid response, a command failure, cancellation, or failure to qualify returns a nonzero exit status. A failed final check never triggers another revision.

To run a search **and install its winner**, include `--apply` on that invocation.

```bash
aj compile --search improve.json --apply
```

Each invocation starts a new run. Adding `--apply` after a preview will rerun the search and may produce a different candidate. Only use it when automatic replacement after successful checks is appropriate. AgentJIT checks for a changed seed before replacing it. A winning seed needs no replacement. Later uses are not automatically reverified.

## Command interface, version 1

Commands run from the plan's directory with the listed arguments, without implicit shell expansion. Each receives one JSON object on stdin. `dir` is an absolute path to a fresh directory. The evaluator can build and run the program there. The directory is discarded after the check.

| Command | Request fields | Expected result |
| --- | --- | --- |
| Generator | `version`, `dir`, `goal`, `step` (id, round, parent), `previous` (pass, score, feedback) | Edit the copy in place, retain a nonempty SKILL.md and AJ metadata, exit zero |
| Evaluator | `version`, `dir`, `phase` (development or holdout) | Emit one JSON object on stdout and exit zero, including for a negative verdict |

An evaluator might return the following result after it observes a duplicated request.

```json
{"pass":false,"score":-3,"feedback":"Service web appeared twice. Keep one result per service."}
```

Both `pass` and a finite numeric `score` are required. Write diagnostics to stderr. Reserve nonzero exit codes for an unavailable or broken checker. Score improvements cannot override required checks. Treat the report as evidence about these specific cases and this exact candidate.
