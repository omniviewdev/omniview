# B5 fit plan: where the time goes, which commit, three fixes

Target: cold plan p95 6.8-9.8 ms (Chromium) and 7.5-11 ms (WebKit long-tail) for 5,025 rows x 12 columns against 8 ms (`BASELINE-columns.md`, "Fit"). No file under `packages/kit/src` was edited. Everything here ran on a copy: `bench/table/page/fitprof/` (snapshots of `TableFit/{sample,fitColumns,planFit}.ts` at HEAD `9b0c1155b` and at `dee6faa82^`, plus `proto.ts`, the prototypes), driven by `bench/table/fitprof.mjs`. Raw data: `b5-profile/{chromium,webkit}.json`, `b5-profile/chromium-cpuprofile.json`, `b5-profile/boundcheck-*.json`.

## Answer

1. **The regression is one commit: `dee6faa82` (2026-11-17, #523), "B5 longest strings".** It added `longestIndexes` (a pass of every flexible column's accessor over every row, ranking the 16 longest strings) to the cold plan. Cold plan time with that file's `sample.ts` from the commit before (`pre`) is 1.51 ms p50 / 1.63 p95 in Chromium: the 2026-11-16 numbers (1.59 / 2.32) reproduce. With HEAD it is 4.15 / 4.69. `longestIndexes` is 2.53 of the 2.64 ms difference; the commit's other change (a larger measured set) is 0.09 ms. Later TableFit commits (`f56bba19d` planFit pin end, `9ecd490f1` `TextRun.extra`) are not a cause: `fitInputs` + `planFit` together take 0.01-0.03 ms in every variant, in both engines.
2. **65 % of `longestIndexes` is one column's text accessor** (`created`: `new Date().toISOString().slice().replace()`, 1.64 ms of the 2.53). The ranking itself is about 0.7 ms. Canvas `measureText` is the rest of the plan (1.57 ms of 4.15 on real rows, 4.13 of 6.75 on the long-tailed set).
3. **The p95 over 8 ms is the first call.** `fit.mjs` runs 30 cold reps in one page, so rep 1 is JIT-cold and canvas-cold. A first plan on a fresh page costs **14.4 ms (real rows) / 17.5 ms (long-tailed)** at HEAD in Chromium, 13.3 / 19.4 in WebKit, against 7.5 / 10.5 and 7.5 / 12.9 before `dee6faa82`. The p95 of 30 is the second largest, so any one load spike makes the first call the p95. [INFERENCE] this explains why the baseline's p95 (6.8-9.8) sits so far above p50 (4.6) and above this run's p95 (4.7 at load 6).
4. Three fixes, prototyped, sample unchanged (0 px against HEAD's sample on four datasets in two engines; HEAD is within 0-1 px of the DOM oracle per the baseline): **F1** skip the accessor for rows that cannot enter the ranking (plus a loop rewrite), **F2** prune canvas calls with a per-character advance bound, **F3** warm the canvas outside the first plan. Together: cold p50/p95 **1.52 / 1.82 ms** (real) and **1.91 / 2.20** (long-tailed) in Chromium; first call 14.4 -> 4.7 ms.

## Method

`fitprof.mjs` bundles the copy with esbuild (not the React compiler, no kit dist: the planner and sampler are pure functions), serves it with the bench corpus (`rows-5025.json`, `rows-tail-5025.json`), and in Chromium 156.0.8078.4 and WebKit 27.2 (Playwright 1.64.1, headless, 1440x900, isolated) does, 5 runs per engine, each run on both sets:

- per-step timers (`performance.now()` around `longestIndexes`, `sampleIndexes`, `measureSample`, `mergeSamples`, `fitInputs`, `planFit`), 60 reps per run, three modes: **cold** (fresh canvas context and measurer per rep, `longestIndexes` run: the first-mount plan once the page is warm), **warm** (one measurer, `longest` kept, window moves: scroll growth), **dataChange** (warm measurer, `longestIndexes` again). The tables show the median over the 5 runs of each run's p50, and the median of each run's p95.
- floors: the flexible columns' accessors alone over 5,025 rows, `longestIndexes` per column, and `measureText` over the 597 (1,381) unique sampled strings on a fresh and on a used canvas context.
- first call: 15 fresh pages per variant and set; one plan each; median / min / max.
- accuracy: every variant's per-column `textWidth`/`tailWidth` against HEAD's, on 5025, tail-5025, 1025 and 25.
- a CDP CPU profile (50 us sampling, 150 cold plans, Chromium).

Variants (all `longestIndexes` results are the same row sets as HEAD's: checked per column):

| | what |
|---|---|
| `pre` | `sample.ts` at `dee6faa82^`: no `longestIndexes` (and the 27/37/37 px short sample: `sampleDiff` 27,0,0,37,0,0,37 against HEAD on the long-tailed set) |
| `head` | `sample.ts` at HEAD |
| `p1` | `longestIndexesP1`: same ranking, no closures or iterators or per-row `Map` lookups, the entry threshold is a local number |
| `p2` | `p1` + a column hint `weight(row)`: when a column's ranking is full and `weight(row) <= lightest`, the row skips the accessor (the bench gives `created` `weight: () => 19`) |
| `p3` | `head`'s `longestIndexes` + `measureSamplePruned` |
| `p4` | `p2` + `measureSamplePruned` |

`measureSamplePruned`: per column the candidate strings (sample rows and longest rows) are ranked by an upper bound (the sum of each character's advance, measured once per character and font, plus 4 % + 3 px of slack for kerning); they are measured widest bound first and the walk stops when the next bound cannot beat the widest measured width. A string with a character above U+02FF has an infinite bound (always measured). Same for the kept ends.

Run conditions (`uptime`, 1-minute load average, 18 cores; machine shared, never quiet): Chromium runs 1-5 started at load 6.14, 6.05, 6.12, 6.59, 6.27 (up 12 days 23:45); WebKit runs 1-5 at 6.91, 6.68, 6.46, 6.46, 6.43 (up 12 days 23:46); the first-call loops ended at 6.91 (Chromium) and 7.09 (WebKit). Full `uptime` strings per run are in `runs[].uptimeBefore/uptimeAfter` of each json.

## Attribution (HEAD, 5,025 rows x 12 columns, ms)

Cold, median of 5 runs of the p50:

| step | Chromium real | Chromium long-tail | WebKit real | WebKit long-tail |
|---|---|---|---|---|
| `longestIndexes` | **2.53** (61 %) | **2.53** (37 %) | **2.22** (80 %) | **1.94** (57 %) |
| `sampleIndexes` | 0.01 | 0.01 | 0.00 | 0.00 |
| `measureSample` (canvas `measureText` + map) | **1.57** (38 %) | **4.13** (61 %) | 0.54 | 1.44 |
| `mergeSamples` | 0.00 | 0.00 | 0.00 | 0.00 |
| `fitInputs` | 0.02 | 0.02 | 0.00 | 0.00 |
| `planFit` | 0.01 | 0.01 | 0.00 | 0.00 |
| total p50 / median p95 | 4.15 / 4.69 | 6.75 / 7.89 | 2.78 / 2.98 | 3.38 / 3.78 |
| `pre` total p50 / p95 | 1.51 / 1.63 | 3.73 / 4.28 | 0.46 / 0.50 | 1.04 / 1.12 |
| worst run p95, HEAD | 5.32 | 8.46 | 3.08 | 3.94 |

Warm (a scroll window moves, `longest` kept): 0.48 / 1.09 ms Chromium, 0.24 / 0.38 WebKit (real / long-tail): the sample and a grow-only merge are cheap. dataChange (the pass runs again, measurer warm): 2.85 / 2.95 ms Chromium, 2.42 / 2.18 WebKit, against 0.22 / 0.32 and 0.14 / 0.20 before `dee6faa82`.

Inside `longestIndexes` (Chromium real rows, per pass): the seven flexible columns' accessors alone 1.87 ms; `created` 1.64 (accessor) of its 1.71; `name` 0.38 (two runs and a kept end per row), `selector` 0.19, `controller` 0.13, `namespace` 0.07, `node` and `ip` 0.03 each. Ranking overhead (pass minus accessors) 0.67 ms. WebKit: accessors 1.16 of 2.22, `created` 0.82 of 0.86.

Inside `measureSample` (Chromium): 597 unique strings on a fresh canvas context cost 1.22 ms, 0.48 on a used one (1,381 strings, long-tailed: 3.53 / 1.18). So 80 % of `measureSample` is `measureText` on strings the engine has not shaped yet; WebKit: 0.34 (597), 1.08 (1,381), no fresh/used difference.

CDP CPU profile, Chromium, 150 cold plans, self time (profiler overhead included, 727 ms): `created` accessor **36 %**, `measureText` **22 %**, `longestIndexes` itself (ranking, inlined) **15 %**, the measurer closure (`Map` lookup, `Math.ceil`, cache) **10 %**, `measureSample`'s `width` closure 2 %, GC 2 %.

First call on a fresh page (15 loads, median; min-max within 1 ms of it):

| | Chromium real | Chromium long-tail | WebKit real | WebKit long-tail |
|---|---|---|---|---|
| `pre` | 7.54 | 10.47 | 7.46 | 12.92 |
| `head` | **14.41** (longest 6.91, measure 6.88) | **17.53** (7.34, 9.72) | 13.34 (5.90, 6.84) | 19.42 (5.74, 12.86) |

The first `measureSample` costs 7 ms (10 ms long-tailed) in every variant, `pre` included: the engine sets up its font on the first `measureText`. The first `longestIndexes` costs 2.7x its warm time: interpreted JS and a cold `Date`.

## Prototype numbers (sample identical to HEAD: `sampleDiff` 0 for all 7 columns on 5025, tail-5025, 1025, 25, both engines; plan widths identical)

Cold plan p50 / median p95, ms:

| | Chromium real | Chromium long-tail | WebKit real | WebKit long-tail |
|---|---|---|---|---|
| `head` | 4.15 / 4.69 | 6.75 / 7.89 | 2.78 / 2.98 | 3.38 / 3.78 |
| `p1` loop rewrite | 3.93 / 4.53 | 6.47 / 7.52 | 2.08 / 2.28 | 2.58 / 2.88 |
| `p2` + accessor skip | 2.26 / 2.78 | 4.65 / 6.55 | 1.28 / 1.40 | 1.88 / 2.00 |
| `p3` pruned measure only | 3.40 / 3.69 | 3.96 / 4.35 | 2.66 / 2.88 | 2.72 / 3.00 |
| `p4` all of them | **1.52 / 1.82** | **1.91 / 2.20** | **1.18 / 1.26** | **1.10 / 1.20** |
| `pre` (no longest strings) | 1.51 / 1.63 | 3.73 / 4.28 | 0.46 / 0.50 | 1.04 / 1.12 |

`p4` is as fast as `pre` on real rows and faster on the long-tailed set, while keeping the 0-1 px sample. dataChange (the pass again): HEAD 2.85 / 2.95 ms Chromium, `p2` 0.97 / 0.92, `p4` 1.19 / 1.49. Warm path unchanged (0.4-1.1 ms; `p3`/`p4` add 0.03-0.1 ms there for the bound).

First call on a fresh page, median ms (15 loads):

| | Chromium real | Chromium long-tail | WebKit real | WebKit long-tail |
|---|---|---|---|---|
| `head` | 14.41 | 17.53 | 13.34 | 19.42 |
| `p1` | 11.55 | 14.77 | 11.14 | 17.36 |
| `p2` | 9.74 | 12.54 | 10.20 | 16.50 |
| `p3` | 13.72 | 15.16 | 11.80 | 12.40 |
| `p4` | 9.17 | 10.10 | 8.82 | 9.52 |
| `head` + canvas warm-up | 10.09 (measure 2.55) | 13.63 | 10.54 | 16.62 |
| `p4` + canvas warm-up | **4.67** | **5.47** | **5.80** | **6.70** |

The canvas warm-up is one `measureText('Hg')` per face on a throwaway context before the plan (not timed in the plan; measured as the plan's saving).

## Fixes (kit's `TableFit/sample.ts`, owner: whoever holds TableFit now)

**F1. Do not call the accessor for a row that cannot enter the ranking.** `longestIndexes` currently calls `column.text(row)` (and builds a closure and iterates `entries()`) for every row of every flexible column, then rejects almost all. Two parts, both result-identical to HEAD (checked per column on both sets):
- rewrite the loop (`longestIndexesP1`: `for` loops, no `rank` closure per row, the floor of a full list kept in a local, the text sliced only on entry): -0.2 ms Chromium, -0.7 ms WebKit cold, 0.0 on the ranking's result;
- an optional `weight?: (row: TRow) => number` on `SampledColumn`: the exact or upper-bound count of characters the first run draws, cheap to read (no formatting). When a ranking is full and `weight(row) <= lightest`, the row never reaches `text`. A column of fixed-width formats (timestamps, counts, ports) gives `() => 19` or `String(n).length` equivalent. Cold -1.9 ms Chromium real (4.15 -> 2.26), -1.5 WebKit (2.78 -> 1.28); first call -4.7 ms Chromium. Cost: a wrong hint (an under-count) can hide a longer value, so the guard is a test that a column with a hint equals the same column without one on the long-tailed set. The TC1 `fieldColumn()` builder knows the kind of its column and can supply this for `number` kind for free [INFERENCE: not checked against TC1's code]. Without a hint a column behaves as now; with p1 alone the cold plan is still 3.9 ms.

**F2. Prune canvas calls with a bound from per-character advances (`measureSamplePruned`).** Measured strings drop from 599 to 189 candidates (real) and 1,381 to 205 (long-tailed) for the same widest strings. Cold `measureSample`: 1.57 -> 0.82 ms real, 4.13 -> 1.43 long-tailed (Chromium); WebKit 1.44 -> 0.70 long-tailed. Slack: over 12,000 random Latin strings (3 faces, both engines) the real canvas width exceeded the advance sum by at most 1.02 px (2.7 %); the slack is 4 % + 3 px. A string with a character above U+02FF is always measured, so CJK or emoji columns lose the saving, not accuracy. Cost: about 70 single-character `measureText` calls per face; warm path +0.03 to +0.15 ms. [INFERENCE] the bound was validated with the bench page's fallback sans (the `Int UI Inter` face is not loaded in this page); rerun `boundcheck` with Inter before shipping: Inter's `calt` and kerning are the cases that can push the width above the sum.

**F3. Warm the canvas before the first plan.** The first `measureText` of a page costs 3-4.5 ms of engine font setup: first-call `measure` with a prior `measureText('Hg')` per face drops 6.88 -> 2.55 ms (real) and 9.72 -> 5.62 (long-tailed) in Chromium, 6.84 -> 3.96 and 12.86 -> 10.24 in WebKit. The plan cannot hide it (the table mounts with it); the host or the kit can do it once per page after the shell's first paint (`requestIdleCallback`): a kit export that takes the three CSS fonts `createTextMeasurer` already receives. WebKit's long-tailed set keeps 10 ms in `measure` after the warm-up; F2 is what cuts it (6.0 ms with F2).

Not recommended: moving `longestIndexes` out of the first plan (idle, then `mergeSamples` grow-only). It brings the first plan back to `pre` (1.5 ms) but a width then grows after first paint when a rare long value sits outside the sample (27-37 px on three columns of the long-tailed set): a visible column jump the long-strings fix was made to avoid.

## Reading the baseline against this

- BASELINE's cold numbers are p95 of 30 reps with the first rep JIT- and canvas-cold. Here the same code on a calmer machine (load 6) gives p95 4.7 / 7.9 (Chromium), 3.0 / 3.8 (WebKit). The baseline's 9.8 / 11.1 are consistent with one spike on top of the first rep (14.4 / 17.5 ms alone).
- `fit.mjs` therefore measures neither the steady cold plan (this file's "cold") nor the first mount (this file's "first call"). Suggest it reports both: p50/p95 of reps 2-30 and rep 1 on its own.
- The budget question has two answers at HEAD: the steady cold plan passes (4.2-6.8 ms Chromium, 2.8-3.4 WebKit at p50); the first call on a fresh page does not (13.3-19.4 ms), nor did `pre` on the long-tailed set (10.5-12.9 ms). Only F1 + F2 + F3 together bring the first call under 8 ms (4.7-6.7 ms).

## Reproduce

```
node bench/table/fitprof.mjs --engine chromium --runs 5 --reps 60 --loads 15 --out bench/table/results/b5-profile-chromium
node bench/table/fitprof.mjs --engine webkit   --runs 5 --reps 60 --loads 15 --out bench/table/results/b5-profile-webkit
```

About 70 s per engine. The prototypes are in `bench/table/page/fitprof/proto.ts`; the snapshots in `head/` and `pre/` are `git show` copies, so later kit edits cannot move them.
