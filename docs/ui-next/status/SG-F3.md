# Smart Graph F3 — Line routing

Goal: Give host and built-in engines the same paths, arrows and hit testing.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f3` · `wip/smart-graph-f3` · started from `76b5ab7236`.

## Progress

- 2026-12-17 — The path-only Kit, host sample and focused callers passed 450 tests, compiler, typecheck, lint, CSS, API and 35 diagnostics. Both directions passed box clearance and partial replay. The engine scope is 19,972 bytes gzip. Warm p95: raw 250 ≤6.19 ms, folded 4,096 ≤23.54 ms. The latter misses the proposed 16 ms budget. CPU samples identify input sorting, sibling equivalence and route obstacle lookups as the first targets.

- 2026-12-17 — Split routing, corridor allocation, camera geometry, picking and the real host-engine sample. Test both directions and preserve every merged connection.
