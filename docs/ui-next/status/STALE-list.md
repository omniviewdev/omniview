# Status: STALE-list (a stale list keeps its rows and its layout, and says so with a mark)

- Agents: Main; StaleReview and FinalVisualReview (static reviews); LiveEvidence (live shots); StaleFixups (the fixes); WkperfGate (the wkperf split).
- Host worktree `~/Repos/omniviewdev/workspaces/stale-data-20261207/omniview`, branch `fix/list-stale-data-indicator` (base `fbd850768`, on `main`).
- Plugin worktree `.../stale-data-20261207/kubernetes`, branch `fix/ui-next-stale-data` (base `origin/feature/ui-next`). The host and the plugin changes merge together.
- Split out of this branch (rules 11 and 13): the runtime catalog cache, branch `perf/runtime-catalog-cache`, worktree `.../stale-data-20261207/omniview-catalog` (off `origin/main`); the wkperf probe, branch `feat/ui-next-wkperf`.
- PR: none yet; nothing is pushed.
- Environment: macOS arm64, the load lab (`kind-omniview-load-lab`: 1,029 Pods, about 1,002 ReplicaSets, 2 DaemonSets, no StatefulSets), the new UI in browser server mode, omp's headless WebKit at 1440 x 900 and 1280 x 800 (rule 21).

## Goal

A list whose reply is stale (the live feed opening again after a Refresh or a reconnect, a read that failed after rows) keeps its rows and its layout instead of a failure banner. Nothing may be done to the rows (the selection column and the header commands stay in place, unavailable). After a grace (`STALE_GRACE_MS`, 10 s) the header shows the kit's `StaleIndicator`: the warning glyph alone, beside Refresh, whose tooltip says what is on screen and what to do. Refresh stays the person's: only their own refresh under way holds it.

## Decisions and errata

- **E13 (owner decision, 2026-12-07):** the mock and ch17 K18.3 say a stale list says `Stale` in the footer. The page says it with an indicator that draws no text, after the grace, so that a change of page or a Refresh does not flash it; the footer keeps its count (`N loaded`). Recorded in `slices/1a-pods-list.md`, 1.4 (the states row) and 1.5 (E13).
- **A failed read with rows:** the footer says `Load failed` (1a-pods-list.md 1.4, "Failure with rows"), not the runtime's sentence. The spec adds "with Retry"; the kit's `CollectionFooter` `status` is a text and a busy flag with no action, so Refresh is the retry. A Retry in the footer needs an action slot in the kit: not built.
- **Replies that show no rows:** a stale reply that shows none (a filter that matches nothing among the loaded rows) stays the empty state, with the mark; `retained` needs a reply, not rows. A stale reply with a failure and no rows stays the failure as the page's body, with Retry; no mark beside it.
- **An empty collection:** the plugin gives a new scope to an empty reply of a new view generation (pinned by `useKindRows.test.tsx`, "uses a new scope for an unproved empty generation but keeps proof across live member removal"), so after a Refresh nothing is received: the page draws a skeleton, then the failure as the body, and Refresh asks again throughout. Keeping the old empty reply across a generation would be a plugin authority decision: not taken here.
- **Lane mode:** `PageHeader` decides it without the mark, so a Refresh never moves the header's lane at a narrow width; where the lane is full the mark takes its 28 px from the title.

## Log

- 2026-12-07 13:27 to 13:28: `ab61ceb78` (kit `StaleIndicator` and the header's `stale`), `aa8e38710` (the page keeps stale rows and shows the mark after a grace); plugin `47788f41` (a stale list keeps its last rows).
- 14:30 to 14:31: the first review's fixes: `61d38d8f1` (kit: `DataTableSelection.disabledReason`; the mark holds the commands, counts the lane and hands the focus on), `35dc81c8a` (page: Refresh never held by a stale list, no mark without rows, announced, scroll kept); plugin `18244601` (a stale list never reports refreshing; the certified epoch is compared and published as the ledger holds it).
- 15:12: the final review's fixes: `1bcea4830` (kit: lane mode, the mark's focus ring radius, one hover convention for the selection checkbox), `c8789d3f1` (page: a stale reply with no rows to show keeps its state and Refresh, `Load failed`); plugin `0faf4ac3` (tests: an empty stale reply, and a failed read with no rows is the failure). The catalog commits moved to `perf/runtime-catalog-cache` (`58be2945c`, `7e0a93bef`, `49e105a86`).
- 15:14 to 15:32: the live check below; E13 recorded here.
- Next: the pull requests, the catalog branch first; the host and plugin branches together. Blocker: none.

## Live check (`evidence/final/d1` to `d5`, `e1` to `e5`, `f1` to `f3`; earlier shots `a*` to `c2`, `x1`)

