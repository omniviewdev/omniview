# BEFORE numbers: kit DataTable (S), existing bench/table harness, before the column work

Git HEAD `9b0c1155b9b85485006bbf816c1422ecdfbf10d5` (origin/main), tree clean when both pages were built (`identity.json`: `dirty: false`, kit dist sha-256 `133bda8f…8c92`, 1,908,260 bytes). Both pages were built once, frozen (`bench/table/.cache/dist-base-normal` timing/fit/B1, `dist-base-profiling` counts), and used for every run below, so later kit changes cannot leak in. No source file was edited.

Machine: Apple M5 Max, 18 cores, macOS 27, Node v26.12.0, Playwright 1.64.1, Chromium 156.0.8078.4, WebKit 27.2, headless, software rendering, DPR 1, shared with other agent sessions (never quiet; the rule of row N8 asks for a load below 2).

## Corpus

`bench/table/corpus/corpus.sh` (defaults): kind `kindest/node:v1.35.0`, cluster `ui1a3-table`, fixture + `scale-probe` 1,000 then 5,000 Pending Pods; 25, 1,025 and 5,025 Pods exported 14:00-14:05 on 2026-12-13. The cluster was deleted afterwards. Files copied to `/tmp/ui1a3-table/` (`.ready` touched); `prepare.mjs` read the identical originals under `$TMPDIR/ui1a3-table` (its first choice). Sources, sha-256:

| file | sha-256 |
|---|---|
| pods-fixture.json | `940eacd5…a2561bf` |
| pods-1025.json | `b52fd698…cfb3c4e2` |
| pods-5025.json | `4eb79322…a98a46f9` |

Same shape as the 2026-11-16 corpus (5,000 Pending copies of one shape: diagnostic, not identity). `node --test bench/table/corpus/`: all pass except `kubectl oracle, corpus pods-1025` ("no instant makes every Age label equal"): its JSON and text exports are 54 s apart while the Pods are being created, so Ages drift; the README names this class of failure. The 25 and 5,025 oracles pass. Rows used by the bench are unaffected.

## Commands (all with `TABLE_CORPUS_DIR=/tmp/ui1a3-table`, `N=bench/table/.cache/dist-base-normal`, `P=bench/table/.cache/dist-base-profiling`)

```sh
node bench/table/counts.mjs --engine <webkit|chromium> --layouts s --dist $P --no-build --tag base-counts-<e>
node bench/table/fit.mjs    --engine <e> --layouts s --dist $N --no-build --tag base-fit-<e>
node bench/table/w3.mjs     --engine <e> --only b1 --pages 5 --configs s --dist $N --no-build --tag base-w3-<e>
node bench/table/run.mjs    --engine <e> --workload <w0|w1> --configs s,c --rounds 5  --cells real --max-load 30 --dist $N --no-build --tag base-<e>-<w>     # set 1
node bench/table/run.mjs    --engine chromium --workload w1 --cpu 4 --configs s,c --rounds 5 --cells real --max-load 30 --dist $N --no-build --tag base-chromium-w1-4x
# set 2, the same with --rounds 15 and tag prefix base15 (the 5-round runs took 2 to 4 min each, so 15 rounds was affordable: the headline set)
# counts, fit and w3 once more after set 2 (tags base2-*)
node bench/table/analyze.mjs base15 --json /tmp/base15-analysis.json     # and: analyze.mjs base
```

