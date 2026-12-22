# UX findings 2026-12: focus rings and layout

Host checkout and the Kubernetes plugin checkout of this task's workspace.

## Goal

Control rings are never clipped; no ring is drawn around a whole region (page tabpanel, view body, table). Static lint rules gate the sources; the ring-clip probe judges clipping and covers at run time.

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
- (b) chosen. A ring is `2px` wide at offset at most `2px`, so it needs 4 px. The gutter is `var(--ov-spacing-4)` (no new token: the scale has the step; a named `--ov-focus-gutter` would need a manifest change and `generate`, left for the owner, question 2). Layout parts keep it inside their clip: `ViewFrame` body pads 4 at the top (12 at the sides and bottom, as before); under a header the 12 px rhythm above the content is kept by taking 4 from the header row (12 to 8). Under a tab strip, or with no chrome, nothing above gives the 4 up, so the body starts 4 px higher (negative margin), and a scrolled body under a strip is clipped at the chrome's edge (`clip-path`). PageHost `.content` pads 12, a frame's too. DataView's body holds a table whose region owns its own cells; with cards, in every state, it takes the gutter and gives it back as margin. Allowed offsets: `-2px`, `0`, `1px`, `2px` (all within the gutter).
- No static clipping rule (lead decision, phase 2). A stylelint rule (`ov/overflow-gutter`, with an allow-list) was tried and retired: CSS alone cannot know whether a clipping box holds an outward ring, so it flagged structural roots and boxes with inset rings (32 of the 51 findings of one slice could only be allow-listed), an annotation tax with no defect behind it. The gutter contract stays for the layout parts; clipping defects are found by the runtime probe.
- The runtime source of truth for defect A is `packages/kit/probes/ring-clip-probe.mjs` (below). Ring geometry against the mock stays pinned by the kit probe (`kit-probe.mjs`) and the strip probe.

### Page layout primitives

`Stack` has `gap`, `pad` and `bleed` (rows whose own padding carries the content edge), `ViewFrame` owns the inline inset, the scroll region and the gutter, `DataView` owns its footer inset, PageHost owns the page inset by layout (`document`/`frame`/`pane`).

## Rules

| Rule | Tool | Where | What |
|---|---|---|---|
| `ov/scroll-region-no-ring` | stylelint (`packages/kit/stylelint/layout.mjs`) | kit + ui-next CSS | an outline on a focus rule whose subject is a scroll region (`[role=region|tabpanel]`, `[data-ov-scroll-region]`, or a class that scrolls in the same file); descendant and `:has()` targets and forced-colours rules excluded |
| `ov/page-layout` | stylelint | `ui-next/**` CSS | negative margin (except visually hidden), `calc(100% - …)` size, literal px padding |
| `ov/focus-ring` | stylelint | kit + ui-next CSS | ring outline not the token (or `--_ring`, `transparent`, `0`/`none`), outline-color outside the ring colours, `outline-width/style` on focus, offset outside `-2px 0 1px 2px`; forced-colours excluded |
| `layout/focusable-host` | oxlint (`scripts/ui-audit/layout.mjs`) | TS/TSX | a literal non-negative `tabIndex` (any branch) on a lowercase host that is not natively interactive, without a widget role, without `data-ov-scroll-region` |
| `layout/region-tab-stop` | oxlint | TS/TSX | `role="region"|"tabpanel"` (any branch) + non-negative `tabIndex` without `data-ov-scroll-region` |

All five rules are errors.

- stylelint: `packages/kit/stylelint.config.mjs`, run by `pnpm lint:css` (part of `pnpm lint`).
- oxlint: `.oxlintrc.json`, on for `ui-next/**` and `packages/kit/src/**`, run by `pnpm lint:native` (part of `pnpm lint`). Off in tests, specs, stories, `*.examples.*`, `__tests__` and probes, as the `webkit/*` rules are: an example's stage is not product UI. The stylelint rules do read example stylesheets; the probe walks the rendered examples.

No static rule judges clipping: the ring-clip probe does.

Rule tests (`pnpm test:ui-policy`): `scripts/ui-audit/layout.test.mjs` and `scripts/ui-audit/stylelint-layout.test.mjs`. Each rule has a negative control: with the rule off, its cases pass.

```sh
node_modules/.bin/oxlint --max-warnings 2 ui-next packages
(cd packages/kit && node_modules/.bin/stylelint --config stylelint.config.mjs "src/**/*.css" "../../ui-next/**/*.css")
node --test scripts/ui-audit/*.test.mjs
```

## Inventory

`docs/ui-next/status/ux-layout-inventory.json`: 0 findings for the five rules (host and Kubernetes plugin).

## Kubernetes plugin (proposal, not implemented)

The plugin (`kubernetes/ui`) is not gated. Its `lint` runs oxlint and `lint-compat` only: no stylelint dependency. The kit package does not export the stylelint plugin or the oxlint plugin, and the vendored kit tarball does not ship them. A path into the host checkout would not resolve in the plugin's own CI. So adoption is not a config-only change. To adopt:

