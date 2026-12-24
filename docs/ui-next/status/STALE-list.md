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
- **A source that gave up reconnecting:** the host says RESET_REQUIRED both when a source stops reconnecting (continuity lost: its view keeps its members) and when a binding retires (the members retire with it); `TestSourceCoordinatorReopenLimit` pins the code, so the plugin tells them apart by the members. A RESET_REQUIRED of a source's status, or of the refetch that echoes it, is a refusal (the rows refused, the target admitted anew) only when the view holds no member; with members the rows stay, stale, in the same context and epoch. The target, the catalog and the first page read it as before.

## Log

- 2026-12-07 13:27 to 13:28: `ab61ceb78` (kit `StaleIndicator` and the header's `stale`), `aa8e38710` (the page keeps stale rows and shows the mark after a grace); plugin `47788f41` (a stale list keeps its last rows).
- 14:30 to 14:31: the first review's fixes: `61d38d8f1` (kit: `DataTableSelection.disabledReason`; the mark holds the commands, counts the lane and hands the focus on), `35dc81c8a` (page: Refresh never held by a stale list, no mark without rows, announced, scroll kept); plugin `18244601` (a stale list never reports refreshing; the certified epoch is compared and published as the ledger holds it).
- 15:12: the final review's fixes: `1bcea4830` (kit: lane mode, the mark's focus ring radius, one hover convention for the selection checkbox), `c8789d3f1` (page: a stale reply with no rows to show keeps its state and Refresh, `Load failed`); plugin `0faf4ac3` (tests: an empty stale reply, and a failed read with no rows is the failure). The catalog commits moved to `perf/runtime-catalog-cache` (`58be2945c`, `7e0a93bef`, `49e105a86`).
- 15:14 to 15:32: the live check below; E13 recorded here.
- 15:36 to 16:34: the recovery that dropped the rows to a skeleton (`d5`) read from the hook's inputs: the feed gave up reconnecting after about 110 s and the plugin took that for a retired binding; plugin `745fc085d`; live check of the recovery below.
- Next: the pull requests, the catalog branch first; the host and plugin branches together. Blocker: none.

## Live check (`evidence/final/d1` to `d5`, `e1` to `e5`, `f1` to `f3`; earlier shots `a*` to `c2`, `x1`)

Pods, 1,029 rows, `docker pause` of the control plane, then Refresh:

| After Refresh | Page |
|---|---|
| 0 to 0.5 s | rows kept; Refresh held while the person's own refresh is under way; selection checkboxes unavailable |
| from 1 s | Refresh enabled; no banner; footer `1,029 Pods loaded` |
| 10.3 s | the mark, 28 px, beside Refresh with an 8 px gap (x 1359 and 1395 at 1440 x 900, x 1199 and 1235 at 1280 x 800); at rest `d1` and `d3`, focused with its tooltip and a rounded ring `d2` and `d4` |
| some tens of seconds (not timed) | footer `1,029 Pods loaded` and `Load failed`, the mark and the rows still there, Refresh enabled (`f3`) |

Unpaused and Refresh pressed after a long pause (`d5`): the rows were a skeleton at 3.5 to 5.1 s (earlier samples were not kept), then the first 256 rows, then all 1,029 at 7.1 s; the mark and the dimmed checkboxes were gone. It was not the Refresh: see the recovery below.

A search that matches nothing, then the same pause and Refresh (`f1`, `f2`): `No matches among loaded Pods`, footer `Refreshing Pods` then `0 shown · 1,029 loaded`, Refresh enabled from 1 s, the mark at 10.1 s, at both viewports.

StatefulSets, an empty kind: a Refresh on a healthy cluster drew a skeleton for about 1.2 s (12 of 38 samples at 100 ms) and `No StatefulSets` again, with Refresh held 0.7 s and no mark (`e1`). With the control plane paused: the skeleton with Refresh enabled from 1 s, then the failure as the body, with its Retry, at 30.2 s after the first Refresh and at 9 s after the second; no mark (`e2` to `e5`).