`--configs s,c` only (S the kit's DataTable, C the plain-div windowed control; A and R no longer exist in the harness). `--cells real` for every timing run. Scroll: wheel at 1,200 px/s, 60 events/s, 3 s warm-up + 5 s window; W1 adds the seeded sparse updates (5 events/s x 2 rows). Raw trials: `bench/table/results/<tag>/trial-rNN-{s,c}.json` and `meta.json` (gitignored). Run logs with `uptime` before and after every step: `base-columns/run.log`, `run15.log`, `repeat.log`.

## Load per run (1-minute load average, 18 cores)

| step | set | start | end | max in-trial (S/C, before or after any trial) |
|---|---|---|---|---|
| counts webkit | 1 | 14.06 | 17.05 | |
| fit webkit | 1 | 17.05 | 13.88 | |
| w3 b1 webkit | 1 | 13.88 | 11.85 | 11.85-13.09 |
| counts chromium | 1 | 11.85 | 9.63 | |
| fit chromium | 1 | 9.63 | 10.11 | |
| w3 b1 chromium | 1 | 10.11 | 9.80 | 9.80-9.95 |
| webkit w0 | 1 | 9.80 | 7.69 | 10.77 |
| webkit w1 | 1 | 7.69 | 9.74 | 9.74 |
| chromium w0 | 1 | 9.74 | 21.31 | 21.31 (spike: another process) |
| chromium w1 | 1 | 21.31 | 11.13 | **27.55** (S), 27.32 (C); 1 C trial repeated |
| chromium w1 4x | 1 | 11.13 | 10.48 | 13.54 |
| chromium w1 | 2 (15 rounds) | 9.43 | 8.18 | 11.12 |
| webkit w1 | 2 | 8.18 | 8.70 | 13.19 |
| chromium w0 | 2 | 8.70 | 5.01 | 12.27 |
| webkit w0 | 2 | 5.01 | 7.19 | 8.10 |
| chromium w1 4x | 2 | 7.19 | 4.97 | 9.79 |
| counts + fit + w3 repeat | 2 | 5.30 | 5.32 | w3 b1: 5.3-7.4 |

Set 1 (5 rounds) ran on a busier machine (Chromium W0/W1 above load 16 and 27). **Use set 2 (15 rounds, load at most 13.2, mostly 5-12) as the baseline.** Set 1 agrees within noise except where noted. `--max-load 30` kept every trial (nothing waited, 1 trial repeated).

## Timing: set 2, 15 rounds, S vs C, 5,025 real Pod rows, real cells, 40 mounted rows

Median over trials [min-max]. Times in ms. "work" = frame work (callback start to the next message-channel macrotask). Layout/style/script/task are Chromium CDP `Performance.getMetrics` deltas over the 5 s window. Idle cadence p95 (page before scroll): Chromium 16.7, WebKit 17.5 to 18.2. Holes (missing frames): 0 in every cell.

### chromium

| cell | cfg | rAF p50 | rAF p95 | rAF p99 | frames >20 ms | work p95 | work mean | layout ms | style ms | script ms | task ms | load max |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| W0 1x | S | 16.7 | 16.7 | 16.7 | 0 [0-0] | 1.10 [1.01-1.84] | 0.29 [0.26-0.39] | 17.7 [15.6-24.4] | 8.7 [8.0-11.6] | 70.9 [63.4-92.6] | 224.8 [202-294] | 12.27 |
| W0 1x | C | 16.7 | 16.7 | 16.7 | 0 [0-0] | 0.39 [0.36-0.59] | 0.15 [0.13-0.18] | 5.8 [5.2-7.4] | 2.1 [1.9-2.4] | 41.4 [37-49.5] | 127.6 [114-154] | 12.27 |
| W1 1x | S | 16.7 | 16.7 | 16.7 | 0 [0-0] | 1.05 [0.95-1.13] | 0.27 [0.25-0.28] | 15.9 [14.2-17.3] | 8.1 [7.5-8.4] | 103.8 [100.8-109.8] | 254.0 [242-270] | 11.12 |
| W1 1x | C | 16.7 | 16.7 | 16.7 | 0 [0-0] | 0.37 [0.36-0.39] | 0.14 [0.13-0.15] | 5.4 [5.2-5.7] | 2.0 [2.0-2.2] | 42.0 [39.9-44.5] | 122.7 [117-130] | 11.12 |
| W1 4x CPU | S | 16.7 | 16.7 | 16.7 | 0 [0-0] | 4.47 [4.34-4.92] | 1.08 [1.02-1.16] | 65.6 [60.3-75.2] | 34.6 [28.6-38.4] | 408.5 [393-449] | 923.8 [909-1015] | 9.23 |
| W1 4x CPU | C | 16.7 | 16.7 | 16.7 | 0 [0-0] | 1.70 [1.63-1.88] | 0.55 [0.51-0.61] | 20.9 [17.4-26.6] | 8.4 [5.7-11.4] | 142.6 [134.6-157.5] | 397.4 [385-432] | 9.79 |

rAF p50/p95/p99 have range [16.7-16.7] in every Chromium cell (n = 15). S sits on the engine's cadence; the rAF measure cannot separate S from C here (as in 2026-11-16). The signal is the frame-work and the CDP durations: S costs about 2x C's task time in 1x and 2.3x at 4x CPU.

### webkit (no CDP durations, no CPU throttle)

| cell | cfg | rAF p50 | rAF p95 | rAF p99 | frames >20 ms | work p95 | work mean | load max |
|---|---|---|---|---|---|---|---|---|
| W0 1x | S | 16.7 [16.7-16.8] | 18.1 [18.0-18.2] | 18.5 [18.3-19.1] | 0 [0-2] | 2.04 [2.00-2.10] | 0.75 [0.74-0.77] | 8.10 |
| W0 1x | C | 16.7 [16.7-16.8] | 18.2 [18.0-18.4] | 18.5 [18.3-19.3] | 0 [0-1] | 1.00 [0.72-1.10] | 0.37 [0.31-0.40] | 7.98 |
| W1 1x | S | 16.7 [16.7-16.8] | 17.5 [17.4-18.4] | 17.6 [17.5-19.1] | 0 [0-3] | 2.04 [2.00-2.26] | 0.74 [0.73-0.82] | 13.19 |
| W1 1x | C | 16.7 [16.7-16.8] | 17.5 [17.3-19.3] | 17.7 [17.6-22.7] | 0 [0-10] | 0.72 [0.70-0.78] | 0.31 [0.30-0.33] | 12.81 |

WebKit's own cadence differs by run (idle p95 17.5 in W1, 18.2 in W0): S equals C within 0.1 ms every time. The only >20 ms frames (up to 3 in an S trial, 10 in a C trial) are in W1 trials that ran above load 12.

### Set 1 (5 rounds, busier machine), for reference

| engine cell | cfg | rAF p95 | frames >20 ms | work p95 | work mean | layout / style / script / task ms | load max |
|---|---|---|---|---|---|---|---|
| chromium W0 | S | 16.7 | 0 [0-2] | 1.10 | 0.28 | 16.4 / 8.3 / 67.3 / 212.6 | 16.73 |
| chromium W0 | C | 16.7 | 0 [0-1] | 0.38 | 0.14 | 5.4 / 2.1 / 39.6 / 121.4 | 21.31 |
| chromium W1 | S | 16.7 | 0 | 1.06 | 0.28 | 17.0 / 8.5 / 109.5 / 266.0 | 27.55 |
| chromium W1 | C | 16.7 | 0 | 0.38 | 0.14 | 5.5 / 2.0 / 43.8 / 127.3 | 27.32 |
| chromium W1 4x | S | 16.7 | 0 | 4.80 | 1.15 | 70.4 / 35.5 / 429.4 / 976.5 | 13.54 |
| chromium W1 4x | C | 16.7 | 0 | 1.79 | 0.60 | 24.9 / 10.4 / 148.5 / 421.9 | 12.52 |
| webkit W0 | S | 17.5 | 0 [0-3] | 2.10 | 0.77 | - | 10.77 |
| webkit W0 | C | 17.4 | 0 | 0.72 | 0.31 | - | 10.77 |
| webkit W1 | S | 17.5 | 0 | 2.06 | 0.75 | - | 9.23 |
| webkit W1 | C | 17.5 | 0 | 0.74 | 0.31 | - | 9.74 |

Chromium CDP durations and frame work in set 1 agree with set 2 within 8% even at load 27, so they were not very sensitive to that load here.

## Counts (`counts.mjs`, profiling build of React, real cells; both engines; set 1 and the repeat agree except as noted)

| | value (S) | 2026-11-16 baseline | budget |
|---|---|---|---|
| elements per mounted row | **19** | 19 | at most 40 (B4) |
| mounted rows at 1,025 and 5,025 (25 rows: 25) | 28 | (32 for a 1,200 px scroll) | |
| elements in the document, 5,025 rows | **573** (514 at 25 rows) | 573 | at most 3,000 (B3) |
| patch to a row in view | 1 commit, 1 row rendered | same | MNR-T4 |
| patch to a row out of view | 1 commit, 0 rows | same | |
| render of the parent, nothing changed | 1 commit, 0 rows | same | 0 row renders |
| click on one checkbox | 1 commit, 0 rows | same | |
| hover over rows | 0 commits (see note) | 0 | 0 (B6) |
| 10 s of sparse updates at rest | 1.0 commit/event; 0 rows/event at 5,025 (0.04 at 1,025; 2 at 25) | 1.0; 0; 0.06 | G-T1 |
| `addEventListener` calls (after mount, scroll, sort, click) | 309 at 1,025 and 5,025 (equal), 192 at 25 | 309 (182 after mount only) and 192 at 25 | equal (B6) |
| writes to `<html>`/`<body>` | 0 | 0 | 0 (B7) |

Run-to-run note (the counts are not strictly deterministic under load): in set 1, WebKit at 5,025 rows counted 2 commits for the out-of-view patch (repeat: 1), and Chromium at 25 rows counted 1 commit for the hover (repeat at 25 rows: 0; the repeat at 5,025 rows counted 1 hover commit instead). Reading: a stray commit lands in some windows; the median case is the table above. A later comparison should rerun counts 2-3 times per engine and compare the same quantity, not a single run.

## Fit (B5, `fit.mjs`) and B1 (`w3.mjs --only b1`)

Plan time, 5,025 rows by 12 columns, fresh measurer, cold p50 / p95 ms (budget at most 8 ms):

| | set 1 | repeat | 2026-11-16 | load |
|---|---|---|---|---|
| chromium, real rows | 4.58 / 9.81 | 4.61 / 6.79 | 1.59 / 2.32 | 9.6-10.1; 5.3 |
| chromium, long-tailed | 7.41 / 8.99 | 6.76 / 8.48 | 3.83 / 4.32 | |
| webkit, real rows | 6.18 / 7.50 | 6.26 / 8.06 | 2.98 / 3.30 | 13.9-17.1; 5.3 |
| webkit, long-tailed | 3.20 / 10.58 | 3.18 / 11.08 | 0.94 / 7.92 | |
| warm measurer, real rows (p50) | 0.54 (c), 0.60 (w) | 0.48 (c), 0.60 (w) | 0.46-1.10 / 0.54-1.66 | |
| 1,025 rows cold (p50 / p95) | 1.96 / 2.45 (c), 0.82 / 1.50 (w) | 1.98 / 2.28, 0.86 / 1.54 | | |
| 25 rows cold | 0.33 / 0.42 (c), 0.14 / 0.20 (w) | same | | |

Cold plan time is 2 to 3 times the old file's in both engines and both runs, also at load 5. The 8 ms p95 budget is exceeded by 0.06 ms in WebKit at 5,025 real rows (repeat), by 1.8 ms in Chromium (set 1, load 10; 6.79 in the repeat) and by 0.5 to 3 ms on the long-tailed set. [INFERENCE] the planner or its sample grew since 2026-11-16; the file's cold numbers were measured with `fit.mjs` on the then-cleaned kit. Not investigated here.

Other B5 lines: column width changes across 201 scroll positions and a wheel on real and long-tailed rows: **0** in both engines; sampled text widths against the DOM oracle: worst **0 px** (WebKit long-tailed 1 px), where 2026-11-16 recorded 27 to 37 px short on 3 long-tailed columns. [INFERENCE] the sample fix named in that file landed since.

B1, bulk re-mount of a 60-64 row window, 150 runs (30 jumps x 5 pages), S only, budget p50 at most 16.7 / p95 at most 33.4 ms:

| | p50 | p95 | max | load | 2026-11-16 p50 / p95 |
|---|---|---|---|---|---|
| chromium, set 1 | 3.8 | 4.3 | 5.8 | 9.8-9.95 | 4.4 / 6.6 |
| chromium, repeat | 3.8 | 8.1 | 9.2 | 5.3-5.9 | |
| webkit, set 1 | 11.3 | 12.0 | 12.7 | 11.9-13.1 | 11.4 / 13.4 |
| webkit, repeat | 11.0 | 11.8 | 12.1 | 7.3-7.4 | |

B1 holds. The Chromium repeat p95 of 8.1 ms (one page's tail) against 4.3 ms is a spread to expect when a number is quoted: compare p50 first, quote both runs.

## Against docs/ui-next/baseline/2026-11-16-table.md

| comparable quantity | 2026-11-16 (plain cells, 15 rounds, matrix on page `1570a872`, load 6-12) | now (real cells, 15 rounds) | reading |
|---|---|---|---|
| layout | S, spacer layout, 40 mounted rows | same S, 40 mounted rows | same |
| elements per row / document / listeners / commits | 19 / 573 / 309 / 1 per update | 19 / 573 / 309 / 1 per update | identical |
| chromium W1 1x S: rAF p95 / frames >20 ms | 16.7 / 0 | 16.7 / 0 | tie on cadence |
| webkit W1 1x S rAF p95 | 18.2 (idle 18.2) | 17.5 (idle 17.4-17.5) | engine cadence differs run to run; S = C in both |
| webkit W1 S work mean / p95 | 0.75 / 2.20 | 0.74 / 2.04 | same |
| webkit W0 S work mean / p95 | 0.77 / 2.26 | 0.75 / 2.04 | same |
| chromium W1 1x S work mean / p95 | 0.46 / 2.03 | 0.27 / 1.05 | **not comparable**: cells differ (real vs plain); lower now |
| chromium W1 1x S layout / style / script / task ms | 27.0 / 12.3 / 164 / 408 | 15.9 / 8.1 / 103.8 / 254 | lower now; cells and load differ |
| chromium W1 4x S p95 / work mean / p95 | 16.7 / 0.71 / 3.23 (S vs A run `m1b`) | 16.7 / 1.08 / 4.47 | frame work higher now (real cells; C also rose 0.55 against plain 0.31 in the old matrix) |
| chromium W1 4x S layout / style / script / task | 46.5 / 20.3 / 241.9 / 536.4 | 65.6 / 34.6 / 408.5 / 923.8 | higher now (cells; the same trend in C: task 397 against 203) |
| B1 chromium / webkit | 4.4 / 6.6 and 11.4 / 13.4 | 3.8 / 4.3 and 11.0-11.3 / 11.8-12.0 | holds |
| B5 plan time | 1.59-3.83 / 2.3-7.9 | 4.6-7.4 / 6.8-11.1 | **worse** (2-3x, above 8 ms p95 in several cells) |
| B5 sample vs oracle, long-tailed | 27-37 px short on 3 columns | 0-1 px | better |
| R and A | present | no longer in the harness | cannot compare |

Because the 2026-11-16 matrix used plain cells and this run used real cells (`--cells real`, as the assignment says), the timing rows beside "not comparable" must not be read as a regression or an improvement of the table. For the column work, compare against S and C in this file's own set 2 (same cells, same page, same corpus), and keep C: its cost with real cells moved by the same cells, so S/C ratios are the stable figure (Chromium task ms: 1.76x at W0, 2.07x at W1, 2.32x at W1/4x; Chromium work mean 1.9x, 1.9x, 2.0x; WebKit work mean 2.0x at W0, 2.4x at W1).

## Not done / bugs

- No tool bug blocked any step. Notes only: `prepare.mjs` takes `$TMPDIR/ui1a3-table` before `/tmp/ui1a3-table` (so the `/tmp` copy was not the one it hashed; the files are byte-identical copies); `bench/table/.dist-*` directories are not gitignored (`.cache/` and `results/` are), so the frozen pages were put in `bench/table/.cache/`; `w3.mjs --only b1` prints its summary only as JSON (read from `w3.json`).
- Not measured here: W3 mount and sort (the `mount`/`sort` of `w3.mjs`), memory, native WKWebView, other CPU rates, WebKit at 4x (the engine has none), variants A and R (removed), the accessibility veto.
- Rounds: 5 (as assigned) and 15; no run came near 15 minutes (2-6 min each).
