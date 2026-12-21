# Smart Graph perf5 — First-call budgets of rows 702 to 705, second pass

Goal: the first call of rows 702 (250 drawn, 8 ms), 703 (20 changes at 250 nodes, 4 ms, 0 moved), 704 (the same at 1,000, 12 ms) and 705 (4,096 inputs to at most 250 drawn, 16 ms), by changing what the first call runs. Worktree `~/Repos/omniviewdev/worktrees/smart-graph/perf5`, `wip/smart-graph-perf5` at `9ceb34b4d`.

## Progress

- 2026-12-20 — Outcome: **no row is met and no source file changed.** The machine's one-minute load was 64 to 119 all session, so no timing could be compared with a budget (a paired run of the base gave 19.1, 7.7, 18.0 and 41.1 ms for 702, 703, 704 and 705 right at load 115, about 1.7 times the quiet figures). Rows 702, 703 and 705 stay over their budgets as recorded in [SG-PERF4](SG-PERF4.md); 704 stays unproven.
- 2026-12-20 — Method that works under load: instructions retired by one process with and without the call (`/usr/bin/time -l node --single-threaded`), medians of 3 to 8. Two builds of the same code differ by 5 to 15 M instructions (0.2 to 0.4 ms), so only changes above about 1 % show. [`budgets.md`](../../graph/budgets.md#where-a-first-call-goes-by-instructions-perf5) has the table and the numbers.
- 2026-12-20 — Findings: a second call retires as many instructions as the first, so compiling is not what the first call spends; the interpreter's heap numbers and iterator results are. At 250 nodes `routeFlow` is 54 % of the call and `onCurve` 27 % (7,765 visits), line labels 6.5 %. At 4,096 inputs `indexEdges` is 14 %, 5 % of it the `Set` of 16,400 edge ids. Scavenges are 7 per first call and 3 % of the instructions.
- 2026-12-20 — Tried, layouts unchanged (golden and digest hashes identical), not kept because inside the spread: native sort of ids in `ordered`, a first-character test in `reserve`, shared weights in `flatten`, `offChord` on forks of the route index.

## What would close the rows

- A quiet machine (one-minute load under 4) to measure 704, which was 10 ms in earlier runs, and to see whether 702 and 703 are as near as 10 and 5 ms.
- 703: ports that keep their places in a node face (36 to 39 curves of the first update are drawn again because a port moved). That changes the layouts, so it needs the 1,128-layout router invariants and `partial == full` proved again.
- 702 and 705: 25 to 40 % less first-call work. The measured upper bounds of the cheap items are 6 % (labels), 5 % at 4,096 (the id `Set`) and about 1 % each for the rest; the only item of the size needed is the 7,765 visits of `onCurve`, whose pruning decides which blocker a trial widens to.