Recovery from a long outage, the control plane paused and nothing pressed (`g1` to `g6`, `g-recovery-timeline.txt`, `recovery-notes.md`): at 50 s the feed lost continuity (stale, rows kept), reconnected three times, and at 102 s gave up (`failed`, RESET_REQUIRED, "Source reconnect limit reached."). Before the fix the plugin refused the 1,029 rows the view still held at that moment (the failure as the body), and the Refresh after it admitted the target anew: a skeleton, the first 256 rows, the whole set. With the fix the rows stay: `1,029 Pods loaded` and `Load failed`, the mark, Refresh enabled. A Refresh while paused, one 3 s after the unpause and one more once the lab answered again (it did not for about 150 s: the machine's load average was 76 to 83) kept them, and the last made the list current 3.1 s later. From the pause on, the page never drew fewer than 41 rendered rows, a skeleton or the failure body.

## Verified

- Kit `verify` exit 0 (177 files, 4,556 tests, `api:check` OK); host `vitest ui-next/page` (17 files, 424 tests); kit `vitest` on `StaleIndicator`, `PageHeader` and `DataTable` (280 tests); `tsc -p tsconfig.app.json` and `-p tsconfig.test.json`; the kit's typecheck; `eslint ui-next packages/kit --report-unused-disable-directives`; `lint:ui-policy`; `node --test scripts/react-compiler.test.mjs` (13 tests).
- Plugin: `src/kinds` as a whole after the recovery fix (103 files, 4,477 tests), `tsc --noEmit` and eslint on the touched files; the two test files of the previous round, `source.test.ts` and `state.test.ts` (64 tests).
- Catalog branch: runtime `vitest run src/hooks/resource` (7 files, 163 tests); the runtime's `tsc -p tsconfig.app.json` and `-p tsconfig.json`; the root `tsc -p tsconfig.app.json` and `-p tsconfig.test.json` after `task packages`.
- jsdom bench, 1,000-row filter list, medians of 7, three runs (`evidence/render-bench-jsdom-fixups.log`): a stale cycle 3.2 to 4.1 ms and 3 commits before, 0.5 to 0.7 ms and 2 commits after; mount 3.1 to 3.6 ms before, 2.7 to 4.2 ms after; a steady rerender 0.15 to 0.17 ms before, 0.14 to 0.17 ms after.

## Not verified

- The native WKWebView and Chromium (rule 8); a linked plugin dev server.
- The plugin's vendored contract (`ui/src/contract/definition.ts`) lacks the new `access` documentation until `hack/vendor-host.sh` is run from a merged host commit.
- Rule 5 (the red test first) was not followed: the tests landed with their fixes. The full root `pnpm test` and `pnpm lint`, CI and CodeRabbit (rules 16 and 17) were not run: no PR yet.
- A binding the host retires (its members retired with it) was not provoked live; `useKindRows.test.tsx` pins that a RESET_REQUIRED with no member left is still a refusal, and that Refresh admits the target anew. The plugin build of the live recovery runs carried a read-only trace line of the hook's inputs, which is not committed.

## Dev tools

- jsdom bench: a temporary test mounted `ListPage` from the base commit and from the working tree with a 1,000-row filter list and timed a mount, 20 steady rerenders and 10 readable, stale, readable cycles; deleted. Results in `evidence/render-bench-jsdom*.log`.
- Live recipe: `hack/package.sh 0.0.0-stale darwin_arm64` in the plugin; `OMNIVIEW_UI=next task build:server` in the host (then `git checkout -- dist/.gitkeep ui/providers/monaco/yaml.worker.bundle.js`); the plugin tarball unpacked to `$HOME/.omniview-<channel>/plugins/kubernetes`; `Omniview-server` run with `HOME`, `OMNIVIEW_CHANNEL`, `KUBECONFIG`, `WAILS_SERVER_HOST` and `WAILS_SERVER_PORT`; the load lab started with `docker start $(docker ps -a --format '{{.Names}}' | grep '^omniview-load-lab-')`, the cluster frozen with `docker pause omniview-load-lab-control-plane`; driven with omp's headless WebKit. Unpause and `docker stop` every `omniview-load-lab-*` container afterwards.
