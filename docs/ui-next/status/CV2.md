# Status: CV2 (container views v2, host PR: kit parts SensitiveValue, Matrix, LevelMeter, PathTree; Timeline caption and windows; the runtime's one-shot action call)

**State: done on the host side; ready for review. Open: the independent review of `SensitiveValue` (rule 36) and the plugin PR.**

- Goal: v2 of the richer container views, host side. Kit (`packages/kit`): four parts that the Kubernetes plugin's second PR is built from, with no word of the plugin in them: `SensitiveValue` (a stored value the page does not hold until it is asked for), `Matrix` (rows and columns are things, each cell is one mark), `LevelMeter` (a level on a short scale), `PathTree` (absolute paths as a tree with guides and two slots per row). Two additions to `Timeline` that the plugin review asked for (`caption`, windows on the line). Runtime (`packages/omniviewdev-runtime`): B-34, a one-shot, uncached `Action` call in `ui/v1` (nothing in the QueryClient, no notification, no activity lane).
- Owner decisions that bind this PR: reveal has no dialog (the press is the consent); a credential-looking inline value is masked by default (the plugin's rule, this PR gives it the part); no explanatory UI (no legends, no helper text; the states are glyphs and words in tips and names); visuals over text and tables.
- Worktree: `~/Repos/omniviewdev/worktrees/container-views-kit-v2`
- Branch: `feat/container-views-v2`, cut from `origin/main` `5b120ea9c` (includes #1022: NavList, Meter, Timeline).
- PR: https://github.com/omniviewdev/omniview/pull/1028 (ready for review, against `main`; opened after the runtime agent reported its half done; not merged by its author). Rebased on `origin/main` at `9188a5801` (#1026) before it was opened; the checks above ran on the tree before that rebase, and CI runs them on the rebased one.
- Owns (kit agent): `packages/kit/src/components/{SensitiveValue,Matrix,LevelMeter,PathTree}/`, the Timeline additions, their lines in `src/index.ts`, `src/generated/examples.ts` and `api/kit.api.md` (generated), their guidance in `packages/kit-docs/content/`, the `container` section of `packages/kit/probes/kit-probe.mjs`, and this file. The runtime agent owns `packages/omniviewdev-runtime/**`; its lines are below, under the heading of each section.

## Progress

- 2026-12-08: design read (the lead's container views design, sections 6 to 10); mock read (`H.sensitiveValue`, `H.matrix`, `H.meter` in `core.js`, K21 of chapter 17); worktree installed with `pnpm install --frozen-lockfile`.
- 2026-12-08: red tests first, in two commits: `b603dbb01` (runtime: `callAction`) and `357ec7839` (kit: the four parts, 4 test files; red on the missing parts).
- 2026-12-08: runtime half written (`3821a2b3b`, `feat(runtime): callAction, a one-shot action call in ui/v1 (B-34)`): tests green, API report +61 lines, none removed, two changesets, the extension docs name the withheld call. Its own notes are under "Runtime (B-34)" below.
- 2026-12-08: Timeline additions asked for by the review of the plugin PR (`local://plugin-review.md`): red first (`e64f3c4d2`, 13 tests), then `caption` and windows on the line of the row.
- 2026-12-08: security review of `callAction` (`local://callaction-review.md`, rule 36) answered in this PR: L2 (red `1b243bea1`, then the fix in the parts commit), L1 and the INFO items as documentation, see "Security review of callAction".
- 2026-12-08: parts written and green (`7bc9aaaf0`), Timeline (`ae23cf288`), probe (`2a37f4afd`), review notes (`6b3ba6478`); kit `verify` green; the `container` probe section green in both engines at 1440x900 and 1280x800; screenshots in `CV2/`.

## Decisions

- **SensitiveValue.** The toggle leads (the button stays where the pointer found it in every state; a probe check reads its offset from the part's corner before and after a Reveal). Press is consent: no dialog. `reveal` is called only on a press and never to prepare or check, once for a press (a second press while a read is out does nothing). What it resolves to is held in the part's own state only: not in an attribute, a name, a tip, a description, a title or a data attribute (the value is one read-only `role=textbox` field). It is covered again on Hide, on a new `resetKey` (in the same render that carries the key, because "shown" is derived from the key the value was read for), on unmount and when the part's page is hidden (`Activity` runs the cleanup of an effect and keeps state, so the cleanup clears it); a read that was out then is dropped by its epoch, and (L2) cancelled at its source: `reveal` is handed an `AbortSignal` that is aborted at the same moment, one per read, kept for as long as the value is shown. Failure shows a fixed "Couldn’t reveal" or "Couldn’t copy" and never the cause (nothing the plugin or host said is rendered). Copy exists only while the value is shown, says Copied only after the clipboard took it, and a late answer of an earlier copy sets nothing. `unavailable` keeps Reveal focusable, with a reason, and shows a lock. The mask is fixed (`••••••••`): its length says nothing about the value; the size is shown separately and is the only thing about the value that is shown while it is covered.
- **SensitiveValue takes `encoding: 'text' | 'base64'`** (the design had only `reveal: () => Promise<string>`): a Secret's bytes are base64 on the wire; the part decodes them so the plaintext exists only in its state. Bytes that are not UTF-8 text, or that hold control characters, show as `binary · N B` and Copy writes the base64 text. An empty value is stated ("Empty value"), not shown as an empty field.
- **Matrix.** A cell holds up to three marks and then `+N` (with a tip naming the rest); a cell with nothing is a dash that is named ("row, column: none") for a reader; the part is content-sized and scrolls in a keyboard-reachable region (`role=region`, `tabindex=0`) with the row names kept in view; names may be links; a column name longer than 12 characters is set upright (`writing-mode`), capped at 96 px.
- **LevelMeter.** A `role=meter` named by its label, its value text is the caption; levels 1 to 10 as pips of 8 px; a tone for the whole level.
- **PathTree.** Rows keep the order in which their path first appears (a caller sorts paths itself: the part does not guess a sort); a directory that leads one way is folded into one label (`etc/ssl/certs`); a structural directory has no slots; a long path is cut in the middle and read whole in its tip together with the row's own tip; guides are a pseudo-element of the row so that a row is as high as any other row (24 px), and the words of a row share one baseline (`align-items: baseline` with the same padding given back).
- **Timeline windows moved onto the line of the row (a deviation from the merged #1022 geometry, which the lead should know).** #1022 drew a bracket under the ticks, 6 px below the marks; the review of the plugin PR found the outcome glyphs and the window never lined up. A window is now a line through the middle of the row with a wall at each end, and a mark that stands at an end caps it: the line ends in the glyph (or diamond), which stays centred on its place. Rationale: it is the shape of the design sketches (`▲──┤✕`, `[●──●]↻`) and glyph, diamond and window share one axis. The change is additive in the API (`caption?: string` only); a window with no mark at an end is a line with two walls. `caption` is words for the eye in the empty cell of the axis row, left of the ticks, and is not read (the timeline stays named by its label).
- **Not added (on purpose):** no explanatory text in any part; no legend; no per-plugin, per-kind or per-name branch anywhere (the vocabulary guard is green).

## Security review of callAction (`local://callaction-review.md`)

| Item | Where it stands |
| --- | --- |
| L2: a read that is out when the value is covered keeps running in the host | Fixed here. `reveal` takes `(signal: AbortSignal)`; one controller per read, aborted by the cleanup that bumps the epoch (new `resetKey`, unmount, hidden `Activity`) and on Hide; a failed read's controller is aborted when the next press replaces it. 8 new tests (red in `1b243bea1`): the signal is live while the read is out; aborted on a new key, on unmount, on a hidden page, on Hide, on a new key while shown; each press gets its own; a read that ends because it was cancelled is no failure. Mutation-checked. The committed red tests call `reveal()` with no arguments and still pass. |
| L1: the Wails debug log writes the result of a binding call too | Documented: the guard (`TestTheOptionsHandedToWailsSetNeitherLoggerNorLogLevel`) has its second reason named in `credential_service_types.go`, in the test's comment and in the `callAction` docstring; `SEC1.md` (Reveal) says to re-check the log line (`messageprocessor_call.go`, "Binding call complete") on a Wails upgrade. No behaviour change. |
| I1: the MCP relay turns every non-streaming action into an `action_<id>` tool | Plugin PR or relay: exclude the value-revealing action, or require confirmation. Recorded in `SEC1.md`; nothing is built here. |
| I2: the inspector's network log holds the input and the value | Recorded in `SEC1.md`: the SEC1-method proof of Reveal must say whether the inspector was closed, or scan its log. |
| I3: the build-time refusal does not see a namespace import | Not a bypass (the contributor's copy has no such name, so the call fails at run time). The packager's comment now says so; no AST check added. |
| I4: docstring precision | Done in `callAction.ts` (the page-bound refusal, the abort reason read by `isCancelledError` only for `AbortError` and `CancelError`, the host's own fence). |
| I5: `kubernetes.secret-value.v1` must refuse a request without an `incarnation` | Plugin PR. Recorded in `SEC1.md`. |
| I6: an aborted call still waits for its readiness check | No leak; noted in the docstring. |
| I7: process | The runtime's green commit (`3821a2b3b`) also edited a red test and its message does not say so: recorded here, history not rewritten. This file now has the dated lines of the runtime half. B-34 stays "open" in `docs/ui-next/backend-catalog.md` until the lead records it (not edited here). The console assertion has a negative control (below); the span half of it has none (listed under "Not verified"). |

The independent review that rule 36 asks for on `SensitiveValue` has not been done: its author is the same agent, and a review of the part (`SensitiveValue.tsx`, `value.ts`, `SensitiveValue.test.tsx`) by a fresh agent is the next step before merge.

## What ran

Kit, in the worktree, on the final tree (the commands are in `package.json`; machine load is in the notes):

- Red first: the part tests failed on the missing parts (`357ec7839`), the Timeline tests failed on the missing caption and the old geometry (`e64f3c4d2`, 13 tests), the abort tests failed on the missing signal (`1b243bea1`, 8 tests); then green.
- Negative controls on `SensitiveValue` (rule 28), each planted in the part and caught by the test named for it: "shown" not derived from the key, no epoch, no cleanup of the effect, the value in an attribute, Copied before the clipboard answered, `reveal` called on mount, no guard against a second press, a stale copy's feedback, a mask that leaks the length, the error's message shown, and for the signal: no abort in the cleanup of the effect (4 tests fail), no abort on Hide (2), a failed read not aborted when the next press replaces it (1), the signal never aborted (7). Added tests for a round trip of the key and for StrictMode.
- `pnpm --filter @omniviewdev/kit run verify`: 230 test files, 5,605 tests, build, API check: exit 0. `api:update` run (the report grew by the four parts, `caption` and the signal; the one warning is the forgotten `FitFont` export that is on `main`).
- `node packages/kit-docs/scripts/generate.ts` (clean kit): 891 docs generated, 786 example bundles typechecked: exit 0.
- Kit probe, `ONLY=container`, both engines, 1440x900 and 1280x800, `FONT_DELAY_MS=40`: the geometry checks of the new parts pass; the only failure is `page errors: 404 …/missing/plugin-icon.svg`, which `main` has too. Its first run found real defects that were fixed: PathTree and SensitiveValue rows were 25 px high (padding given back), Matrix's upright heading used the wrong axis for its cap, the SensitiveValue check compared the button's absolute position (now relative to the part's corner).
- Full kit probe, both engines, every viewport (`env -i … FONT_DELAY_MS=40 node packages/kit/probes/kit-probe.mjs`; load averages 19.9, 28.8, 28.3 when it started and 33.6, 34.9, 32.1 when it ended): 43 failures. `main` has 39 (measured the same way in a detached worktree of `origin/main` at load 22 to 28): the same 39 lines are here and nothing else of them changed (`MiddleEllipsis/*: selecting the name copies ""` for 8 examples in 2 engines at 2 viewports, WebKit `commands`: a pinned column left its edge at 1440, 1280 and 1024, and the 404 for `missing/plugin-icon.svg` with a WebKit ResizeObserver loop). The 4 additional lines are WebKit `busy timeline … expected refresh, then loader` and `the loader does not turn` at 1440x900 and 1030x720. That check is the one-second timer of `useCommand` (`LOADER_DELAY_MS`), which this change does not touch, and it fails in a different way for the same build in each run on a loaded machine: five re-runs of `ONLY=busy` (two while the root tests ran, three at load 20 to 25) gave an overrun of 1329 and 1307 ms against a bound of 1300, a loader that did not show in the window (three times), and 2 clean runs of 3 at the quieter load. Not compared against `main` at the same load [INFERENCE: a timing flake of the machine's load, not a regression].
- `task check:ui-typecheck`: exit 0. `pnpm exec eslint ui-next packages/kit --report-unused-disable-directives`: exit 0. `pnpm lint:ui-policy`: ok. `pnpm lint:css`: ok.
- Root `pnpm test` (`env -u CI`): 670 files passed, 1 skipped; 15,704 tests passed, 3 skipped (58 s).
- The checks that the review of `callAction` lists, after the documentation edits: the runtime's `callAction.test.ts` and `v1.test.ts` (25 tests) and the loader's and the host's `importBundle.test.ts`, `shared.test.ts` and `extensionRuntime.test.ts` (62 tests) pass; `GOWORK=off go test -count=1 -run TestTheOptionsHandedToWailsSetNeitherLoggerNorLogLevel .` is ok and `GOWORK=off go vet ./backend/pkg/plugin/` is clean (the Go edits are comments only); `pnpm --filter @omniviewdev/vite-plugin run test` with a private `TMPDIR` (the package's `node:test` suite, which covers `extensions-v1.test.ts`): 83 tests, 82 passed, 0 failed, 1 skipped, exit 0.

## Screenshots

`docs/ui-next/status/CV2/`, Chromium, 1440x900, dark (`void`) and light, from a production build of the parts page (`ui-next/parts`): `LevelMeter`, `PathTree`, `Matrix`, `SensitiveValue` (covered) and `SensitiveValue-revealed`, `Timeline` (caption, windows, capped windows).

## Not verified

- Native WKWebView and the real host (rule 8): no run in a window or the browser server mode with the plugin; there is no plugin action to call yet. The parts were measured in Chromium and WebKit (Playwright), not in the Wails webview.
- The SEC1-style proof of Reveal (planted sentinels, a heap and frames scan, the inspector's log) was not run: it needs `kubernetes.secret-value.v1`.
- Rule 36: the independent review of `SensitiveValue`.
- The span half of the "nothing left behind" assertion of `callAction` has no negative control.
- `ui-next/shell/probes/baseline-probe.mjs` (local only): not extended with fixtures for the new parts and not run.
- Windows and Linux. Dark and light were checked in screenshots, not in every probe check.
- The plugin's use of the parts (the plugin PR): `reveal` as a closure over `callAction` that passes the signal on (the input is `jsonToValue({ key })`, the answer is read with `valueToJSON` as `{ key, size, encoding: 'base64', value }`), `Timeline`'s `caption` instead of the hand-drawn Start/Run/Stop captions, and the plugin's own bug found in review (P2, "Stop timeline sends signal at 0 s while preStop runs") are the plugin's to do.

## Backend catalog

- B-34, host half: closed by this PR (`callAction`). Open: the plugin's `kubernetes.secret-value.v1` (Go; the plugin PR), and `docs/ui-next/backend-catalog.md:44` still says "open" until the lead records it.
- Whether the MCP relay may publish a value-revealing action (I1) and whether the action must refuse a request with no incarnation (I5) belong to the plugin PR and the relay; see `SEC1.md`.

## Dev tools

- Probe: `ALL_VIEWPORTS` knows `1280x800` (opt-in: `VIEWPORTS=1440x900,1280x800`; defaults unchanged) and `containerPartsV2` measures the new parts and the Timeline additions wherever `containerParts` runs and in `ONLY=container`.
- Throwaway, deleted: a screenshot script for the parts page, a zoom script, a Timeline prototype page, a mutation script for the negative controls, a detached worktree of `origin/main` for the baseline probe.

## Runtime (B-34), from the runtime agent

### Progress

- 2026-12-08: read the design (sections 6 to 10), `status/SEC1.md` (Reveal), `FM1.md`, `K2c-1.md`, `ui-next/shell/core/fields/README.md` (B-34), `useResourceActions.ts`, `resource/v2/client.ts`, `connection/connectionReadiness.ts`, `resource/v2/delete.ts` (the closest precedent) and the loader and contributor copy of the entry.
- 2026-12-08: red tests committed first (`b603dbb01`, `test(runtime): a one-shot callAction in ui/v1, red`): `callAction.test.ts` (22 tests), the entry's name list, the contributor copy (withheld), the packager's refusal by name and the loader's owner binding. Red on the missing module and the missing name.
- 2026-12-08: `callAction` written (`3821a2b3b`); the tests are green; API report +61 lines, none removed; two changesets; the extension docs name the withheld call.

### Decisions

- `callAction({ pluginID, request, signal? }): Promise<Value>` in `@omniviewdev/runtime/ui/v1` (a MINOR addition, rule 4). `request` is the host's `ActionRequest` as it is (connection, action id, `input` as a `Value`, and `reference` (incarnation included) or `typeTarget`); the answer is the host's `Value` (`jsonToValue` and `valueToJSON` are in the same entry). Types added: `CallActionOptions`, `ActionRequest`, `TypeActionTarget`, `ActionDescriptor`, `ActionScope`.
- One shot: the host's finite `Action` and nothing else. No query client, no invalidation, no notification, no activity record (`StartResourceAction` and `StreamAction` are never called), no copy, no memo: two presses are two host calls and each caller gets its own answer.
- The connection is checked and never started, and fenced with `withConnectionReady(..., { pinGeneration: true })`, as `executeResourceDelete` does: no request goes out on a connection that changed after the call was made, and an answer that arrives after a change is dropped (`RESET_REQUIRED`, "Connection changed", without the answer). The route is pinned to the connection that was checked.
- A rejection is an `Error` that holds the host's public problem and nothing else (`parseAppError(error)` returns it): never the request, the answer, the text of a transport failure or a `cause`. A failure the host did not classify says "The operation could not be completed." The runtime does not scrub the host's own title or detail: the Go side admits provider text only through `PublicText` and uses fixed text for FORBIDDEN, UNAUTHORIZED, INTERNAL and PROVIDER_ERROR (`backend/pkg/apperror/resource.go`).
- `signal`: an aborted signal rejects with its own reason at once (also while the readiness check is pending: nothing is sent afterwards), cancels the host call when one is in flight and delivers nothing that arrives later. Aborting a finished call cancels nothing.
- A rejection after the request was sent does not say the action did not run (the wire does not name the stage; a result that fails the host's validation or arrives on a changed connection is a rejection too). The doc comment says so.
- Contributors: the call is withheld from the contributor's copy of the entry (`extensionRuntime.ts`, `Withheld`) and the packager refuses a named import of it (`module.ts`), as for `pluginData`. A plugin's own page gets a `callAction` that runs only for its own plugin (FORBIDDEN otherwise) and under the page load's signal, as `resolveResourceSchema` does (`ui-next/plugins/loader/importBundle.ts`; the link-both-signals code is now one helper, `underLoad`, used by both). Not served to a registry with no owner (`shared.ts`).
- No consent and no user-activation check in the runtime: the press is the consent (owner decision); governance for `Dangerous` actions, if the host adds it, is the host's (SEC1).
- No Go change, no `task bindings`: `ServiceWrapper.Action` is the existing, classified method. (This PR's Go changes are comments only: the second reason of the Wails log guard.)

### What ran

- `pnpm --filter @omniviewdev/runtime run build` (its `check-ui-v1.ts` graph check: source 88 files, declarations 40, module 7 files at 257,763 B; one file and 1,262 B more than before): ok. `api:update`, then `api:check`: exit 0.
- Order of CLAUDE.md: runtime built, then `pnpm --filter @omniviewdev/vite-plugin run build` (generate-shims, check-shims): 34 shims, none of the tracked ones changed (`ui/v1` is not a shimmed entry: `SHARED_PACKAGES` holds the main entry, `/api`, `/runtime` and `/models`).
- The runtime's suite as CI runs it (`node ../../node_modules/vitest/vitest.mjs run --configLoader runner`, started with `env -u CI`): 78 files and 1,465 tests passed, 1 skipped (the C02 corpus file: with `CI=true` in the shell it throws on import for want of the Go corpus; the environment, not this change).
- Root `pnpm test`: 670 files passed, 1 skipped; 15,700 tests passed, 3 skipped (41 s). `ui-next/plugins`, `ui/features/plugins` and `ui-next/shell/core/fields` alone: 183 files, 4,605 tests.
- `tsc -p tsconfig.app.json`, `-p tsconfig.test.json` and the runtime's `typecheck`: exit 0 (TypeScript 7.0.2). eslint on `packages/omniviewdev-runtime/src`, `packages/omniviewdev-vite-plugin/src` and `ui-next/plugins`: 0 errors, one warning that is on `main` (`PluginContextProvider.tsx:79`). `pnpm lint:ui-policy`: ok. `node --test scripts/react-compiler.test.mjs`: 13 pass.
- `pnpm --filter @omniviewdev/vite-plugin run test`: 83 tests, 82 pass, 1 skipped, with a private `TMPDIR`. With the machine's own, `extensions-dev.test.ts` ("nor anywhere else") fails, also when run alone: its `leftovers()` lists every `omniview-dev-page-*` directory in the shared temp directory, which earlier page builds on this machine left there [INFERENCE: not traced to a run]. It passes with a fresh `TMPDIR`; nothing in this change writes there.
- Negative controls (rule 28), planted in `callAction.ts` one at a time, each caught by the test named for it: no generation pin (the pre-dispatch fence and the host-words refusal), the raw error passed through (7 tests), dispatch after abort, the route not pinned, no cancel of the host call, the generic problem after a change, an answer kept in a module map ("keeps no copy"), a call to the activity service, `console.error(cause)`. The last went undetected the first time: the scan `JSON.stringify`-ed the logged Errors, which prints `{}`. It reads logged errors as it reads thrown ones now, and the fault is caught.
- The control of "nothing left behind": the same surface with the main entry's `useExecuteAction` leaves 2 mutations in the query client after unmount, 1 invalidation and 1 notification that carries the provider's sentence; `callAction` leaves 0, 0, 0 and 0. It asks the host for the connection's readiness check and for `Action`, and for nothing else (the transport sees no other method and emits no event).

### Not verified

- The real surface (rule 8): no run in the host (browser server mode or native window), because there is no plugin action to call yet (`kubernetes.secret-value.v1` is the plugin PR; the fixture plugin declares no action, so the seam has no scenario for it). The host's finite `Action` path (Go) is unchanged and was not run.
- SEC1's "five minutes" life of a mutation (TanStack's default) is not measured: the control shows only that the result is held after the component has gone.
- A page that calls it with a `dangerous` action gets no consent step (decided above).
- Windows and Linux.

### Backend catalog

- B-34, host half: closed by this PR (`callAction`). Open: the plugin's `kubernetes.secret-value.v1` (Go; the plugin PR).
- K2c-1's wider need, an action hook that also refreshes the page's own live source, is NOT this: `callAction` invalidates nothing, by design; a caller that wants fresh data refreshes its own source.
- `ui-next/shell/core/fields/README.md`, open question 1 (manual credential entry's `submit`): the primitive exists now (`callAction` with a `typeTarget` or a `reference`).

### Dev tools

- A throwaway worktree of the branch for builds and tests (so the shared tree's `dist/` and the kit's work in progress stayed untouched), and a script that planted each fault in `callAction.ts` and ran its test file. Both were deleted.
