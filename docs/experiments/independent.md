# Can an independent measurement catch a shared error?

The new checker flagged the 15-minute collision on SkillLearnBench schedule #5 and accepted a corrected schedule. On 65 new variations the calibrated comparison detected 30 of 36 errors, up from 26. False alarms fell from 13 to 8 among 29 accepted outputs. The remaining false alarms and load-sensitive abstentions make this suitable for [shadow evaluation](../shadow-evaluator.md#add-an-independent-check) only.

## Why the original check passed

The program and its revised checker divided the span of 96 horizontal lines into 96 intervals. With 95 actual intervals, that placed a busy block at 14:15. Both accepted a meeting from 13:30 to 14:15. The alternate checker used the printed hours as local reference marks and sampled colors from the rendered calendar at quarter-hour centers. It measured the start at 14:00, found the overlap in the third reply and returned an explicit failure. Fixing the solver's interval count produced a schedule accepted by the upstream tests and both checkers.

We also generated 20 synthetic calendars with different line spacings, event start times and 95–98 lines. The original program failed on 15. We included one correct control per calendar and deduplicated the five already-correct outputs. The previous checker accepted all 15 wrong answers and rejected 9 of 20 correct answers. Both new results caught all 15 errors and accepted all 20 controls. These labels come from the known appointment times used to construct the calendars. Synthetic results are separate from SkillLearnBench.

## Design

We used [SkillLearnBench at 1015ac8](https://github.com/cxcscmu/SkillLearnBench/tree/1015ac8628f715057cb1e4cf28be56c44d9720d7) and the [previous experiment](shadow.md) at AgentJIT commit `1850118`. All 135 original artifacts matched their archived hashes and upstream labels. Schedule #5 was a known regression. The independent prompt explicitly cautions against confusing sample and interval counts. The calendar stress test varies geometry within that same failure class.

We generated separate Python checkers for five families using the calling coding agent and `build --independent --prompt` / `--stdin`. AgentJIT withheld the earlier code and judgments from the prompt. The authoring session had access to previous work and also wrote the transformations. This evaluates fixed, reviewed programs. Independent model generations and blind task families remain untested.

| Family | What the independent checker measures |
| --- | --- |
| Schedule | Printed hours, raster colors, actual overlap and an earlier feasible alternative |
| 13F | Streaming ledger and counter-based rankings, checking only requested fields |
| DBSCAN | Components of the core-point graph across the full parameter grid, comparing the resulting set |
| Offer letters | Per-paragraph placement and nested table cells through a document parser |
| Earthquakes | Spatial index, nearest boundary segment and qualifying extreme event |

We used tasks 1–3 for development and calibration. Each family had three input groups with both correct outputs and silent errors. Upstream tests labeled 41 examples across those 15 groups (24 accepted, 17 rejected). This included two failed calendar histories, their corrected versions and benign variations. Development examples informed the checkers, including a relative tolerance of 0.0001 for fund totals. The five calibrations qualified for shadow comparison only. No family met the threshold for review.

Before generating the supplemental cases, we froze the prompts, checkers, labeling groups and decision rules. We reused the same raw results and process statuses across all arms. After recording decisions we ran upstream pytest locally with container paths remapped. We kept real process failures separate from output transformations, which model exit-zero errors.

- **D** is the previously revised checker, including exit and structure checks.
- **E** uses the independent checker after the same exit and structural checks.
- **U** rejects if either checker fails. It accepts only dual passes. This comparison is computed from D and E.
- **F** uses the calibrated shadow policy. An abstention by either checker propagates. To override a definite baseline, the alternate must have corrected that direction of disagreement on at least two calibration inputs. A failure without evidence is an abstention.

## Results on new transformations

We added five transformations to each of 13 inputs at indices 4 and above, using the corrected parent for schedule #5. All 13 parents passed upstream grading. The 65 derivatives include changes to timing and recipient order, tolerated formatting, changed document contents, geographic metadata, estimates, report annotations and frontier membership.

| First run | Detected / 36 | Missed | Unknown on wrong | False alarms / 29 | Accepted | Unknown on correct | p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| D · previous | 26 | 7 | 3 | 13 | 14 | 2 | 1,745 |
| E · independent | 36 | 0 | 0 | 8 | 21 | 0 | 5,591 |
| U · reject on either failure | 36 | 0 | 0 | 13 | 14 | 2 | 6,812 |
| F · calibrated | 30 | 0 | 6 | 8 | 19 | 2 | 6,812 |

The independent checker found all 36 errors. Combining checks conservatively cost six explicit detections on DBSCAN. Three were previously unsupported metrics and three were disagreements without enough prior corrections. F caught four schedule mistakes D passed. On correct variations, the number of failures plus abstentions dropped from 15 to 10. Times are local, cumulative per arm and include interpreter startup. The full DBSCAN sweep and 13F scans contribute to tail latency.

**The false-alarm improvement was narrow.** Three extra 13F annotations and two duplicate frontier entries accounted for the five improvements. Both patterns were represented during calibration. For the other 24 correct variations, D and F each rejected eight. The upstream grader tolerated three five-basis-point fund total changes, three edited document headings and two extra spaces after date labels. These remain false alarms by our scoring rule, even where an application might reasonably want stricter checks.

## Replay of the original 95 variations

| First run | Detected / 78 | Missed | Unknown on wrong | False alarms / 17 | Accepted | Unknown on correct |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| D | 67 | 2 | 9 | 5 | 9 | 3 |
| E | 78 | 0 | 0 | 0 | 17 | 0 |
| U | 78 | 0 | 0 | 5 | 9 | 3 |
| F | 67 | 0 | 11 | 0 | 14 | 3 |

The two D misses became abstentions under F. The gate did not improve explicit detection on these older variations. All four known solver failures were again detected. The 95 derivatives share 12 parent cases. They are regression coverage, not independent samples of new tasks.

## Repeatability and limitations

We rebuilt all five profiles in fresh homes via recorded generator messages and recalibrated each one. The independent decisions matched **236/236** times. D and F each changed on 19 records, all 13F cases that became unknown. Runner failures or invalid replies rose from 2 to 21 under different load. On the new 65 variations F still caught 30 errors and produced 8 false alarms, but correct abstentions rose from 2 to 5. On the old 95 variations F detections fell from 67 to 58.

A separate diagnostic reproduced a source of invalid replies. DuckDB emitted progress bars on stdout during long queries. Two zero-exit probes initially produced invalid JSON. Disabling only the progress bar produced a clean pass and a clean failure. A separate sequential pass over all 45 financial records still yielded 20 runner errors or invalid replies from D, with all 45 independent decisions unchanged. A post hoc rerun of the 21 affected cases from the second run with progress disabled agreed with upstream on 12 passes and 9 failures. We retained every original decision. Keep the runner protocol strict and test under realistic load before considering automation.

See the [paired observations](independent-verdicts.csv). The `kind` column separates 15 development cases, 4 earlier failures, 13 parents, 95 original variations, 8 derivatives of the previously failed parent, 1 corrected parent, 65 new variations and 35 synthetic outputs. `ok` is the external label, `repeat_*` records the second run, `*_us` measures first-run microseconds and `output` identifies the artifact. The original freeze manifest has SHA-256 `3c7155caba1e83100152cc68a77a77524f35dd5d63efdff50be49eb1e387d33a`. No benchmark inputs or task-specific programs are installed by AgentJIT.