Pods, 1,029 rows, `docker pause` of the control plane, then Refresh:

| After Refresh | Page |
|---|---|
| 0 to 0.5 s | rows kept; Refresh held while the person's own refresh is under way; selection checkboxes unavailable |
| from 1 s | Refresh enabled; no banner; footer `1,029 Pods loaded` |
| 10.3 s | the mark, 28 px, beside Refresh with an 8 px gap (x 1359 and 1395 at 1440 x 900, x 1199 and 1235 at 1280 x 800); at rest `d1` and `d3`, focused with its tooltip and a rounded ring `d2` and `d4` |
| some tens of seconds (not timed) | footer `1,029 Pods loaded` and `Load failed`, the mark and the rows still there, Refresh enabled (`f3`) |

Unpaused and Refresh pressed (`d5`): the rows were a skeleton at 3.5 to 5.1 s (earlier samples were not kept), then the first 256 rows, then all 1,029 at 7.1 s; the mark and the dimmed checkboxes were gone.

A search that matches nothing, then the same pause and Refresh (`f1`, `f2`): `No matches among loaded Pods`, footer `Refreshing Pods` then `0 shown · 1,029 loaded`, Refresh enabled from 1 s, the mark at 10.1 s, at both viewports.

StatefulSets, an empty kind: a Refresh on a healthy cluster drew a skeleton for about 1.2 s (12 of 38 samples at 100 ms) and `No StatefulSets` again, with Refresh held 0.7 s and no mark (`e1`). With the control plane paused: the skeleton with Refresh enabled from 1 s, then the failure as the body, with its Retry, at 30.2 s after the first Refresh and at 9 s after the second; no mark (`e2` to `e5`).

## Verified

- Kit `verify` exit 0 (177 files, 4,556 tests, `api:check` OK); host `vitest ui-next/page` (17 files, 424 tests); kit `vitest` on `StaleIndicator`, `PageHeader` and `DataTable` (280 tests); `tsc -p tsconfig.app.json` and `-p tsconfig.test.json`; the kit's typecheck; `eslint ui-next packages/kit --report-unused-disable-directives`; `lint:ui-policy`; `node --test scripts/react-compiler.test.mjs` (13 tests).
- Plugin: `source.test.ts` and `state.test.ts` (64 tests); `src/kinds` as a whole before those two files changed (4,473 tests); `tsc --noEmit` and eslint on the touched files.
- Catalog branch: runtime `vitest run src/hooks/resource` (7 files, 163 tests); the runtime's `tsc -p tsconfig.app.json` and `-p tsconfig.json`; the root `tsc -p tsconfig.app.json` and `-p tsconfig.test.json` after `task packages`.
- jsdom bench, 1,000-row filter list, medians of 7, three runs (`evidence/render-bench-jsdom-fixups.log`): a stale cycle 3.2 to 4.1 ms and 3 commits before, 0.5 to 0.7 ms and 2 commits after; mount 3.1 to 3.6 ms before, 2.7 to 4.2 ms after; a steady rerender 0.15 to 0.17 ms before, 0.14 to 0.17 ms after.

## Not verified

- The native WKWebView and Chromium (rule 8); a linked plugin dev server.
- The plugin's vendored contract (`ui/src/contract/definition.ts`) lacks the new `access` documentation until `hack/vendor-host.sh` is run from a merged host commit.
- Rule 5 (the red test first) was not followed: the tests landed with their fixes. The full root `pnpm test` and `pnpm lint`, CI and CodeRabbit (rules 16 and 17) were not run: no PR yet.
- The Refresh after a long stale period passes through a skeleton (`d5`) instead of keeping the rows; not compared with the base, not investigated.

## Dev tools

- jsdom bench: a temporary test mounted `ListPage` from the base commit and from the working tree with a 1,000-row filter list and timed a mount, 20 steady rerenders and 10 readable, stale, readable cycles; deleted. Results in `evidence/render-bench-jsdom*.log`.
- Live recipe: `hack/package.sh 0.0.0-stale darwin_arm64` in the plugin; `OMNIVIEW_UI=next task build:server` in the host (then `git checkout -- dist/.gitkeep ui/providers/monaco/yaml.worker.bundle.js`); the plugin tarball unpacked to `$HOME/.omniview-<channel>/plugins/kubernetes`; `Omniview-server` run with `HOME`, `OMNIVIEW_CHANNEL`, `KUBECONFIG`, `WAILS_SERVER_HOST` and `WAILS_SERVER_PORT`; the load lab started with `docker start $(docker ps -a --format '{{.Names}}' | grep '^omniview-load-lab-')`, the cluster frozen with `docker pause omniview-load-lab-control-plane`; driven with omp's headless WebKit. Unpause and `docker stop` every `omniview-load-lab-*` container afterwards.
