# Generating a shadow evaluator

A program can finish successfully and still give the wrong answer. For a [bundled program](program-repair.md), AgentJIT can learn the shape of the result, ask a coding agent for stronger checks, and use one round of counterexamples to revise those checks. It compares those four decisions on the same output. You can also [add an independent check](#add-an-independent-check) and measure its reliability on externally labeled examples. The [SkillLearnBench experiment](experiments/shadow.md) shows why the checks remain advisory.

## Try it offline

From a checkout, use Go 1.24+, Python 3 and Bash.

```bash
go build -o ./aj ./cmd/aj
python3 examples/shadow/demo.py ./aj
```

The [demo](../examples/shadow/demo.py) compiles three successful histories. A faulty program doubles the absolute value of a number. The first checker accepts any even output. The challenger shows that adding two to a valid answer still passes. The revised checker compares the input and result. With input -8 the program produces 16. Only the revised checker flags the error. The second part pairs a checker that shares the sign bug with an inverse check. Three labeled input pairs qualify the latter for a shadow comparison on the held-out input. The demo uses fixed source fixtures and real CLI processes.

## Build from examples

Work in a trusted directory. Select 3–32 distinct case directories from successful runs, each containing the output and optionally a `request.md` describing the task. Keep tests, references, credentials and held-out examples out of these directories. AgentJIT does not archive workspaces or infer which previous answers were correct. A zero exit is weak evidence.

```bash
# Bash. Replace NAME with a compiled skill.
examples=(--example history/1 --example history/2 --example history/3)
aj evaluator build NAME "${examples[@]}" --prompt
```

Use `--output path/to/result.json` when there is no single literal `test -s` after the program invocation, including older bundles without this metadata. Use the same options on each build. Artifact paths must be local and files regular, nonempty and at most 8 MiB. JSON rules keep the top-level type, common keys and any shared value types. CSV requires a consistent header and data rows. DOCX requires two package entries. Other formats get a nonempty-file check.

A prompt contains inferred rules and the optional requests (up to 32 KiB each). Review the content before sending it to a model. Choose one build path.

- Run `aj evaluator build NAME` with the examples alone to save just the rules.
- Have the calling agent read `--prompt` and supply plain Python 3 source via `--stdin`. To revise it once, add `--feedback development.txt` to the prompt and source calls. This loads the initial checker, requires unchanged inferred rules and request texts, and includes the feedback in the new prompt.
- Pass `--generator /absolute/path` for automatic generation. Add `--challenger /absolute/path` for a single revision in the same transaction. The first version and feedback stay in memory until both versions are available. An adapter failure leaves the prior profile intact.

```bash
# The caller already produced first.py and development.txt from development examples.
aj evaluator build NAME "${examples[@]}" --stdin < first.py
aj evaluator build NAME "${examples[@]}" --feedback development.txt --prompt
# After the caller produces revised.py
aj evaluator build NAME "${examples[@]}" --feedback development.txt --stdin < revised.py

# Alternatively, supply trusted build executables. Live generation can incur costs.
aj evaluator build NAME "${examples[@]}" --generator /opt/my-agent/generate \
  --challenger /opt/my-agent/challenge
```

The [example generator](../examples/shadow/codex.sh) uses an authenticated local Codex CLI. A generator reads the prompt on stdin and returns raw source up to 64 KiB on stdout. A challenger gets one JSON object with `version` (1), `examples` (absolute directory paths), `rules`, `source` and `source_sha256`. It should test the first version against development cases in isolation and return up to 32 KiB of UTF-8 feedback. AgentJIT gives the whole build five minutes. It stores source as data without running or validating its semantics. Each successful build replaces the profile for that skill digest. Keep a copy to compare builds.

## Add an independent check

The paired [follow-up experiment](experiments/independent.md) found a scheduling error shared by a program and its revised checker. The second checker read printed clock labels and rendered pixels. Those inputs exposed a 15-minute overlap.

Build the ordinary profile first. Reuse its examples and output option. The independent prompt contains only the task descriptions, inferred structure and separate instructions. It deliberately omits previous source, judgments, solutions and development feedback. Use a fresh agent with tools restricted to the approved material. The CLI controls what it sends, not what the external process can otherwise access. It rejects exact copies of a previous checker or a program source file after trimming whitespace. Review the method since different source can still implement the same mistake.

```bash
aj evaluator build NAME "${examples[@]}" --independent --prompt
# After writing and reviewing a checker that uses a different measurement
aj evaluator build NAME "${examples[@]}" --independent --stdin < alternate.py
# Or have a trusted generator author it in one step
aj evaluator build NAME "${examples[@]}" --independent --generator /opt/my-agent/generate
```

Use the usual runner protocol. For an independent failure, include a nonempty `reason` with concrete evidence or the verdict becomes `unknown`. Keep progress bars and logs off stdout. Only one verdict object belongs there. Allowlist reviewed source separately. The independent checker runs even when the previous checker fails, provided structural checks passed. The ordinary four decisions stay visible.

## Calibrate from externally graded cases

Calibration measures the checker on paired correct and incorrect results. A trusted human, test suite or separate oracle provides the labels. Do not equate program exit with correctness. Use silent errors that pass structural checks. Include counterexamples where the ordinary checker missed a fault, and valid variations it rejected. Keep the final evaluation set separate.

In `cases.json` specify the relative input files that identify a task, and the correct and incorrect directories for each input. Directory paths below are relative to the manifest. Each directory contains its own inputs and output. Choose input files that distinguish logically different cases.

```json
{
  "inputs": ["input.json"],
  "groups": [
    {"valid": ["a/good"], "invalid": ["a/bad"]},
    {"valid": ["b/good", "b/equivalent"], "invalid": ["b/bad"]},
    {"valid": ["c/good"], "invalid": ["c/bad"]}
  ]
}
```

```bash
aj evaluator calibrate NAME cases.json
aj evaluator check NAME --exit-code 0
```

Each group needs both classes. The CLI verifies matching input bytes within a group, rejects repeated groups and duplicate or escaping case directories, and reruns the checks. It does not infer semantic independence from file hashes. Keep paths and data free of label hints. The limits are 16 identifying files of up to 8 MiB each, 512 directories, a 1 MiB manifest and ten minutes per calibration.

A profile with an alternate checker adds `independent`, `quality` and `calibrated` to each report. The following policy is experimental.

- `unrated` means there is no matching profile and runner calibration. `insufficient` means fewer than three paired input groups. A miss, false alarm or abstention by the independent checker on calibration yields `rejected` once three groups are available.
- Three or more clean groups enable a `shadow` comparison. When both checks give definite verdicts, a disagreement can favor the alternate only if it corrected the same direction of error in at least two distinct groups. A missed error and a false alarm count in separate directions. The baseline uses the revised checker if present, otherwise the initial one. An abstention by either or an unsupported disagreement yields `unknown`. Preceding process or structural failures still propagate.
- `reviewable` requires at least 59 clean groups. With zero failures on `n` independent, representative groups, the one-sided 95% upper bound on the group error probability is `1 − 0.05^(1/n)`. It first falls below 5% at 59. This bound does not apply to correlated or cherry-picked groups, or data used to tune the checker. The signal never authorizes deployment.

An explicit calibration writes aggregate counts and hashes to `quality-<profile-digest>.json` beside the profile. Rebuilding with different rules or code or changing the runner executable invalidates the match. Changes to dependencies, data or labels need fresh calibration. A failed command leaves previous files intact. Inspect the returned status even if the command exits successfully. No calibration or verdict takes over a repair decision.

## Check a result

```bash
# In the result directory, supply the original process exit status.
aj evaluator check NAME --exit-code 0
# A normal run observes the new output when a matching profile exists.
aj run NAME
```

`check` prints a JSON comparison. Each arm reports `pass`, `fail` or `unknown`, a diagnostic and cumulative time in microseconds. A uses the exit status. B adds structural rules. When B passes, C and D independently run the initial and revised checkers. D never needs C to pass. When B fails or abstains both inherit that result. Missing checkers, absent runners, runner errors, timeouts and malformed replies yield `unknown` on structurally valid cases.

Only an explicit `AJ_SHADOW_RUNNER` absolute executable can run a checker. It receives JSON containing `version` (1), `directory`, `output`, `source` and `source_sha256`. Return a single JSON object such as `{"verdict":"fail","reason":"unexpected total"}` and exit zero. The optional reason is limited to 512 bytes. Keep each checker deterministic and read-only. Running up to three checkers adds synchronous latency, with a 30-second timeout per invocation plus process cleanup.

**Trust boundary.** All adapters run as the caller and inherit the caller's environment. Keep them outside untrusted projects. Provide a sandbox with staged read-only inputs, no network or credentials, and resource limits for untrusted code. For local, trusted inputs only, [reviewed.py](../examples/shadow/reviewed.py) accepts a space-separated list of SHA-256 digests in `AJ_REVIEWED_SHA256`. Set `AJ_SHADOW_RUNNER` to its absolute path. Review the exact trimmed UTF-8 source in `profile.json` before approving each digest. Python isolated mode alone allows filesystem access.

Profiles live in `$AJ_HOME/evaluators/NAME/<skill-digest>/profile.json` (default home `~/.aj`). A changed bundle needs a new build. `aj run` appends labels, timings and identifiers to `shadow.jsonl` there on a best-effort basis, omitting adapter diagnostics. Protect the entire directory since generated source may contain sensitive text. The program and any trusted `AJ_REPLAY` adapter retain control of the caller's result and repair receipt. A shadow verdict cannot install a skill, create a repair ticket or veto a successful run. Generation is explicit and never runs on the execution path.
