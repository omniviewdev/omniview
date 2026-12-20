# Smart Graph F3 — Line routing

Goal: Give host and built-in engines the same paths, arrows and hit testing.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f3` · `wip/smart-graph-f3` · started from `76b5ab7236`.

## Progress

- 2026-12-17 — The path-only Kit, host sample and focused callers passed 450 tests, compiler, typecheck, lint, CSS, API and 35 diagnostics. Both directions passed box clearance and partial replay. The engine scope is 19,972 bytes gzip. CPU samples identify input sorting, sibling equivalence and route obstacle lookups as the first targets. Each run lists its pre-benchmark `uptime` load averages (1, 5, 15 minutes) and warm p95 times (right/down).
  - Raw 250 (`path3-flow.log`, 01:29, load `6.44 5.42 5.21`): 6.186/4.808 ms.
  - Folded 4,096 (`path3-shape.log`, 01:30, load `12.68 7.06 5.81`): 19.255/23.537 ms. Both exceeded 16 ms on this run; the load prevents a budget verdict.

- 2026-12-17 — Split routing, corridor allocation, camera geometry, picking and the real host-engine sample. Test both directions and preserve every merged connection.
