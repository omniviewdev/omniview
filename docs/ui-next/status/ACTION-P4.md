# ACTION-P4 — Action surfaces

**Goal:** Move `ui-next` action surfaces onto one host action store and run path. Keep confirmation in the isolated native consent window. Route host delete through the same path and link operation retries to the original attempt.

**Host worktree:** `/Users/joshuapare/Repos/omniviewdev/worktrees/action-model/omniview`  
**Integration branch:** `action-model/p4`  
**Original baseline:** `3d6c34df1` (`Pin the Pods cluster check to the native action runtime (#1087)`), observed as HEAD at start.

## PR plan

The foundation branch, `action-model/p4-foundation`, was published first. Row menus, page headers, command palette, bulk selection, Problems Fix, operations and retry, chords, extension menus, and host delete remain separate surface PRs in the plan.

## Progress

- 2026-12-12 — Recorded the worktree, branch, baseline and PR plan.
- 2026-12-12 — Foundation and surface implementations under Astra review; not shipped. Kit verification passed. Focused store and page-evidence tests passed (37); consent renderer tests passed (50); the native window provenance and close package and ordinary notice tests also passed. Next: fix the delete-batch test fixture compile error and record real-host and CI results.
- 2026-12-12 — Fixed the delete-batch test fixture compile error. The real browser server-mode proof passed all 11 checkpoints at both 1440×900 and 1280×800, including selection, shortcut opt-in, and refusal without a native consent presenter. Operations reported three skipped and zero changes. Next: native live approval and CI.
- 2026-12-12 — 100 feed updates caused zero list cell or data renders and zero reads. Warm 1,000-row jsdom p95 was 3.49 ms; the slowest query on the 10,000-item palette had a p95 of 1.79 ms. The 5,000-row 16 ms gate and popup gates passed. Kit (6,372 tests), providers (630 tests), and targeted gRPC transport tests passed.

- 2026-12-12 — Real native WKWebView proof passed through scoped accessibility controls on `checkout/cart-api`, `checkout/payment-gateway`, and `monitoring/alertmanager`. Canceling the native approval left all three Deployments at generation 1 and recorded three skipped. A new run opened one native consent window listing exactly those three targets. Allowing once produced one parent operation labeled “3 targets · 3 succeeded” and three successful child operations. All three Deployments reached generation 2, all rollouts succeeded, and the selection checkboxes cleared. Denying native `@host/delete` for `checkout/cart-api` deleted nothing. Next: record CI and remaining phase exit evidence.

## Exit evidence

- PR URLs: not recorded.
- Real-host bulk restart exit test: passed in native WKWebView. Browser server mode verified refusal without a native presenter, not mutation.
- Phase exit: pending. Complete palette, MNR-T6 and render-count exit results, full surface cutover, removal of the five old `ui-next` confirmation paths, and CI results are not recorded.

## Dev tools

- A disposable fixture with three ready Deployments supported the browser server-mode refusal and native WKWebView proofs.
