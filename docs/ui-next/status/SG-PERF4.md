# Smart Graph perf4 — First-call budgets of rows 702 to 705

Goal: bring the first call of the Smart Graph engine inside the budgets of the plan's rows 702 (250 inputs drawn, shape, layout and routes, 8 ms), 703 (a live update of 20 changes at 250 nodes, 4 ms, 0 moved), 704 (the same at 1,000 nodes, 12 ms) and 705 (4,096 inputs reduced to at most 250 drawn, 16 ms), without moving a surviving node and without changing the warm figures. The owner also decided to raise the engine's gzip budget (row 712) to 24 kB.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/perf4` · `wip/smart-graph-perf4`, pushed as `perf/smart-graph-first-call` · PR #1444, on the current `main`.

## Progress

- 2026-12-20 — Arrays read by index: the engine reads its arrays by index and not with `at()`. First calls 0.1 to 1.4 ms faster in every cell (thread CPU, paired).
- 2026-12-20 — Two walks of the route index: the index is walked by one function for rails and one for curves. 0.2 to 0.7 ms.
- 2026-12-20 — Tried and not kept: finding the middle of a line when it is read, not when it is routed. It made the first update at 1,000 nodes 1.5 to 1.9 ms slower (50 pairs, load 19 to 20, 48 of 50 slower). The cause was not found, so the branch does not have it.
- 2026-12-20 — Rails keep their tracks: `packRails` gives a rail the lowest track that no overlapping rail holds, so a change in one part of a gap does not move the tracks of rails in another part. Old connections drawn again in an update, 250 nodes: 159, 147, 215 to 74, 66, 95; 1,000 nodes: 343, 351 to 74, 66. Proved over 1,128 layouts that nodes, frames, bands, corridors and gap widths are the same as on main and that the partial route and the full route differ in no more places than on main (`rails.test.ts` has the negative control).
- 2026-12-20 — Budgets: [`budgets.md`](../../graph/budgets.md#first-calls-after-the-cold-start-work-perf4) has the paired and bench figures with their loads. No run kept a one-minute load under 4 (the paired run started at 4.3; the last bench run started at 3.6 and ended at 7.4, with 704 down at 22.43 in it), so no row is marked met. Paired against main at load 4.3 to 5.1: 702 −0.80 and −0.89 ms, 703 −0.80 and −0.67, 704 −2.02 and −1.87, 705 −1.33 and −1.20 (right and down). Bench p95 at load 8.7 to 6.3: 702 11.96 and 10.77 (shape.bench; flow.bench 10.07 and 9.89), 703 5.61 and 5.25, 704 10.30 and 9.76, 705 22.74 and 25.98. 704 is inside its budget in every run but one slow sequence of the last; 702, 703 and 705 are over it in every run.
- 2026-12-20 — Row 712's budget is 24 kB, as the owner decided ([`DECISIONS.md`](../../graph/DECISIONS.md#the-engines-size-budget-is-24-kb-decided-f13-follow-up)): 31,709 bytes at `e7f36e86d` against 9,720 before F0 is 21,989 added; this branch adds 174 more.

## Not done

- Ports that keep their places across an update (36 to 39 curves of the first update are drawn again because a port moved): the trunk assignment of `joinFans` is global and the even spread of pins on a face depends on their count.
- Anything that runs the engine once when its module loads: it would time the benchmark, not a person's first graph. V8 spends about a quarter of the 250-node first call (3.7 of 14.6 ms) compiling code it runs once; the way to cut that is less code on the first path (the 34 kB of the steady placer is the largest part), not a warm-up.

## Dev tools

`~/Repos/omniviewdev/worktrees/smart-graph/artifacts/perf4` (not in the repository): `buildc.sh` bundles a source tree into Worker entries that report thread CPU; `rows.mjs` runs paired fresh-Worker first calls of two or more builds for the cells 702, 703, 704 and 705 in both directions and prints medians and differences; `exp.sh` builds the working tree, checks it against the tip and measures it; `verify.sh` and `vcmp.sh` hash 147 golden cases and 582 digest lines of the layouts so that two builds can be compared; `inv.sh` and `invcmp.py` check the router's invariants over 1,128 layouts; `instr.py`, `tim.py`, `tim2.py` and `flags.mjs` time the functions of a bundle and run V8 flag experiments; `alloc3.mjs` samples the allocations of an update.
