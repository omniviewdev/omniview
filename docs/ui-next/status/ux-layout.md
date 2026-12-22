# UX findings 2026-12: focus rings and layout (phase 1 of 2)

Host checkout and the Kubernetes plugin checkout of this task's workspace (the plugin is read only in this phase).

## Goal

Control rings are never clipped; no ring is drawn around a whole region (page tabpanel, view body, table). Lint rules first, a deterministic repo inventory, then the shared primitives fixed. Page-by-page clean-up is phase 2.

## Root cause

- B (rings around regions): every scroll container was made a Tab stop and given its own ring: `ui-next/shell/tabs/PageHost.tsx:297-302` (`tabIndex=0`) + `PageHost.module.css` `.page:focus-visible { outline 2px; offset -2px }`; `ViewFrame.tsx` body `role=region tabIndex=0` + `ViewFrame.module.css` `.body:focus-visible`; `DataTable.tsx:320-322` + `DataTable.module.css:40` `.region:focus-visible` (the region is `height: 100%`, so the ring surrounds the empty area under the rows); `DataView.tsx:181` + `DataView.module.css` `.body[role='region']:focus-visible`. There was no shared contract for "a scroll region", so each part invented its ring.
- A (clipped rings): outward rings (offset 0 to 2 px, so up to 4 px outside the control) sit inside boxes that clip (`overflow` other than visible), and no layout part guaranteed room between the clip edge and the control. The Home case: `ViewFrame` `.body` is `overflow-y: scroll` with `padding-block-start: 0`; `Home.tsx:289` puts `SearchField` (ring offset 0) as the first row of that body, so its ring's top 2 px are outside the body's padding box and clipped. Pages compensate by hand (`Home.module.css:119` negative margin, `DataView .root[data-ov-footless] { height: calc(100% - 12px) }`).

## Design

### The scroll-region primitive: a shared contract, not a wrapper element

`data-ov-scroll-region` on the element that scrolls, with `role="region"` (or `tabpanel`), a label, and `tabIndex={0}` when it is a Tab stop. The kit's `src/styles/base.css` (layer `ov.base`) draws no outline on `[data-ov-scroll-region]:focus-visible`. The owning part keeps `overflow` (each scroller needs a different axis policy: `overflow-x: auto; overflow-y: scroll` for the page and view body, `auto` for the table), keyboard scrolling is the browser's (a focused scroll container scrolls with arrows, Page Up/Down, Home/End, Space), and focus entry stays `focusEntry` (`packages/kit/src/shared/entry.ts`), unchanged.

Why a contract and not a `<ScrollRegion>` part: the four scrollers carry part-specific handlers, refs and roles (PageHost: tabpanel, capture handlers, scroll memory; DataTable: virtualiser ref, scroll state; ViewFrame: offset memory and observers). A wrapper would add an element per region (DataTable is perf-sensitive: T-13, MNR-T15) or need an open prop bag (against closed props). An attribute adds no element, no listener, no layout cost. Lint makes it the only legal way: `layout/region-tab-stop` and `layout/focusable-host` (oxlint) refuse a non-control Tab stop without it; `ov/scroll-region-no-ring` (stylelint) refuses a ring on it.

What a keyboard user sees on a focused scroll region (A14, WCAG 2.4.7). Owner decision: no ring, as VS Code and JetBrains. Kept cues, unchanged: the table's selected row turns to the active selection colour while the region has focus (`.region:focus-within .row[data-ov-selected]`), and arrival focus goes to the first real control through `focusEntry` (search field, selected tab, page entry), so most arrivals land on a control with a ring; the region itself is the fallback. A14 is about controls (buttons, chips, links); a scroll region is not a control and stays a Tab stop. WCAG 2.4.7: a non-control scroll container is focusable only to make keyboard scrolling possible (2.1.1); that the pane has focus is shown by the content responding to the keys, which is the convention of the two reference IDEs. This is an accepted deviation from a strict reading of 2.4.7 for an empty region with no selection, where no cue exists: **owner question 1**. Rejected: handing focus from the region to its first row (rows are not Tab stops in DataTable by design, `DataTable.test.tsx` "rows that are not Tab stops"; changing that is a table keyboard model change, not a layout fix).

### The ring-safe rule: (b) outward rings, a 4 px focus gutter kept by the layout parts

