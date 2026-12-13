# ACTION-P4 — Action surfaces

**Goal:** Move `ui-next` action surfaces onto one host action store and run path. Keep confirmation in the isolated native consent window. Route host delete through the same path and link operation retries to the original attempt.

**Host worktree:** `/Users/joshuapare/Repos/omniviewdev/worktrees/action-model/omniview`  
**Branch:** `action-model/p4`  
**Original baseline:** `3d6c34df1` (`Pin the Pods cluster check to the native action runtime (#1087)`), observed as HEAD at start.

## PR plan

Land the shared store, runner and runtime bridge as foundation work. Plan separate PRs for row menus, page headers, command palette, bulk selection, Problems Fix, operations and retry, chords, extension menus, and host delete. This is a proposed split, not a list of open PRs.

## Progress

- 2026-12-12 — Recorded the worktree, branch, baseline and PR plan. Next: record implementation and verification evidence as it arrives. No blocker reported.

## Exit evidence

- PR URLs: not recorded.
- Exit tests: no results recorded. Acceptance requires the palette, MNR-T6 and render-count tests and real-host bulk restart of three deployments showing one confirmation and one parent operation with three children.
- Verification not recorded: every surface reading the shared store; removal of the five old `ui-next` confirmation paths; browser server mode and native WKWebView coverage.