1. The kit ships `stylelint/layout.mjs` and `scripts/ui-audit/layout.mjs` in its package and exports both (`@omniviewdev/kit/stylelint`, `@omniviewdev/kit/oxlint`).
2. The plugin re-vendors the kit, adds `stylelint` and a config with `ov/scroll-region-no-ring` and `ov/focus-ring` (all CSS) and `ov/page-layout`, and adds `lint:css` to `lint`.
3. The plugin's `.oxlintrc.json` adds the JS plugin and both `layout/*` rules as errors, off in tests and examples.

Checked once by hand: the five rules report nothing on `kubernetes/ui/src` today.

## Ring-clip probe (runtime source of truth for defect A)

`packages/kit/probes/ring-clip-probe.mjs`, registered in `scripts/ci/probe-units/ring-clip.mjs` and the manifest (rule 25). WebKit and Chromium, 1440x900 and 1280x800. Pages: the parts page (`/?screen=parts`, walked one part at a time: WebKit's `focus()` costs 70 ms in the whole page), the Settings window's six pages (in the settings probe's fixture: `/?screen=settings-window` draws nothing until the host shows it), and either the shell host fixture's list page and Home (built run) or the window's first page, Plugins and Credentials (live run, `BASE_URL`, a dev server); `PAGES=name=/path,...` overrides, `PART=<Part>` narrows the parts page. A detail page is not in the set.

Every focusable element is scrolled to the centre, focused after a key press (keyboard modality), and its ring is taken from `outline-width` + `outline-offset`. Assertions: `ring-clip` (ring inside the padding box of every ancestor that clips on that axis, 0.5 px tolerance), `ring-covered` (where another element is topmost at the middle of a ring edge, the pixel there must change when the ring is repainted in another colour; tooltips are hidden while it is read), `scroll-region-ring`, `ring-size` (> 60% of the viewport in both dimensions). Elements with no visible ring, and rings wholly outside a clip, are reported and not failed. An open modal is walked instead of the page, and the run says the page behind it was not walked. A reloaded page is walked again. `REPORT=<file>` writes every instance and one row per (part, example, element path, clipping ancestor or cover, side).

`ux-ring-clip-inventory.json` is the snapshot the clean-up started from. The unit runs locally and nightly.

Controls (rule 28), on the parts page with a planted stage, walking only the stage: `clip-zero-gutter` (button in `overflow: hidden; padding: 0`) trips `ring-clip`; `covered-ring` (positioned sibling over the ring's top edge) trips `ring-covered`; `scroll-region-ring` (an inset ring on a planted scroll region) trips `scroll-region-ring`; `huge-ring` (an inset ring at 80% of the viewport) trips `ring-size`. `ASSERTION_OFF=says` must turn each to NOT DETECTED. Each is detected in both engines, and not with `ASSERTION_OFF=says`.

```sh
node packages/kit/probes/ring-clip-probe.mjs                                   # build and probe
BASE_URL=http://127.0.0.1:9245 REPORT=/tmp/ring-clip.json node packages/kit/probes/ring-clip-probe.mjs   # a running instance, no build
NEGATIVE_CONTROL=clip-zero-gutter node packages/kit/probes/ring-clip-probe.mjs; NEGATIVE_CONTROL=clip-zero-gutter ASSERTION_OFF=says node packages/kit/probes/ring-clip-probe.mjs
```

## Primitives

- `packages/kit/src/styles/base.css`: `[data-ov-scroll-region]:focus-visible { outline: 0 }`.
- `ViewFrame` body, `DataTable` region, `DataView` body (when it is the region) and the `PageHost` page carry `data-ov-scroll-region`.
- `ViewFrame` body pads 4 at the top; its header row pads 8. The page host's frame inset stays 12.

## Decisions (owner, via the lead)

1. An empty scroll region with no selection keeps no focus cue.
2. No gutter token alias: the gutter is `var(--ov-spacing-4)`.
3. `Stack` `bleed` only if a page needs it.
4. The 4 px ViewFrame shift (with tabs) is judged visually by the lead.

## Log

- 2026-12-21: rules, tests, inventory, primitives, skill section.
- 2026-12-21: `ov/overflow-gutter` and its allow-list retired (lead); clipping is judged by the ring-clip probe.
- 2026-12-21: static inventory at 0; all five rules are errors.
- 2026-12-22: ring-clip probe takes `ONLY=<pages>` and `SHARD=<i>/<n>`; the parts page is registered as three wrappers, `ring-clip-parts-{a,b,c}-probe.mjs`.
- 2026-12-22: probes after the merged-tree fixes, both engines; load 4 to 13. Fixed: strip-probe layout shift 0.0019 (the DataView body took its gutter margin only once the error state arrived); detail-probe header/row/tabs 4 px high (frame inset 12 to 8, reverted). Left, each also on `origin/main` (A/B on an export of it): strip 12 (commits 2 for 3, scroll memory), detail 113, page 152, shell 142, kit 557 (includes the pinned-column 8 px on WebKit and a load-dependent loader time). `baseline-probe`: no failures. Ring clip: 0 findings on list, home, the six Settings pages, parts/ViewFrame and parts/DataView.