- (a) all rings inset: rejected. It changes the mock geometry of every outward ring (sort button +2, SearchField 0, ChipRow more 1, form controls 0).
- (c) `overflow: clip` + `overflow-clip-margin`: rejected. It applies only to `overflow: clip`, not to scroll containers (the clipping boxes that matter here all scroll), and WebKit support for `overflow-clip-margin` is not established for the WKWebView the native app uses [not verified online in this task].
- (b) chosen. A ring is `2px` wide at offset at most `2px`, so it needs 4 px. The gutter is `var(--ov-spacing-4)` (no new token: the scale has the step; a named `--ov-focus-gutter` would need a manifest change and `generate`, left for the owner, question 2). Layout parts keep it inside their clip: `ViewFrame` body pads 4 at the top (12 at the sides and bottom, as before); the 12 px rhythm above the content is kept by taking 4 from the header row (12 to 8) and from the page host's frame inset (12 to 8). PageHost `.content` pads 12; DataView's body holds a table whose region owns its own cells. Allowed offsets: `-2px`, `0`, `1px`, `2px` (all within the gutter).
- No static clipping rule (lead decision, phase 2). A stylelint rule (`ov/overflow-gutter`, with an allow-list) was tried and retired: CSS alone cannot know whether a clipping box holds an outward ring, so it flagged structural roots and boxes with inset rings (32 of the 51 findings of one slice could only be allow-listed), an annotation tax with no defect behind it. The gutter contract stays for the layout parts; clipping defects are found by the runtime probe.
- The runtime source of truth for defect A is `packages/kit/probes/ring-clip-probe.mjs` (below). Ring geometry against the mock stays pinned by the kit probe (`kit-probe.mjs`) and the strip probe.

### Page layout primitives

No new part in phase 1. `Stack` already has `gap` and `pad` (closed spacing scale), `ViewFrame` owns the inline inset, the scroll region and the gutter, `DataView` owns its footer inset (now `padding-block-end` inside its box instead of `height: calc(100% - 12px)`), PageHost owns the page inset by layout (`document`/`frame`/`pane`). The phase-2 inventory has 14 `ov/page-layout` findings; the patterns they need are a row list that bleeds its hover to the content edge (Home `.rows` -12 px) and density paddings (row-pad). Proposal for phase 2, smallest: a `bleed` prop on `Stack` (`bleed={12}`: the part writes the negative inline margin and the padding that puts text back on the edge, inside the part only). Owner question 3.

## Rules

| Rule | Tool | Where | What |
|---|---|---|---|
| `ov/scroll-region-no-ring` | stylelint (`packages/kit/stylelint/layout.mjs`) | kit + ui-next CSS | an outline on a focus rule whose subject is a scroll region (`[role=region|tabpanel]`, `[data-ov-scroll-region]`, or a class that scrolls in the same file); descendant and `:has()` targets and forced-colours rules excluded |
| `ov/page-layout` | stylelint | `ui-next/**` CSS | negative margin (except visually hidden), `calc(100% - …)` size, literal px padding |
| `ov/focus-ring` | stylelint | kit + ui-next CSS | ring outline not the token (or `--_ring`, `transparent`, `0`/`none`), outline-color outside the ring colours, `outline-width/style` on focus, offset outside `-2px 0 1px 2px`; forced-colours excluded |
| `layout/focusable-host` | oxlint (`scripts/ui-audit/layout.mjs`) | TS/TSX | a literal non-negative `tabIndex` (any branch) on a lowercase host that is not natively interactive, without a widget role, without `data-ov-scroll-region` |
| `layout/region-tab-stop` | oxlint | TS/TSX | `role="region"|"tabpanel"` (any branch) + non-negative `tabIndex` without `data-ov-scroll-region` |

Severity. stylelint: `warning` in `stylelint.config.mjs` (`lint:css` does not fail on warnings). oxlint: registered in `.oxlintrc.json` with both rules `off` (the root `lint:native` runs `--max-warnings 2`); they run on through `scripts/ui-audit/layout.oxlintrc.json` (test, spec, stories, examples, probes off). **Phase 2** flips both oxlint rules to `error` in `.oxlintrc.json` at zero violations, deletes `scripts/ui-audit/layout.oxlintrc.json` (and its use in `layout.test.mjs`, pointing the test at the root config), and makes the three stylelint rules errors (drop `BURN_DOWN`).

