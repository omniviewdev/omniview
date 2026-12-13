# ACTION-P4 — Action surfaces

**Goal:** Move `ui-next` action surfaces onto one host action store and run path. Keep confirmation in the isolated native consent window. Route host delete through the same path and link operation retries to the original attempt.

**Host worktree:** `/Users/joshuapare/Repos/omniviewdev/worktrees/action-model/omniview`  
**Branch:** `action-model/p4`  
**Original baseline:** `3d6c34df1` (`Pin the Pods cluster check to the native action runtime (#1087)`), observed as HEAD at start.

## PR plan

Land the shared store, runner and runtime bridge as foundation work. Plan separate PRs for row menus, page headers, command palette, bulk selection, Problems Fix, operations and retry, chords, extension menus, and host delete. This is a proposed split, not a list of open PRs.

## Progress

- 2026-12-12 — Recorded the worktree, branch, baseline and PR plan. Next: record implementation and verification evidence as it arrives. No blocker reported.
- 2026-12-12 — Foundation and surface implementations are under Astra review; not shipped. Kit verification passed. Focused store and page-evidence tests passed (37); consent renderer tests passed (50); the native window provenance and close package and ordinary notice tests also passed. Next: fix the delete-batch test fixture compile error, then record real-host and CI results.

## Exit evidence

- PR URLs: not recorded.
- Exit tests: pending. Acceptance requires the palette, MNR-T6 and render-count tests and real-host bulk restart of three deployments showing one confirmation and one parent operation with three children.
- Verification not recorded: every surface reading the shared store; removal of the five old `ui-next` confirmation paths; browser server mode and native WKWebView coverage. Real-host proof and CI are pending.
+
+## Dev tools
+
+- A disposable fixture with three ready Deployments was prepared for the real-host bulk restart proof; the proof has not been run.
