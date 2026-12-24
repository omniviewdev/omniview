# WS3: tab context metadata

Worktree `worktrees/ws3-tab-context`, branch `feat/ws3-tab-context`. Obsidian note: Work Streams / WS3 Tab context metadata.

## Goal

Every tab says where it belongs: the plugin, the connection and the resource. The host's registration makes that descriptor; the shell and the kit draw it. A rich card (the kit's `TabTooltip`) replaces the plain-text tab tooltip, and a host setting chooses how much of a tab's name the tab draws (full, short, icon only). The shape is ready for grouping and colouring by connection and for several windows.

## What is built

- **Descriptor.** `TabContext` (`shell/core/tabs/types.ts`): plugin `{ id, name, icon? }`, connection `{ id, name, visual? }`, resource `{ kind, name }`. Bounded and normalised in `core/tabs/context.ts`; `connectionGroup` is the key tabs of one connection share. It rides on `Face.context` (saved with the tab, so it travels with an adopted tab) and on `Session.context` (saved with the panel). `StripItem.context` and `SessionItem.context` are always an object.
- **Producers (host only).** `plugins/host/tabContext.ts`: `tabContextOf` for a page (`contributions.describe`: detail, overview, custom, generic and the loading and failed stand-ins; host pages carry none) and `contextResolver` for a session a plugin opens (`panelHost.ts` Logs targets, `resourceShells.ts` resource shells; the terminal target takes a `context` too). A restored face gets its connection's name refreshed (`connectionName.ts`, `restoredContext`).
- **Card.** Kit `TabTooltip` (`packages/kit/src/components/TabTooltip`): glyph and title, the plugin with its icon, the connection by its name, rows, a path, status words with a glyph. The strip's tab (`shell/tabs/TabCard.tsx`) and the session tab (`shell/panel/SessionCard.tsx`) are built on it; `shell/Cards.tsx` is the window's one hover host for both. `Identity.tip` is gone: `Identity.place` is the breadcrumb without the plugin's and the connection's crumbs.
- **Setting.** `appearance.tabLabels` (`full`, `short`, `icon`; the next shell's host only: `internal/settings/appearance_next.go`) reaches the shell as `ShellProps.tabLabels` (`appearance.tsx`, `shell/labels.tsx`) and both strips read it.

## Log

- Descriptor, model, persistence and tests: `core/tabs/context.test.ts`, `core/panel/context.test.ts`.
- Kit card, examples, tests and API report.
- Host producers and the session wiring, with `contributions.test.ts` and `panelHost.test.ts`.
- Strip and session tab label modes: `tabs/Tab.context.test.tsx`, `panel/SessionCard.context.test.tsx`.
- Go setting, schema test, bindings regenerated with `task bindings`.
- Probes: the two names probes (`plugins/e2e/seam.check.mjs`, `shell/probes/palette-plugins.mjs`) hover the selected tab, wait for `[data-ov-part="tab-tooltip"]` and read its `innerText` (as a person reads it; `textContent` runs the row label `Connection` into the name). `palette-plugins-probe.mjs` passes in both engines at both viewports. `strip-probe.mjs` and `panel-probe.mjs` (`FONT_DELAY_MS=40`) fail with the same lines as `origin/main`: the 84 px window-controls safe area the probes still expect (#895 dropped it in a browser) and the tab width; this branch adds no failing line (the strip log of the branch and of `main` are identical line for line). The seam stops in its first phase on `main` as well (`bundle.imports` of the fixture is undefined at `seam.check.mjs:1272`), so its names part is not reached.
- Real host, 2026-12-08 (load average 15 to 49): `OMNIVIEW_UI=next task build:server`, isolated `HOME`, the Kubernetes plugin 0.21.2 (archive of `worktrees/native-k8s`, installed whole by `scripts/ui-next-pods/host.sh`), the kind cluster `kind-kind`, WebKit through Playwright at 1440 x 900. Screenshots in `evidence/ws3-tab-context/`: the card of a list tab (`01`), of a pod's tab (`02`), of a terminal session (`03`) and a log session (`04`) in the bottom drawer, and the three label modes (`05` full, `06` short, `07` icon only, with the cards still full in `08` and `09`); `card-texts.json` is the text each card says.
- wkperf, native macOS host built with `OMNIVIEW_WKPERF=1 OMNIVIEW_UI=next task darwin:build DEV=true EXTRA_TAGS=wkperf`, run as a development workspace (the inspector only exists there) under an isolated `HOME`; branch and `origin/main` (`d6427f35b`) each built and run the same way. The development profile refuses a plugin with no managed-build evidence, so the one tab there is the host's failed-plugin page: the card has no plugin or connection rows (the real-host card above has them). Workload: 4 hover-open and hover-close rounds on the tab (`pointerover`, wait for the card, `pointerout`), recorded by `wkperf record --script` (`evidence/ws3-tab-context/wkperf-hover-workload.js`), 6 recordings for each build (`wkperf-native-hover-runs.ndjson`).
- wkperf result (median of 6 recordings of 4 hovers each, ms of main-thread work in the recording, `origin/main` then branch): Script 35.8 then 47.6, Layout 1.28 then 1.90, Style 2.44 then 2.88, Paint 0.89 then 0.91, Composite 12.9 then 13.6; for one hover that is about +2.9 ms of script, +0.15 ms of layout, +0.11 ms of style and no change in paint. The card opens 503 to 516 ms after the pointer arrives on both builds (the 500 ms hover delay), a frame later on both (33 ms), and the handler of `pointerover` takes 1 to 2 ms on both. The branch's card stays 132 to 135 ms after the pointer leaves (the hover card's grace); the plain tooltip it replaces closed at once (0 to 1 ms). Strip render: `strip-probe.mjs` tab switch, shown median and 95th percentile, `main` then branch: WebKit 1440 x 900 23 and 24 then 23 and 24; WebKit 1280 x 800 23 and 24 then 23 and 27; Chromium 1440 x 900 4.9 and 6.9 then 5.0 and 23; Chromium 1280 x 800 5.4 and 23.2 then 4.5 and 7.1 (the 95th percentile of Chromium varies from run to run on both builds, with 20 samples each).

## Dev tools

The kit's examples page (`TabTooltip`) is the place to look at the card. The evidence was made with throwaway scripts, not kept: a Playwright script over `scripts/ui-next-pods/parity.mjs` (`openWindow`, `openConnection`, `choosePods`) against `scripts/ui-next-pods/host.sh start` with the Kubernetes archive, hovering the tabs at an offset of 14 px (the close control sits at the middle of an icon-only tab) and setting the label through Settings; and `evidence/ws3-tab-context/wkperf-hover-workload.js`, the workload of the native wkperf runs (`wkperf record --endpoint <inspector> --script`; a mark's detail takes at most 8 numbers, so a script reports through numeric marks in the trace).

## Backend catalog

Things the backend or a plugin could give the descriptor later; none is needed for this stream.

- TANGENTIAL: the plugin's icon as an image. `plugin.icon` is the rail's glyph and accent today; WS1's asset URL can extend `ContextIcon` and the kit card draws it where it draws the glyph.
- TANGENTIAL: a session's connection name is the name at the time it opened. A rename does not reach an open session (a tab's name is refreshed when the face is restored).
- TANGENTIAL: the connection's live status (connected, degraded) in the card. The card has no row for it; `TabTooltip` takes `rows`.

## Not done

- Grouping or colouring tabs by connection: only the shape (`connectionGroup`, `connection.visual`).
- Live connection status in the card.
- Following a connection's rename in an open session.
