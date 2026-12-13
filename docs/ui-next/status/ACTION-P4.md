# ACTION-P4 — Action surfaces

**Goal:** Move `ui-next` action surfaces onto one host action store and run path. Keep confirmation in the isolated native consent window. Route host delete through the same path and link operation retries to the original attempt.

**Integration branch:** `action-model/p4`  
**Original baseline:** `3d6c34df1` (`Pin the Pods cluster check to the native action runtime (#1087)`), observed as HEAD at start.

## Pull requests

- Merged: [#1088 foundation](https://github.com/omniviewdev/omniview/pull/1088), [#1089 row menus](https://github.com/omniviewdev/omniview/pull/1089), [#1090 headers](https://github.com/omniviewdev/omniview/pull/1090), [#1091 palette](https://github.com/omniviewdev/omniview/pull/1091), [#1092 bulk](https://github.com/omniviewdev/omniview/pull/1092), [#1093 native delete](https://github.com/omniviewdev/omniview/pull/1093), [#1094 extensions](https://github.com/omniviewdev/omniview/pull/1094), [#1095 Operations](https://github.com/omniviewdev/omniview/pull/1095), [#1096 Problems](https://github.com/omniviewdev/omniview/pull/1096), [#1097 shortcuts](https://github.com/omniviewdev/omniview/pull/1097).
- Merged: [#1098 Stop and scroll](https://github.com/omniviewdev/omniview/pull/1098) and [Kubernetes provider #389](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/389) (`e4f9c6e36d893167cc5c863304318f897c3ccc8e`).

## Progress

- 2026-12-12 — Recorded the integration branch and baseline.
- 2026-12-12 — Focused store and page-evidence tests passed (37); consent renderer tests passed (50); the native window provenance and close package and ordinary notice tests also passed.
- 2026-12-12 — Fixed the delete-batch test fixture compile error. The real browser server-mode proof passed all 12 checkpoints at both 1440×900 and 1280×800, including selection, shortcut opt-in, and refusal without a native consent presenter. It also dispatched a palette action from a clicked plain cell at one size and from a focused name link at the other. The refused batch reported three skipped and zero changes.
- 2026-12-12 — 100 feed updates caused zero list cell or data renders and zero reads. Warm 1,000-row jsdom p95 was 3.49 ms; the slowest query on the 10,000-item palette had a p95 of 1.79 ms. The 5,000-row 16 ms gate and popup gates passed. Kit (6,375 tests), providers (630 tests), and targeted gRPC transport tests passed.
- 2026-12-12 — Real native WKWebView proof passed through scoped accessibility controls on `checkout/cart-api`, `checkout/payment-gateway`, and `monitoring/alertmanager`. Canceling the native approval left all three Deployments at generation 1 and recorded three skipped. A new run opened one native consent window listing exactly those three targets. Allowing once produced one parent operation labeled “3 targets · 3 succeeded” and three successful child operations. All three Deployments reached generation 2, all rollouts succeeded, and the selection checkboxes cleared. Denying native `@host/delete` for `checkout/cart-api` deleted nothing.
- 2026-12-12 — All P4 surfaces cut over to the shared action path; the five old `ui-next` confirmation paths are gone. Palette and MNR-T6 exit checks passed.
- 2026-12-13 — Canceling a native drain at 10 of 30 tracked it as Canceled; already accepted evictions were not reversed.
- 2026-12-13 — On 1,000 rows in Chromium and WebKit, 10 popup opens per engine and scrolling triggered no action calls or target lookups. Intentional hover prefetched. The 440px native confirmation layout passed in both engines and both renderers.
- 2026-12-13 — Approved deletion of a pinned, UID-matched disposable Deployment in native Wails. The Deployment disappeared from Kubernetes, the parent and child operations succeeded, and `scale-demo` remained intact.
- 2026-12-13 — Stop and scroll and the Kubernetes provider PR merged. The provider passed 633 targeted tests and 86 overlapping workload/detail tests, plus UI, lint, build, and race checks.

## Exit evidence

- Real-host bulk restart exit test: passed in native WKWebView. Browser server mode verified refusal without a native presenter, not mutation.
- Final host pin: this change pins the host to the merged Kubernetes provider revision.

## Dev tools

- A disposable fixture with three ready Deployments supported the browser server-mode refusal and native WKWebView proofs.
