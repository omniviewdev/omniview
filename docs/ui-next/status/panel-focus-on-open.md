# Panel focus on open

Branch `fix/panel-focus-on-open`, worktree `~/Repos/omniviewdev/worktrees/fix-panel-focus-on-open`. Opening a Terminal session puts the keyboard in the emulator; opening Logs puts it in the log list. One shared rule for both, scoped to the panel's bodies (S116, S116a; the A23 restore rule holds: what the person did not start asks for nothing).

## What the row is

Two symptoms, one missing rule. The panel decided where the keyboard goes when it opens (`ui-next/shell/panel/focus.ts`), but a body could only take the keys if it happened to look at the focus itself: the terminal had a private one-shot list inside `TerminalSessions` (nothing else could use it), and the logs view had nothing, so opening Logs left the keys on whatever the page or the panel's tab held. Choosing a session tab or a tool tab moved no keys either.

`ui-next/shell/panel/bodyFocus.ts` is the utility: an *ask* is a note, held per `PanelStore` in a `WeakMap`, that a session's body wants the keyboard. A press that opens or chooses records the ask (`askBodyFocus`, `askShownBodyFocus`); a body that is drawn takes it once and only once (`takeBodyFocus`, gated on `focusIsFree`). A body that answers to an API of its own rather than to `focus()` — the emulator — says so with `data-shell-keyboard="own"`, and only it may serve its own ask, so the keyboard is never spent on one of its buttons. The ask is dropped when the session closes or the panel hides, so nothing waits on a body that never comes.

