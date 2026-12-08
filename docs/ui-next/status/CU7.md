# CU7 · A rail entry for the Credentials page

Worktree `~/Repos/omniviewdev/worktrees/cred-rail`, branch `feat/credentials-rail-entry`, cut from `origin/main` `1cc719391`. PR: <https://github.com/omniviewdev/omniview/pull/1016> (non-draft).

The Credentials page (`host:credentials`) was reachable only from the command palette. It now has an entry in a **bottom group of the rail**, through a general option of `registerHostPage` (`rail: { order }`); Credentials is the only page that asks for it. The page's README is brought up to what `main` does (it said the page only reads and resets; it also enters, replaces, renames and deletes credentials).

## What was found first

- The rail (`ui-next/shell/Rail.tsx`, fed by `registrationOf` in `ui-next/plugins/host/PluginHost.tsx`) listed plugins only. No design rule or decision says where a host page stands on it: the shell README (decision 1 of "The rail") said the host's own entries "have no destination yet and are not drawn; they would lead the rail", and `hostPages.ts` and `status/PL1.md` said the palette's command is how a host page opens. The owner's request (a bottom group) replaces both; the three texts are updated.
- No host page had asked for a rail place. Plugins, Extensions, Dev plugins, Graph and Home are registered with `registerHostPage` and have the palette command only.

## What changed

| Where | What |
|---|---|
| `ui-next/plugins/host/hostPages.ts` | `HostPageDefinition.rail?: { order }`; `railPages()` (the pages that asked and are offered now, by `order` then id); `openHostPage()` (the one place that opens a host page: singleton `smart`, else a new tab) |
| `ui-next/plugins/host/palette.ts` | the palette's host-page command opens through `openHostPage` (same behaviour, one implementation) |
| `ui-next/plugins/host/PluginHost.tsx` | `registrationOf` builds `rail.footer` from `railPages()`, current while that host page is the tab on screen; `selectRailFooter` opens the page (a refusal is said to the live region) |
| `ui-next/shell/registration.ts`, `index.ts`, `Shell.tsx` | `ShellRail.footer` (`ShellRailFooter`), `ShellProps.onSelectRailFooter` |
| `ui-next/shell/Rail.tsx`, `Rail.module.css` | the bottom group: its own named `RovingGroup` (one more Tab stop, the arrows, Home and End), pinned to the track's end, a whole 40 px cell like the entries, a tip that opens at once, `aria-current`, F6 landing on it while its page is on screen; its cells are taken from the column first (the plugin entries give way to the overflow button); no menu, no drag, no hide. The track's right-click menu moved onto the box that holds the plugin entries so the bottom group does not open the plugins' menu |
| `ui-next/shell/credentials-page/CredentialsPage.tsx` | `rail: { order: 0 }` |
| `ui-next/shell/credentials-page/README.md`, `ui-next/shell/README.md` | stale text fixed (see below) |

**Shared files (UI track):** `ui-next/shell/Rail.tsx`, `Rail.module.css`, `Shell.tsx`, `registration.ts`, `index.ts`, `ui-next/plugins/host/PluginHost.tsx`, `hostPages.ts`, `palette.ts`. All additive; the existing rail has no footer and draws as before (the plugin entries sit in one more flex box).

**Other host pages that could opt in** by adding `rail: { order: n }` to their definition: Plugins (`puzzle`), Extensions, Dev plugins (when offered), and Graph, which is not a singleton (a rail entry would open a new Graph tab each time, so it should not opt in until it has a place to open at). Home is an ordinary tab and has the New tab menu's place. Settings is a sheet, not a host page.

## The README

`credentials-page/README.md` said "this page reads, and it can reset the store ... nothing on it creates, replaces, renames, deletes ... a credential" and "the page has no input but the list's search". Since #1003 and #1005 it deletes, enters, replaces and renames. Fixed: the intro; the Files table (`core/entry.ts`, `DeleteDialog.tsx`, `EntrySheet.tsx`, the four calls in `service.ts`); "No material" (the entry form's secret fields: typed into the form, sent in the one call, never returned, kept or logged); the Probe paragraph (the delete dialog and the entry forms, the rail's entry).

## Badge on the entry: not built

The entry takes a `status` and a `problem` already (`ShellRailEntry`), so the shell's side is there. The feed is not small: the page's store (`credentials-page/store.ts`) is made for each Credentials tab and "listens only while somebody listens to it" (no read at start-up, no polling, none on focus), which the README lists as a rule of the page. A badge on the rail needs the status read and the `credential/*` events followed in every window for as long as it lives, even with no Credentials tab: a second subscriber of the host's credential service at window start (the status call does not raise the keychain's prompt; a list does), and a decision on which states count ("needs a person": the store states of `core/reset.ts`/`core/words.ts`, and a credential that needs attention). That wants an owner decision and a window-level store (the page would read it instead of making its own), not a flag on this entry. Listed, not done.

Also: a window with **no plugin that contributes** draws no rail (the frame is bare, by design: shell README decision 1), so it has no Credentials entry either; the palette's command is the way there, and there is no credential without a plugin to hold it.

## Screenshots

