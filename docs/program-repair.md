# Learning a program repair from the calling agent

A skill can now carry a small program. After a failed run, the current agent can fix the program in the project and try it once. A trusted harness can enable automatic verification at session end. AgentJIT installs the revision only when the original failure reproduces, the revision fixes it, and the revision also passes the supplied regression cases.

## Try it locally

Run from a checkout with Go 1.24+, Python 3 and Bash.

```bash
go build -o ./aj ./cmd/aj
python3 examples/program-repair/demo.py ./aj
```

The [demo](../examples/program-repair/demo.py) sends synthetic hooks to the real CLI. Three histories build a two-file Python program that always returns the old answer. The process succeeds even when its answer is wrong. The first edit gets the new answer right but breaks the old one. The second edit passes both. The demo then copies just the installed skill to fresh homes and runs both inputs without the checker.

## What compilation captures

Ordinary `aj compile` uses recorded tool inputs. No replay adapter is required for packaging. Review the source and generated wrappers before the first run.

- The supported trace contains source writes, one fixed `python`, `python3`, `node` or `bash` invocation with a relative filename, and optionally literal `ls -1` or `test -e/-f/-s` checks. All contributing sessions must agree on the command sequence and final source bytes.
- Full `Write` events and quoted `cat > file.py <<'END'` blocks establish file contents. An `Edit` needs a known base and an unambiguous match or `replace_all`. This path accepts up to 64 relative source files totaling 1 MiB, with extensions `.py`, `.js`, `.mjs`, `.cjs` and `.sh`. It never fetches missing source from the working tree.
- `program.json` records the entry command and SHA-256 of each source in `program/`. After repair it also records the parent skill digest. The Bash wrapper resolves the source relative to the wrapper and preserves the caller's working directory for data. The environment must still supply runtimes, packages and inputs. Scripts that depend on source files residing in the working directory may need adaptation.
- Missing or inconsistent source in a recognized program trace prevents deterministic export. Unverified batch generation leaves an installed bundle alone. Ordinary shell skills retain their existing invocation path.

## Enable checked repairs

A trusted caller can export `AJ_REPLAY` with the absolute path to its own executable before `aj init` and keep it set for `aj run NAME` and `aj ingest`. Run `aj init --local` again in that environment to switch an existing installation to synchronous hooks. A custom harness can deliver the hooks in order itself. The adapter path is never read from a trace or written to the project's hook settings. Without this variable `aj run NAME` runs the bundled Bash wrapper and reports process success or failure only.

Use reviewed programs and an adapter under the caller's control. The adapter runs with the caller's permissions and owns execution isolation, input staging, credentials and grading. Temporary directories separate files only. Run untrusted candidates inside an external sandbox. Avoid production side effects and provide no live credentials. A passing check covers only what the adapter actually tested.

### Exchange with the adapter

Each call receives a single JSON object on stdin. Return one JSON object on stdout. Send diagnostics for the calling agent to stderr. The executable must exit zero for a valid verdict, including a negative one. Errors, invalid replies and timeouts stop learning. See the [example checker](../examples/program-repair/check.py).

1. After the wrapper exits, `check` inspects the actual project output. A nonzero wrapper exit or a negative verdict returns a failed tool call with a repair marker. Supply a stable case ID and 1–64 distinct, independent regression IDs on failure to enable learning.

```json
{"version":1,"op":"check","skill":"example","workdir":"/project","exit":0}
```

```json
{"pass":false,"case":"new","regressions":["old"]}
```

2. The harness reports `PostToolUseFailure` for the exact Bash command `aj run NAME`, including its stderr in `error`. The current agent may read files, write or edit copies of existing sources in the project, then successfully run the exact original command, such as `python3 work.py`. Send `PostToolUse` for each successful step and `SessionEnd`. Keep these events in one session, working directory and UTC log partition. A receipt expires after one hour. Additional mutations, multiple attempts or an incomplete trace leave the installed bundle in place.

3. At session end the [search engine](../internal/search/search.go) compares the installed version with one revision. The adapter receives a disposable skill directory and a new, empty working directory per replay. Restore the indicated input, run `dir/scripts/<skill>.sh` in `workdir`, and grade the result independently. Echo the requested case ID exactly. No commands from the event log are replayed by the learner.

```json
{"version":1,"op":"replay","skill":"example","dir":"/tmp/run/skill","workdir":"/tmp/run/work","case":"new"}
```

```json
{"pass":true,"case":"new"}
```

The check budget is two minutes and the session-end budget is five minutes. Allow enough time in the host harness. The adapter executable is hashed and the active version is checked again at installation. The receipt, trial copies and completed search report live under `$AJ_HOME/repairs/` (default `~/.aj/repairs/`). These may contain source and case identifiers. Keep the directory private and remove old trials when no longer needed.

## SkillLearnBench regression experiment

We used four families from [SkillLearnBench at 1015ac8](https://github.com/cxcscmu/SkillLearnBench/tree/1015ac8628f715057cb1e4cf28be56c44d9720d7). Three successful histories per family contained `ls -1`, a `Write` of `work.py`, `python3 work.py` and `test -s`. The bundled programs passed all 12 historical inputs and 7 of the 11 other inputs before repair. Two wrong JSON answers would have been missed by exit status alone.

| Failure | Original exit | One change to the solver | Prior cases checked | Fresh runs with checker | Fresh runs without checker |
| --- | ---: | --- | ---: | ---: | ---: |
| Earthquake #4 | 0 | Parse a pair of plates | 3 | 1/1 | 3/3 |
| Earthquake #5 | 1 | Select the busiest plate and largest magnitude | 4 | 1/1 | 3/3 |
| Earthquake #6 | 0 | Maximize distance to the nearest boundary | 5 | 1/1 | 3/3 |
| Financial analysis #4 | 1 | Recognize singular fund manager wording | 5 | 1/1 | 3/3 |

Earthquake repairs accumulated in order. Each new gate included the preceding fixes. Financial analysis used cases 1–3 and 5–6. A deliberately narrow fix passed all eight checks on earthquake #4, failed #1 and stayed out of the installed skill. With the final versions, all 23 previously seen instances passed, including the untouched offer-letter and DBSCAN tasks.

Each fresh run started a new process with a new home, a new work directory, the installed skill and the task inputs. The four with the checker enabled emitted zero additional repair markers. The other twelve ran without a replay adapter and were scored afterward. We reused the local Python environment and upstream pytest tests, remapping the two container mount prefixes. We replayed previously developed coding-agent corrections via synthetic hooks. The tests exercise capture, selection and reuse. They do not measure autonomous model repair rates or generalization to unseen tasks. This is a local regression experiment, outside the official model leaderboard.
