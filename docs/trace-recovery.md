# Learning a read retry from a coding agent

A rollout can fail after a deployment has already scaled. Retrying the whole script can repeat the write. For a narrow class of generated Bash skills, AgentJIT can learn to repeat just the failed read once. The first failure goes back to the agent that invoked the script.

## Try the loop

Use the normal `aj init --local` and `aj compile` workflow. Keep `aj` on `PATH`. Compilation is manual by default. There is no evaluator file, retry configuration, search plan, second agent or follow-up compile. Review the generated script and its `metadata.json` before running it.

1. **Observe successful runs.** At least three distinct sessions must corroborate the same literal Bash sequence in one working directory. The deterministic compiler checks the actual calls for gaps and failures. It records command order and stable short outputs as hashes under `recovery` in the skill metadata. Older logs without complete result evidence may need fresh examples.
2. **Return the first error.** Run the managed script by absolute path, optionally with `bash`. On a qualifying read failure the caller receives the original nonzero status and error, an opaque receipt, and the existing progress marker. A marker only means the earlier calls returned success. A write may have taken effect even if its response was lost.
3. **Let the current agent finish.** Check the situation. If safe, resume with the failed read and perform the remaining reads in order. The ordinary Bash failure, tool result and session end hooks supply the evidence. If a different fix or an extra investigation is necessary, do it. An incomplete or different trace will leave the previous behavior in place.
4. **Evaluate the correction.** At session end the [search engine](../internal/search/search.go) compares stopping with completing the recorded suffix. The candidate must match every expected command in order. The final check compares the stable outputs reserved from selection. Both checks use the same historical sessions. They do not establish generalization to unseen tasks. Evaluation runs on data and never executes a command from the log.
5. **Reuse once.** On the same failure in a later invocation, the script may repeat the failed read once, then finish the remaining reads. It checks each available stable output along the way. If the retry or a later read fails, or a stable result changes, it stops and suspends the policy. A result mismatch exits with code 65. A clean run takes the original sequence.

A recovery changes a local policy in `$AJ_HOME/recovery` (normally `~/.aj/recovery`). It does not replace the installed script. Deleting the corresponding policy file forgets the recovery. The receipt key identifies the filename. Treat local hooks, tool binaries and AgentJIT storage as trusted inputs. The policy contains hashes and metadata. Normal session logs may still contain sensitive tool data.

## What qualifies

- Only deterministic, managed Bash scripts with literal steps qualify. The [read allowlist](../internal/recovery/contract.go) covers specific forms of `kubectl rollout status`, `kubectl get`, `gh run list` and `gh run view`. Every step from the failure onward must be a recognized read. No writes, shell expressions, parameterized steps or generated repair commands are retried.
- The retried step needs a nonempty, stable stdout fingerprint across training runs. Results over 4 KiB and variable results provide no output assertion. The script buffers the guarded reads in a temporary directory. Partial stdout on failure, permission errors and unfamiliar diagnostics prevent recovery.
- The key binds the exact stderr and exit status, step, script, project path, read executable path and contents, expected output hashes and the values of `HOME`, `KUBECONFIG` and `GH_HOST`. This does not detect changes to remote services or to credentials inside a file at the same path. Identical output can hide a wrong target. Verify the actual task independently.
- A pending receipt expires in one hour. A later matching failure replaces it. The receipt and the complete successful suffix must appear consecutively in a single session log before `SessionEnd`. The caller may inspect the companion script with `Read` first. Missing, split, truncated or out-of-order hook events can prevent learning. Both enabled and suspended policies expire after seven days.
- `aj stats --json` reports eligible failure receipts, learned policies, completed recovery trace matches and suspensions separately from skill invocation success. A trace match is evidence about commands and outputs. It cannot establish remote task success.

## Reproduce the offline comparison

Use Go 1.24 or newer and Bash on Linux or macOS. Run from the checkout.

```bash
go test -v -count=5 ./internal/bench -run '^Test(AKSOps|GHRun|Scale)Recovery$'
```

The [tests](../internal/bench/recovery_test.go) create a fresh home, run `aj init --local`, submit four successful sessions through `aj ingest`, then run `aj compile` once. A test caller forwards real process results as hook JSON and performs the first correction. The command-line tools are local doubles. A call to Claude fails the test. No model, GitHub account or live cluster is needed.

Each repetition runs five faults without correction, one successful caller repair and five fresh processes with the same injected fault. The caller checks the exact operation log and simulated result independently of the learned checks.

| Workflow | Injected fault | Automatic completions before repair | After repair | Independent check |
| --- | --- | ---: | ---: | --- |
| AKS runbook | Rollout read returns 503 | 0/5 | 5/5 | One scale, four replicas ready, pods read |
| GitHub CLI | Failed job log returns 429 | 0/5 | 5/5 | Expected log retrieved, list called once |
| Namespaced scale | Rollout read returns 503 | 0/5 | 5/5 | Start at one, scale once, two replicas ready |

The AKS controls reject incomplete or duplicate reads, a repeated write and wrong output with exit zero. Other cases exercise lost write acknowledgements, changed tools and scripts, a different error or step, a missing helper, persistent errors and wrong results later in the suffix. The normal `aksops` benchmark also checks the exact four calls in order.

These are repeated deterministic faults with a fresh learning phase per workflow. They measure reuse after a correction. They do not measure a live agent's ability to find the correction, savings over a hand-coded retry, or transfer of one learned policy to a new task.

## Next benchmark sets

| Suite | Proposed comparison |
| --- | --- |
| [K8s AI Bench](https://github.com/gke-labs/k8s-ai-bench) | Start with [scale-deployment](https://github.com/gke-labs/k8s-ai-bench/tree/main/tasks/scale-deployment), [scale-down-deployment](https://github.com/gke-labs/k8s-ai-bench/tree/main/tasks/scale-down-deployment) and [fix-crashloop](https://github.com/gke-labs/k8s-ai-bench/tree/main/tasks/fix-crashloop). Run the upstream verifiers in isolated clusters and count writes separately. The local scale test only borrows the one-to-two replica objective. |
| [SkillLearnBench](https://cxcscmu.github.io/SkillLearnBench/) | Learn from early instances and freeze the policy before scoring new instances in the same task family. Measure result quality and the number of interventions. |
| [Terminal-Bench 2.0 through Harbor](https://github.com/harbor-framework/docs/blob/main/examples/terminal-bench.mdx) | Check broader terminal workflows and measure how often the compiler abstains. |
| [SREGym](https://github.com/SREGym/SREGym) | Add persistent and concurrent faults where premature recovery would be unsafe. |

No external suite was run for this comparison. For the next experiment, compare stop-on-error, a fixed one-read retry and learned recovery under the same retry budget. Charge the first correction to learning cost. Report independent task success, duplicate writes, false recoveries, handoffs, time and model calls separately.