The real window (`credentials-fixture`, the product's `PluginHost` with four plugins over the credential twin), dark theme, 1440 x 900, from the probe's `rail` section (`SHOTS=<dir> SECTIONS=rail`).

| State | Chromium | WebKit |
|---|---|---|
| The page on screen: the entry is current (accent fill) | ![](CU7-assets/rail-current-chromium-1440x900.png) | ![](CU7-assets/rail-current-webkit-1440x900.png) |
| Another page on screen, the pointer over the entry (hover fill, the tip) | ![](CU7-assets/rail-hover-chromium-1440x900.png) | ![](CU7-assets/rail-hover-webkit-1440x900.png) |
| Keyboard focus on the entry (the ring inside the cell) | ![](CU7-assets/rail-focus-chromium-1440x900.png) | ![](CU7-assets/rail-focus-webkit-1440x900.png) |
| After the entry was pressed from another page (active, page open) | ![](CU7-assets/rail-active-chromium-1440x900.png) | ![](CU7-assets/rail-active-webkit-1440x900.png) |

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`, section `rail` (new): `SECTIONS=rail ENGINES=webkit,chromium VIEWPORTS=1440x900 SHOTS=<dir> FONT_DELAY_MS=40 node ui-next/shell/probes/credentials-probe.mjs`. Assertions `rail.entry`, `.cell`, `.pinned`, `.current`, `.tip`, `.keys`, `.open`. Six negative controls (`rail-floating`, `rail-narrow`, `rail-no-tip`, `rail-no-current`, `rail-no-stop`, `rail-dead`), the unit `credentials-controls-rail` (`scripts/ci/probe-units/credentials.mjs`) and the manifest list them.

## What ran

From this worktree, rebased on `origin/main` `67bb8e957`; `uptime` before the runs: load 13 to 55 (other agents on the machine, so no timing is claimed).

- `pnpm test` (root, VM pool): 664 files, 15,425 tests pass. New: `Rail.test.tsx` (the bottom group: 9 tests; its own named group after the plugins' one, its own callback, `aria-current` and the F6 landing, the arrows kept inside the group, the tip, the entries giving way to the overflow button, no menu or drag on a cell, none drawn without entries) and `hostPages.test.ts` (the registry's `railPages`: order, ties, an unavailable page; `openHostPage`; the real `PluginHost` drawing the group in order, choosing an entry as the palette's command does, the current mark following the tab on screen, an unavailable page left out).
- Both root `tsc` projects and the kit's, `pnpm exec eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`, `pnpm --filter @omniviewdev/kit run verify`, `node --test scripts/react-compiler.test.mjs`, `node scripts/ci/probe-shards.mjs check` (130 units, 71 control units, 585 controls): exit 0.
- The credentials probe, `FONT_DELAY_MS=40`, WebKit and Chromium at 1440 x 900 and 1280 x 800, every section including the new `rail` one, through `task local:probes -- credentials,...`: pass (124 s), as do `credentials-controls-boxes`, `-page`, `-reset` and the new `credentials-controls-rail`, and the rail, plugins-page (probe), palette and palette-plugins units with their controls but the two named below.
- The six new negative controls, each detected in Chromium at 1440 x 900 (`NEGATIVE_CONTROL=<name>`), and each passing undetected with its assertion removed (`ASSERTION_OFF='^rail\.<name> '`): `rail-floating` (`rail.pinned`), `rail-narrow` (`rail.cell`), `rail-no-tip` (`rail.tip`), `rail-no-current` (`rail.current`), `rail-no-stop` (`rail.keys`), `rail-dead` (`rail.open`).
- **A fault the change caused and the run found:** the strip probe read every button of the rail as a plugin ("the rail lists Alpha*, Credentials, wanted Alpha*", 5 loads). `strip-probe.mjs` and two reads of the seam's Plugins-page phase (`seam.check.mjs`, the rail's names in `__plSeen` and `railOf`) now read the Plugins group. After the fix the strip probe's failures equal those of `origin/main` line for line.

## Same on `origin/main`, not caused by this change

Run on a clean worktree of `origin/main` `67bb8e957` and on this branch, same commands, same machine:

- `shell-probe.mjs` fails with 306 lines on both (the retired 1030 x 720 viewport's parity, and `inspector.narrow`).
- `strip-probe.mjs` fails on both with the same 71 distinct lines.
- `plugins-page-probe.mjs` controls `more-slot` (NOT DETECTED) and `extra-stop` (a second assertion trips) fail on both.
- The seam unit `pages` (`task local:seam -- pages`) stops in `checkHealthy` (`System.get(entry)` is undefined for the fixture plugin) on both.

## Not verified

- The seam: `plugin-process` (the Plugins page phase whose two rail reads were changed) and `pages` could not run here (the failure above, on `origin/main` too). The two edited reads are a narrower selector over the same buttons.
- The real host (browser server mode or the native WKWebView): the entry was run in the real window of the probe's fixture (the product's `PluginHost`, the real shell, over the credential service in memory), not against the Go host.
- A window with no plugin has no rail (by design) and so no entry; not changed.
- The `rail-probe.mjs` (the mock's rails) draws a rail with no bottom group; its numbers are unchanged and it passes.
- 1280 x 800: the full credentials probe ran there (the `rail` section too); screenshots are 1440 x 900 only.
