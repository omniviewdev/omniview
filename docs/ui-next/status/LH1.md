# LH1 · Open verbs of a custom page: a page opens another page of its plugin, the plugin's page of Settings, and a connection in a new window

Plan: `~/Notes/omniviewdev/landing-held-plan.md` §3 and §4.4 (LH1). Host lane of the held landing work; the owner's ruling is "use the plan's recommendations" (Q1 to Q5). No open question was touched.

- Worktree: `~/Repos/omniviewdev/worktrees/lh1-open-verbs`. Branch: `landing/lh1-open-verbs`, cut from `origin/main` `f20cab13c` (EX11 tests, #872). Not pushed.
- Commits: `c5882e3e91` the seam step and its three controls, red on a host without the members; `749cfefe42` eight unit tests, red; `6266900980` the product; the last commit holds the tests the mutants asked for, the README rule and this file.

## API as built (no deviation from the plan, three additions the plan left to the build)

- `ConnectionOpenOptionsV1.newWindow?: boolean`. It wins over `newTab`. `ConnectionsHostV1.open` maps it to the open model's `how: 'window'` (`connectionsHost.ts`, `howOf`).
- `CustomPageContextV1.openPage?(target: OpenPageTargetV1, options?: OpenPageOptionsV1)`: `{ page, params? }` and `{ newTab? }` (two named types, added). It opens a page of the calling plugin as a link does (`tabs.open`, smart, or a new tab). `askedPage` (`contributions.ts`) reads the target as plugin data: a key of THIS plugin's `pages` (own property, so `toString` is no page), text parameters through `askedParams` (never `connection`), and the connection of the calling page carried. A bad target is ignored with one console line, `[plugins] <plugin> page <page>: openPage was ignored: <why>`.
- `CustomPageContextV1.settings?: { open(): void }`. The host names the plugin: `settingsControl.open(pluginTarget(entry.id))`.
- `SettingsControl.open(target?: string)` and `SettingsControlOptions.openWindow(target?)` (added): the target is the native window's own address, `/settings?section=plugins&plugin=<id>` (`pluginTarget`, new in `shell/settings/model/target.ts`, exported from the shell barrel). The window is given it whole (`PluginHostScreen.showSettingsWindow` passes it to `OpenSettings`); the sheet reads it with `pageOfTarget` and sets its page memory BEFORE it loads, also on the fallback when the host cannot show its window.
- `openPage` and `settings.open` are held to the page instance that made them (`standing()` in `CustomContribution`, which `setParams` now shares), so a callback a page left behind does nothing.
- Fixture: the owner's lobby has the three controls and a `note` page; `fixture/connections-process` declares one setting (`note`), without which the plugin has no page in Settings to open on.
- The paragraph is at the head of `contract/v1.ts`; README rule 19 of `ui-next/plugins/` says it in the plugin seam's words.

## The exit test as a person sees it

On the extension owner's lobby (a custom page read in no connection), in a browser (server mode):
- "Settings" opens the Settings sheet on the plugin's own page: the tree marks `plugin/fixture-x-owner` as current and the page shown is that one.
- "Open page" goes, in the tab on screen, to the owner's Note page, which says `Topic: alpha`. Back returns to the lobby.
- "New window" says `A new window opens in the desktop app.` and no tab opens.

## Verification log (2026-11-30, macOS arm64; load average 103 at the first install, 36 to 60 during the runs)

- 08:44 Baseline binary (`origin/main`, built before any product code), `ENGINES=chromium SEAM_PHASES=extensions`: the phase passed every step before the new ones and failed at the first, `timed out after 30000 ms waiting for Settings to open on a page`.
- 08:50 The eight new unit tests failed (red) as written; after the product, 53 passed in the four files.
- 08:53 `OMNIVIEW_UI=next task build:server` from `6266900980`; `SEAM_PHASES=extensions` in WebKit and Chromium: pass (19.0 s and 19.8 s for the phase).
- `SEAM_CONTROL=extensions`, both engines: all 76 controls detected in each, `lobby-settings`, `lobby-open-page` and `lobby-new-window` with their own words. Each of the three with `SEAM_CONTROL=<name> SEAM_REMOVE=<name>`: `NOT DETECTED ... with its assertion removed, as it must be`, in both engines. The three controls follow the EX11 rules: the fault is made by the perturbation (the sheet is opened, the page pressed, by the step and not by the assertion), the undo gives back what `marking` found, and the assertion pins ids and exact text (`{ current: [plugin/<owner>], shown: [plugin/<owner>] }`; `{ headings: ['Note'], topics: ['Topic: alpha'], tabs: <before> }`; `{ said: ['A new window opens in the desktop app.'], tabs: <before> }`), and `asserting` runs it before, under and after.
- `SEAM_PHASES=connections,problems-operations`, both engines: pass. They install the connections fixture's process, which now declares a setting.
- Surface that ran: server mode (the Go host `bin/Omniview-server`, `OMNIVIEW_UI=next`), WebKit and Chromium of Playwright. Native window: NOT run (the Settings window and the new window are native only).

## Mutants (one at a time, in this worktree, restored with `git checkout` of the committed file)

| # | Mutation | Killed by |
|---|---|---|
| U1 | `howOf` ignores `newWindow` | `connectionsHost.test.ts` (window) |
| U2 | `newTab` checked before `newWindow` | the same test |
| U3 | `openWindow()` called with no target | `settings/host.test.ts` (native), `PluginHost.landing` (Settings, hold) |
| U4 | the sheet does not name its page | `settings/host.test.ts` (sheet, fallback) |
| U5 | the page named after the sheet is asked to load | `settings/host.test.ts` (sheet) |
| U5b | the fallback sheet does not name its page | `settings/host.test.ts` (fallback; the test now passes a target) |
| U6 | `pluginTarget` without `encodeURIComponent` | `target.test.ts` |
| U7 | `askedPage` drops the parameters | `PluginHost.landing` (2), `contributions.test.ts` (2) |
| U8 | `openPage` ignores `newTab` | `PluginHost.landing` (goes to the page) |
| U9 | `page in pages` for `Object.hasOwn` | `contributions.test.ts` (`toString`) |
| U10 | `openPage` not held to its page | `PluginHost.landing` (hold) |
| U11 | `settings.open` not held to its page | `PluginHost.landing` (hold) |
| U13 | `openPage` does not carry the page's connection | `PluginHost.landing` (a page of a connection) |

U5b and U13 survived the first set of tests; the fallback test and the connection test were added for them. Not run: the mutant that names another plugin in `settings.open` (the Settings test asserts `plugin=acme`), and any product mutant through the seam (each needs a rebuild of the server; the controls above are the seam's proof).

## A29: no contributed code reaches these

The page context is built in one place, `CustomContribution` (`PluginHost.tsx`, the only `useMemo<CustomPageContextV1>`), and given to the owner's Body. A contributor is given: a view, `{ input, related? }` (`ExtensionView.tsx`; `ExtensionView.test.tsx` pins `JSON.stringify(props)` to `{"input":...}` and `{"input":...,"related":...}`); a card and an information item, their input and a signal (`extensionRoleLoader.ts`); a command, the frozen `{ signal, openPage, copyText }` of `CommandContextV1` (`extensionCommand.ts`; `extensionCommand.test.ts:116` pins the keys), whose `openPage` opens the contributor's own pages in the background and is another function. The module of a role links only React, the kit and the contributor's own copy of `@omniviewdev/runtime/ui/v1` (`IMPORTS` in `extensionRoleLoader.ts`), and LH1 adds nothing to that entry. The owner cannot pass its context on as a fact: facts are strings, numbers and lists of strings. Nothing new was needed to keep it so; the contract paragraph says it.

## Gates (after the last edit of the product, `6266900980`; later commits are tests and documents)

Root `pnpm lint` (includes `lint:ui-policy` and `lint:css`): 0 errors, 8 warnings (the baseline). `tsc -p tsconfig.app.json` and `tsconfig.test.json`: exit 0. Root `pnpm test` on a cold transform cache (`TMPDIR=$(mktemp -d)`): 537 files passed, 1 skipped; 12,580 tests passed, 3 skipped. Kit `verify`: exit 0 (nothing of the kit changed, so no report to refresh). `@omniviewdev/runtime` `api:check`: exit 0 (the runtime did not change). `node --test scripts/react-compiler.test.mjs`: exit 0. `node scripts/ci/seam-shards.mjs check`: ok (32 phases, 338 controls, 27 units); the CI script tests: exit 0. Go (one fixture file): `go build`, `go vet`, `GOOS=windows go vet` clean, `go test -race` has no test files; `golangci-lint` v2.15.0 (installed to a private bin; the one on the path, 2.11.2, cannot read a Go 1.27 module) on the changed lines: 0 issues. `task packages` and `OMNIVIEW_UI=next task build:server` ran before the seam runs, from the product as committed; nothing under `ui-next/` that the bundle holds changed after.

## Notes and not verified

- Native: the Settings window with a target, and a new window, were not run (Q4: the owner or the lead runs a native checklist at the pin). `PluginHostScreen.showSettingsWindow` passes the target to `WindowClient.OpenSettings`, which the Go side validates (`validSettingsTarget`) and the Settings window reads with `pageOfTarget`; both are tested, neither was seen together.
- `go` used to start a connection before the open model refused a window; it now refuses first (see "Review follow-up", item 3).
- `newWindow` has no member to test for on a host that lacks it; the contract says a host that has it has `openPage` too.
- Runtime package tests were not run (the package is unchanged); `api:check` was. Seam phases other than `extensions`, `connections` and `problems-operations` were not run. The Kubernetes plugin was not touched or run.
- No backend catalog entry. No dev tool added; the mutants were applied with the edit tool and undone with `git checkout` in this private worktree.

## Review follow-up (the lead's verdict, three items; 2026-11-30)

1. **`openPage` is bounded.** `host/openLimits.ts` holds `MAX_PARAMS` (16) and `MAX_PARAM` (1,024), moved out of `extensionCommand.ts`, which imports them, and `createBurst`. `askedPage` refuses more than 16 parameters, or a name or a value over 1,024 characters, with one console line (a name is cut to 64 in it). `openPage` with `newTab` opens at most 8 new tabs from one page instance in any second: the simplest cap. The code does have a user-activation notion (port forwards), but a loop inside one click passes it, so it cannot cap a burst. The first refusal of a burst is said once, the rest are silent. It is written in the head paragraph of `contract/v1.ts` and in the member's doc. Tests: `openLimits.test.ts` (the limiter on a fake clock), `contributions.test.ts` (16 pass; 17, a value of 1,025 and a name of 1,025 are refused), `PluginHost.landing.test.tsx` (ten calls open eight tabs and say it once).
2. **The screen passes the Settings target.** `PluginHostScreen.test.tsx` draws the screen in the app's window (a `window.webkit` bridge), takes `openSettingsWindow` from the host it was given and checks that the runtime's `WindowClient.OpenSettings` receives the target whole, and `''` for none. The mutant `OpenSettings('')` now dies.
3. **A window the app cannot open is refused before the connection starts.** `connections/actions.ts`, `go`, answers `{ ok: false, reason: NO_WINDOWS }` when `how` is `window` and the tab store has no `windows` (`withWindows` gives it only where the app has windows), before `connections.connect`. `NO_WINDOWS` is exported from `windows.ts`, which uses it too. Tests: `actions.test.ts` (refused with nothing started; with windows it starts and asks the open model), and `PluginHost.landing.test.tsx` for both entries: the landing's `open(key, { newWindow })` says the sentence and Home's Shift click is refused, `api.start` never called in either. Home ignores the answer of `go`, as before, so its Shift click in a browser still says nothing. The contract (`newWindow`) and README rule 19 say it. The seam step needed no change: its wording and order are the same for a connected connection, which is what it opens.

Mutants, each killed by the test named for it: `OpenSettings('')` (the screen test), the early window refusal removed (`actions.test.ts` and both landing tests), the burst cap removed (the burst test), the parameter count bound loosened to 1,600 (the bounds test).

Results after the last edit (code at `a022a090b0`; `origin/main` had not moved, `f20cab13c`, so the rebase changed nothing): root `pnpm lint` 0 errors, 8 warnings; both `tsc` projects exit 0; vitest `ui-next/plugins` and `ui-next/shell` 374 files, 10,526 tests pass; `seam-shards check` ok (338 controls); the CI script tests pass; `task packages` and `OMNIVIEW_UI=next task build:server` after the last edit; phases `extensions`, `connections` and `problems-operations` pass and the three `lobby-*` controls are detected, in WebKit and Chromium (server mode; native not run). Load average 23 to 28 during the runs.