Tests (negative controls, rule 28): `scripts/ui-audit/layout.test.mjs` (each fixture line is reported by the rule named for it; with that rule off it is not, and the other rule's lines still are) and `scripts/ui-audit/stylelint-layout.test.mjs` (each case reported by its rule, and only by it; with the rule off the case passes; an accept set for every allowed form). Both run under `pnpm test:ui-policy` (`node --test scripts/ui-audit/*.test.mjs`). Run here: 2 + 15 pass.

## Inventory

`docs/ui-next/status/ux-layout-inventory.json`: `findings[]` of `{ rule, file, line, target, message, slice }`; `file` is relative to the workspace root (`omniview/…` host, `kubernetes/…` plugin); `slice` is the phase-2 group. No triage field: a finding is fixed in phase 2 or its block goes on `GUTTER_ALLOW` with a reason. Total 60, after the retired gutter rule's findings were removed.

```sh
node_modules/.bin/oxlint -c scripts/ui-audit/layout.oxlintrc.json ui-next packages/kit/src ../kubernetes/ui/src
(cd packages/kit && node_modules/.bin/stylelint --config stylelint.config.mjs "src/**/*.css" "../../ui-next/**/*.css")
# plugin CSS: the same plugin with the three layout rules only (its own config governs the rest)
```

| directory | ov/scroll-region-no-ring | ov/page-layout | ov/focus-ring | layout/focusable-host | layout/region-tab-stop | total |
|---|---|---|---|---|---|---|
| kubernetes/ui | 0 | 4 | 4 | 0 | 0 | 8 |
| packages/kit/src | 8 | 0 | 5 | 9 | 2 | 24 |
| ui-next/consent | 2 | 0 | 0 | 4 | 0 | 6 |
| ui-next/graph | 0 | 0 | 0 | 1 | 0 | 1 |
| ui-next/page | 0 | 0 | 1 | 0 | 0 | 1 |
| ui-next/plugins | 1 | 1 | 0 | 1 | 1 | 4 |
| ui-next/shell | 1 | 9 | 2 | 3 | 1 | 16 |
| **total** | 12 | 14 | 12 | 18 | 4 | 60 |

## Ring-clip probe (runtime source of truth for defect A)

`packages/kit/probes/ring-clip-probe.mjs`, registered in `scripts/ci/probe-units/ring-clip.mjs` and the manifest (rule 25). WebKit and Chromium, 1440x900 and 1280x800. Pages: the parts page (`/?screen=parts`, walked one part at a time: WebKit's `focus()` costs 70 ms in the whole page), the Settings window's six pages (in the settings probe's fixture: `/?screen=settings-window` draws nothing until the host shows it), and either the shell host fixture's list page and Home (built run) or the window's first page, Plugins and Credentials (live run, `BASE_URL`, a dev server); `PAGES=name=/path,...` overrides, `PART=<Part>` narrows the parts page. A detail page is not in the set.

Every focusable element is scrolled to the centre, focused after a key press (keyboard modality), and its ring is taken from `outline-width` + `outline-offset`. Assertions: `ring-clip` (ring inside the padding box of every ancestor that clips on that axis, 0.5 px tolerance), `ring-covered` (where another element is topmost at the middle of a ring edge, the pixel there must change when the ring is repainted in another colour; tooltips are hidden while it is read), `scroll-region-ring`, `ring-size` (> 60% of the viewport in both dimensions). Elements with no visible ring, and rings wholly outside a clip, are reported and not failed. An open modal is walked instead of the page, and the run says the page behind it was not walked. A reloaded page is walked again. `REPORT=<file>` writes every instance and one row per (part, example, element path, clipping ancestor or cover, side).

Last full run, against a dev instance while the phase-2 slices were in progress: 14207 focused elements, 191 distinct findings (137 `ring-clip`, 52 `ring-covered`, 2 `ring-size`), all on the parts page and all in both engines; `ux-ring-clip-inventory.json` has the rows with their slice (G1 144, G2 47).

Controls (rule 28), on the parts page with a planted stage, walking only the stage: `clip-zero-gutter` (button in `overflow: hidden; padding: 0`) trips `ring-clip`; `covered-ring` (positioned sibling over the ring's top edge) trips `ring-covered`; `scroll-region-ring` (an inset ring on a planted scroll region) trips `scroll-region-ring`; `huge-ring` (an inset ring at 80% of the viewport) trips `ring-size`. `ASSERTION_OFF=says` must turn each to NOT DETECTED. Each is detected in both engines, and not with `ASSERTION_OFF=says`.

```sh
node packages/kit/probes/ring-clip-probe.mjs                                   # build and probe
BASE_URL=http://127.0.0.1:9245 REPORT=/tmp/ring-clip.json node packages/kit/probes/ring-clip-probe.mjs   # a running instance, no build
NEGATIVE_CONTROL=clip-zero-gutter node packages/kit/probes/ring-clip-probe.mjs; NEGATIVE_CONTROL=clip-zero-gutter ASSERTION_OFF=says node packages/kit/probes/ring-clip-probe.mjs
```

## Primitive fixes (this phase)

- `packages/kit/src/styles/base.css`: the contract rule `[data-ov-scroll-region]:focus-visible { outline: 0 }`.
- `ViewFrame.tsx`: body carries `data-ov-scroll-region`. `ViewFrame.module.css`: `.body:focus-visible` ring deleted; body `padding-block: 4 12` (focus gutter at the top); header row `padding-block-end` 12 to 8.
- `DataTable.tsx`: region carries `data-ov-scroll-region`. `DataTable.module.css`: `.region:focus-visible` deleted. No element, listener, `contain` or row change (T-13, MNR-T15 and the virtualised rows untouched).
- `DataView.tsx`: the body, when it is the region, carries `data-ov-scroll-region`. `DataView.module.css`: ring deleted; `[data-ov-footless]` is `padding-block-end: 12` inside the box instead of `height: calc(100% - 12px)` (same geometry: the root is `box-sizing: border-box; height: 100%`).
- `PageHost.tsx`: the page region carries `data-ov-scroll-region`. `PageHost.module.css`: `.page:focus-visible` deleted; frame layout `.content` and the staged frame layer pad 8 at the top (the frame body adds the last 4).
- `Shell.module.css`: the quiet-arrival rule `.island [role='tabpanel'][data-shell-arrival-focus]:focus-visible` deleted: no ring exists for it to quiet.
- Home search: fixed by the ViewFrame gutter (4 px above the field inside the body's clip; 12 at the sides). By reading: the field's ring (2 px at offset 0) now lies in the body's padding box on every side.
- After these, by reading: no ring on the page tabpanel, the ViewFrame body, the DataTable region or the DataView body. F6 cycling (`useRegionKeys.ts`) and arrival (`pageFocus.ts`, `focusEntry`) are unchanged: they focus elements, the attribute only removes the outline.

Obsolete code left for its owner (outside this task's files): `ui-next/shell/palette/focus.ts` `ARRIVAL_FOCUS` / `quietArrival` exists only to silence the tabpanel ring and is now dead behaviour; delete it with its tests in phase 2.

## Files changed

`packages/kit/stylelint/layout.mjs` (new), `packages/kit/stylelint.config.mjs`, `scripts/ui-audit/layout.mjs` (new), `scripts/ui-audit/layout.oxlintrc.json` (new, phase-1 only), `scripts/ui-audit/layout.test.mjs` (new), `scripts/ui-audit/stylelint-layout.test.mjs` (new), `.oxlintrc.json`, `packages/kit/src/styles/base.css`, `packages/kit/src/components/ViewFrame/ViewFrame.{tsx,module.css,test.tsx}`, `packages/kit/src/components/DataTable/DataTable.{tsx,module.css,test.tsx}`, `packages/kit/src/components/DataView/DataView.{tsx,module.css,test.tsx}`, `ui-next/shell/tabs/PageHost.{tsx,module.css,test.tsx}`, `ui-next/shell/Shell.module.css`, `.agents/skills/omniview-ui-implementation/SKILL.md`, `docs/ui-next/AGENTS.md`, this file, the inventory JSON.

Tests added: the two rule suites above; contract assertions (red before the fix) in `ViewFrame.test.tsx`, `DataTable.test.tsx`, `DataView.test.tsx`, `PageHost.test.tsx` (the region carries `data-ov-scroll-region`).

## Verify (orchestrator)

- `node --test scripts/ui-audit/*.test.mjs`; `pnpm lint` (oxlint rules are off in the root config; stylelint layout rules are warnings); kit `verify`; root `pnpm test`; both tsc projects.
- Generators: none required (no `src/index.ts` or token change). `api:update` only if the API report includes base.css (it should not).
- Probes with `FONT_DELAY_MS=40`: kit, shell, strip, detail. Expected geometry: unchanged for a ViewFrame with a header in the page host's frame layout (8 + 4 = 12). Changed by +4 px (content lower): a ViewFrame with `tabs` (the header keeps 2 px, the body adds 4), and a ViewFrame outside the page host's frame layout with no chrome. If the detail probe pins the tab panel's top, either accept +4 (mock reference moves) or take 4 from the strip's bottom air: owner question 4.
- Screenshots (both engines): Home with the search field focused by keyboard (ring whole on four sides); a list page with the table region focused (no ring around the table; the selected row in the active colour); a ViewFrame page body focused by Tab (no ring); F6 into the island (no ring); a palette arrival onto an open tab (no ring, Tab order kept).

## Phase-2 slices (disjoint)

Fix patterns: `scroll-region-no-ring` / `region-tab-stop` add `data-ov-scroll-region` and delete the ring; `focusable-host` give a scroll box the contract, a row its widget role, and a tooltip span a kit tip-target part (G1 builds it; G2 to G4 adopt it after); `page-layout` move the inset into a part; `focus-ring` the token and an allowed offset. Each slice runs the ring-clip probe on its pages before and after.

### G1 (8 findings)

- `packages/kit/src/components/Badge/Badge.tsx` (1)
- `packages/kit/src/components/ChoiceCards/ChoiceCards.module.css` (1)
- `packages/kit/src/components/CodeEditor/EditorStatus.tsx` (1)
- `packages/kit/src/components/CodeEditor/Presentation.module.css` (1)
- `packages/kit/src/components/GraphCanvas/GraphCanvas.tsx` (1)
- `packages/kit/src/components/InspectorPanel/InspectorPanel.module.css` (1)
- `packages/kit/src/components/InspectorPanel/InspectorPanel.tsx` (1)
- `packages/kit/src/components/LogView/LogView.module.css` (1)

### G2 (16 findings)

- `packages/kit/src/components/Markdown/Markdown.module.css` (1)
- `packages/kit/src/components/Markdown/MarkdownContent.tsx` (2)
- `packages/kit/src/components/Matrix/Matrix.module.css` (2)
- `packages/kit/src/components/Matrix/Matrix.tsx` (2)
- `packages/kit/src/components/PagedPicker/PagedPicker.module.css` (2)
- `packages/kit/src/components/SensitiveValue/SensitiveValue.module.css` (1)
- `packages/kit/src/components/StaleIndicator/StaleIndicator.tsx` (1)
- `packages/kit/src/components/StatusSummary/StatusSummary.tsx` (1)
- `packages/kit/src/components/Tabs/Tabs.tsx` (1)
- `packages/kit/src/components/TimelineList/TimelineList.module.css` (3)

### G3 (16 findings)

- `ui-next/shell/credentials-page/Revocations.tsx` (1)
- `ui-next/shell/notices/Centre.module.css` (1)
- `ui-next/shell/notices/Toasts.module.css` (2)
- `ui-next/shell/panel/Header.module.css` (1)
- `ui-next/shell/panel/operations/Operations.module.css` (1)
- `ui-next/shell/panel/ports/PortsBody.module.css` (2)
- `ui-next/shell/panel/terminal/find/FindBar.module.css` (1)
- `ui-next/shell/report/view/PreviewSheet.tsx` (1)
- `ui-next/shell/settings/themes/CustomizeThemes.tsx` (1)
- `ui-next/shell/settings/view/GraphHistoryConnections.tsx` (1)
- `ui-next/shell/settings/view/SettingRow.module.css` (1)
- `ui-next/shell/tabs/TabStrip.module.css` (3)

### G4 (20 findings)

- `kubernetes/ui/src/certs/certs.module.css` (3)
- `kubernetes/ui/src/kinds/detail/editor/WorkloadEditor.module.css` (1)
- `kubernetes/ui/src/landing/landing.module.css` (1)
- `kubernetes/ui/src/podspec/tab/sections/sections.module.css` (2)
- `kubernetes/ui/src/podspec/tab/tab.module.css` (1)
- `ui-next/consent/ActionConfirm.module.css` (2)
- `ui-next/consent/ActionConfirm.tsx` (4)
- `ui-next/graph/view/ActionRuns.tsx` (1)
- `ui-next/page/FilterListToolbar.module.css` (1)
- `ui-next/plugins/host/Home.module.css` (1)
- `ui-next/plugins/host/SlotOverlay.module.css` (1)
- `ui-next/plugins/host/SlotOverlay.tsx` (2)

## Decisions (owner, via the lead)

1. An empty scroll region with no selection keeps no focus cue.
2. No gutter token alias: the gutter is `var(--ov-spacing-4)`.
3. `Stack` `bleed` only if phase 2 needs it.
4. The 4 px ViewFrame shift (with tabs) is judged visually by the lead.

## Backend catalog

None.

## Dev tools

Inventory generator: a throwaway Node script (stylelint Node API with the shipped config for kit and ui-next, the layout rules only for plugin CSS; oxlint JSON with `layout.oxlintrc.json`), adding `slice` per finding. Not committed; the commands above reproduce the findings. The ring-clip probe (above).

## Log

- 2026-12-21: rules, tests, inventory (246), primitives fixed, skill section.
- 2026-12-21: gutter rule made decidable (padding or allow-list, no comments), inventory 187, ring-clip probe and its four controls registered; rule tests 21 pass. Next: the lead runs the probe; phase 2 by slice.
- 2026-12-21: `ov/overflow-gutter` and its allow-list retired (lead); inventory 60; clipping is judged by the ring-clip probe.
