# settings K8: search matcher and match highlight

- Worktree: `~/Repos/omniviewdev/worktrees/settings-k8`, branch `wip/settings-k8` (from `wip/settings-k1-tokens`).
- 2026-12-20: red tests committed, then `createMatcher`, `Highlight` (`packages/kit/src/components/Highlight/`), examples, API report.
- Decision: the code lives in `components/Highlight/` (the registry scans only `components/` and the foundation list; a new top-level `src/match/` would edit the shared generator). Public names are as planned: `createMatcher`, `Matcher`, `MatchMode`, `Highlight`.
- Perf: `Highlight.bench.test.ts` runs a typed query over 1,500 rows (compile, test every row, ranges of every hit), median keystroke asserted <= 4 ms in four modes. Load at the verify run: 16.8 to 19.0 (1 min), so the margin is real.
- Not run: real host check (no consumer yet; M3 and K3/K7 use it).
