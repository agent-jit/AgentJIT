# Generating a shadow evaluator

A program can finish successfully and still give the wrong answer. For a [bundled program](program-repair.md), AgentJIT can learn the shape of the result, ask a coding agent for stronger checks, and use one round of counterexamples to revise those checks. It compares all four decisions on the same output. The [SkillLearnBench experiment](experiments/shadow.md) shows why the checks remain advisory.

## Try it offline

From a checkout, use Go 1.24+, Python 3 and Bash.

```bash
go build -o ./aj ./cmd/aj
python3 examples/shadow/demo.py ./aj
```

The [demo](../examples/shadow/demo.py) compiles three successful histories. A faulty program doubles the absolute value of a number. The first checker accepts any even output. The challenger shows that adding two to a valid answer still passes. The revised checker compares the input and result. With input -8 the program produces 16. Only the revised checker flags the error. This uses two fixed generator responses, real CLI processes and a real development mutation.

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

## Check a result

```bash
# In the result directory, supply the original process exit status.
aj evaluator check NAME --exit-code 0
# A normal run observes the new output when a matching profile exists.
aj run NAME
```

`check` prints a JSON comparison. Each arm reports `pass`, `fail` or `unknown`, a diagnostic and cumulative time in microseconds. A uses the exit status. B adds structural rules. When B passes, C and D independently run the initial and revised checkers. D never needs C to pass. When B fails or abstains both inherit that result. Missing checkers, absent runners, runner errors, timeouts and malformed replies yield `unknown` on structurally valid cases.

Only an explicit `AJ_SHADOW_RUNNER` absolute executable can run a checker. It receives JSON containing `version` (1), `directory`, `output`, `source` and `source_sha256`. Return a single JSON object such as `{"verdict":"fail","reason":"unexpected total"}` and exit zero. The optional reason is limited to 512 bytes. Keep each checker deterministic and read-only. Running both adds synchronous latency, with a 30-second timeout per invocation plus process cleanup.

**Trust boundary.** All adapters run as the caller and inherit the caller's environment. Keep them outside untrusted projects. Provide a sandbox with staged read-only inputs, no network or credentials, and resource limits for untrusted code. For local, trusted inputs only, [reviewed.py](../examples/shadow/reviewed.py) accepts a space-separated list of SHA-256 digests in `AJ_REVIEWED_SHA256`. Set `AJ_SHADOW_RUNNER` to its absolute path. Review the exact trimmed UTF-8 source in `profile.json` before approving each digest. Python isolated mode alone allows filesystem access.

Profiles live in `$AJ_HOME/evaluators/NAME/<skill-digest>/profile.json` (default home `~/.aj`). A changed bundle needs a new build. `aj run` appends labels, timings and identifiers to `shadow.jsonl` there on a best-effort basis, omitting adapter diagnostics. Protect the entire directory since generated source may contain sensitive text. The program and any trusted `AJ_REPLAY` adapter retain control of the caller's result and repair receipt. A shadow verdict cannot install a skill, create a repair ticket or veto a successful run. Generation is explicit and never runs on the execution path.