- `ui-next/shell/panel/focus.ts`: `showPanel`, `togglePanel` and `togglePanelMaximized` now serve the body on screen first and fall back to `focusPanel` (a body still loading keeps its ask; the panel's own stop takes the keys meanwhile, so an open panel is never without a keyboard). `hidePanel` drops the pending asks. `focusPaneBody` is gone; `moveToPane` uses `focusBody`.
- `ui-next/shell/panel/SessionTabs.tsx`, `ToolTabs.tsx`: a click on a tab asks for that body.
- `ui-next/shell/panel/terminal/TerminalSessions.ts`: the private `wanted` set is deleted; the registry keeps `takeFocus` and answers it from the shared store, so the 16 registry focus tests still prove what they proved.
- `ui-next/shell/panel/terminal/TerminalBody.tsx`: local `focusIsFree` deleted (the utility's), and the body marks itself `data-shell-keyboard="own"`.
- `ui-next/shell/panel/logs/LogStreams.ts`: `open` asks for the session it makes, and for an existing target it reveals; `release` drops; a `takeFocus` was added to the interface.
- `ui-next/shell/panel/logs/LogsBody.tsx`: serves its own ask through its own root, so the body works outside the panel slot too; the keys land on the log list (`packages/kit/src/components/LogView/LogList.tsx` gained the `data-ov-part="log-list"` marker, attribute only, no API change).
- `focusIsFree` widened: free when the active element is nowhere, the page body, inside the panel, or inside the island and not a control being typed in. The old rule (body or panel only) blocked the panel from ever taking the keys after ⌘J or a press on a page button — the common case of the reported bug. Typing, dialogs, menus, pickers, comboboxes, searchboxes and popovers keep the keyboard.

The plugin paths are covered without touching a plugin: a resource shell opens with `focus: true` (`ui-next/plugins/host/resourceShells.ts:206`), and a plugin's logs open through `LogStreams.open` (`ui-next/plugins/host/panelHost.ts:41`). The generic `panel.openSession` path (`ui-next/plugins/host/PluginHost.tsx:2869`) is untouched: the owner scoped this row to the terminal and the logs.

## Log

2026-12-19: Mapped the existing contract (`focus.ts`, `useRegionKeys.ts`, `data-shell-focus`, the terminal's `wanted` set, the find path's request counter), wrote the utility and wired both bodies. Load averages at the start of the session's checks: 9.39 9.79 8.17 (machine shared).

2026-12-19: Tests. `ui-next/shell/panel/bodyFocus.test.tsx` (7) over the real panel markup: panel open focuses the body and not the tool tab; a tool-tab click focuses that tool's body, marked body first, first control otherwise; a session-tab click focuses that body; one press only (a body drawn again takes nothing back); a restored window steals nothing; a field being typed in keeps the keys and the ask stays pending; hiding drops the ask so nothing fires late. `ui-next/shell/panel/terminal/terminalsOpenFocus.test.tsx` (4) over the real registry and the fake emulator, counting the engine's `focus()` calls: a terminal opened by a press, the chord onto a terminal already there, a session-tab click, and the negative case (a session that arrived by itself, the panel opened by the model: the field keeps the keys). Logs (`ui-next/shell/panel/logs/LogsBody.test.tsx`, +2): the list of an opened session takes the keys once, a restored session takes none.

2026-12-19: Negative control (rule 28). Removing the three `askBodyFocus` call sites — `SessionTabs.tsx`, the new-session return of `LogStreams.open`, `TerminalSessions.open` — turns 3 files and 5 tests red (`bodyFocus.test.tsx` 2, `terminalsOpenFocus.test.tsx` 2, `LogsBody.test.tsx` 1); restoring them returns all green.

2026-12-19: Checks. Root `pnpm test` 814 files, 17,949 passed, 1 file and 7 tests skipped. `pnpm test ui-next` 663 files, 16,008 passed, 4 skipped. Kit `pnpm --filter @omniviewdev/kit run verify` green (api-extractor included: the kit's public API is unchanged, only the pinned DOM of `LogView.wrap.test.tsx` grew the marker attribute). `tsc -p tsconfig.app.json` and `-p tsconfig.test.json` clean. eslint on every touched file, `lint:ui-policy`, `lint:css` clean.

2026-12-19: Real surface (rule 8), Chromium against the real Go host. `OMNIVIEW_UI=next task build:server` from this branch, served on a throwaway HOME in the arrangement of `scripts/ui-next-pods/host.sh` (channel `feature-ui-next`, `WAILS_SERVER_HOST=127.0.0.1`, port 18081) with the Kubernetes plugin installed from a local build of its `feature/ui-next` branch (`7498b599`; `hack/package.sh 0.0.0-verify darwin_arm64`; capabilities `ui,exec,log.v2`), against the local kind cluster `kind-kind` (v1.34.0, 20 Pods). The first run's consent sheet was answered `Keep it on this computer`. The connection `kind-kind` was started from the plugin's landing, its Overview opened (20 Pods), the Pods list filtered to `web-server-pod` and its page opened. Evidence, read from the live DOM:

- Pressed `Logs` on the Pod page: before, the panel was closed and `document.activeElement` was `body`; after, it is `div[data-ov-part="log-list"][role=grid]`, labelled `Log lines, web-server-pod · …`. The keyboard is in the log view.
- Pressed `Shell`: `document.activeElement` is `textarea.xterm-helper-textarea` inside `[data-shell-part="terminalBody"]` (label `Terminal input, web-server-pod/web-server`) and stayed there while keys were typed. The keyboard is in the emulator.
- Clicked the `Logs` tool tab: keys into the log list; clicked the `Terminal` tool tab: keys into the emulator. The panel's strip read `Terminal, Logs, Ports, Problems, Operations` with the session tab `web-server-pod/web-server` current.
- `⌘J` hid the panel (`[data-shell-region="panel"].hidden` true) and `⌘J` again reopened it with the keys in the body on screen (the log list, Logs being the tool on screen).
- Load averages before the run: 4.39 5.39 6.67 (machine shared).

2026-12-19: Probes (rule 17) at `FONT_DELAY_MS=40`, and the same set in a second worktree at `origin/main` (`df0818ba1`) as a baseline, because WebKit will not start on this machine (`pw_run.sh` hangs; `ENGINES=chromium` was used, so the WebKit half of the nightly set stays unrun here). Chromium verdicts on this branch — kit fail, table fail, fonts fail, tooltip pass, detail fail, rail pass, strip fail, shell fail. Every difference line the failing probes print is byte-identical to the baseline at main (kit 170 findings, table 10, fonts 2, strip 2; detail, rail, shell fail on the same two lines: a 404 for `/wails/custom.js` and a mock geometry offset), so this row regresses nothing: the local probe set is red against the pinned mock before this change and after it (the errata pass, row N10). Tooltip passed here and failed in the baseline run, which started in the same second as another probe; the direction is not this row's.

2026-12-19: Local Go (`GOWORK=off go build . && go vet ./... && go test -short ./... -count=1`): `backend/pkg/terminal` integration tests fail here — `/var/folders` against `/private/var` path expectations (macOS symlink), xtrace `unconfirmed`, one `CLOSE_TIMEOUT` and one SIGQUIT test over their PTY budgets under load. No Go file is touched by this row, so they are environment artifacts.

2026-12-19: Done. PR #1383 — https://github.com/omniviewdev/omniview/pull/1383.

## Not verified

- Native WKWebView: everything here ran in Chromium (browser server mode, and Chromium-only probes because WebKit will not start on this machine). Focus semantics differ between the engines sometimes; the WebKit half of the seam and probe set is left to the nightly.
- The seam check, the Pods cluster check (rule 30 attaches it to a change in the session tabs) and the application suite (e2e) were not run locally; they are nightly checks, and the second and third need the pinned plugin archive and the canonical harness.
- The generic plugin `openSession` path and other panel bodies (Preview, page tools): out of scope by the owner's instruction.

## Backend catalog

- WIRE (mock disagreement, not backend): `ui-next/shell/core/panel/arrange.ts:98` records the mock's `openLogsFor` as `setActive` plus `Shell.panel.show('logs', { focus: false })` — that is, the mock keeps the keyboard where it is when the logs are already open. The owner's answer for this row is the opposite: opening Logs puts the keyboard in the log list, including when the session was already there (`LogStreams.open` reveals and asks). The mock line needs an erratum (row N10) or the host must stop asking on the reveal path; the lead decides.
- No SDK, plugin-backend or host Go change was needed: the plugin passes no focus flag for logs (`ui/src/pod/logs/*` of `omniview-plugin-kubernetes` at `origin/feature/ui-next` opens through the host's logs capability), and the resource shell already passes `focus: true`.

## Dev tools

- `pnpm exec vitest run ui-next/shell/panel/bodyFocus.test.tsx > /tmp/bf.log 2>&1` then grep the log: piping vitest's reporter straight into grep yields nothing useful (its reporter redraws), redirect to a file first.
- Mutation control as one edit call: delete the three `askBodyFocus` call sites, run the three suites, restore. Faster than reasoning about whether a test bites.
- Debugging a focus that would not land: a throwaway `it()` that dumps `{mounted, taken, active, list, inRoot}` against `toEqual('SHOW ME')` — the assertion diff prints the whole state at the moment of the failure, which is where focus bugs hide (a slot that is drawn but `hidden`, a body that mounts only after its session has been shown).
- Real host: `OMNIVIEW_UI=next task build:server` plus `scripts/ui-next-pods/host.sh start` on a throwaway HOME with a kind kubeconfig and the Kubernetes plugin installed by directory; Chromium at the printed address. `window.innerHeight` is pinned in the terminal tests because `staticPanel` sizes the panel from it.
