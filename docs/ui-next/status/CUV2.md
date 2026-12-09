# CUV2 · The Credentials page after the owner's native demo: a result no longer takes the page

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-v2`, branch `fix/credentials-page-demo-v2`, on `main` (`9188a5801`). PR: see the pull request that carries this file (stacked PRs follow for the rest of the list below).

The native demo of the credential broker (owner's test, `UI defects and rough edges`) found ten defects. Two belong to the connection refusal and the rail's icons (another task). This PR is defect 1 alone: **every result of a change blanked the page**.

## What changes

A bind, a change of a binding, a clear, Now, Ask again, a stored credential's create, rename, replace and delete, and the creation of an issued credential used to end in ONE centred panel with **Done** that took the place of the list, the detail and the header's list until Done was pressed. They now follow one pattern:

- The sheet (or dialog) closes and a short **confirmation** is raised as a toast of the shell's notices (the window's own layer, bottom right, 8 s, dismissable, and in the notification centre). The list, the detail and the header stay as they were. Severity follows what the host answered: success (bound, replaced with both names, cleared, restarted, created, renamed, values replaced, deleted), info (nothing changed, asking again), warning (saved but the connection did not start or stopped first, with why in the page's words).
- A **failure stays where it can be fixed**. The host's refusal of a bind or a clear is an error notice in the sheet, in the host's own sentence, with the sheet open and what was chosen kept. A refusal of the *store* (locked, damaged) still reads the status, so the main area says the store cannot be used. Ask again has no sheet, so its refusal is said in the detail, under the actions where the button was pressed (the host's own line, for that credential while its lease stands as it did, until it is pressed again), and in an error toast as well. The stored credential's sheets and dialogs already said their failures inside themselves and still do.
- Nothing outside the page changes: `store.ts` takes an optional `announce(outcome)` dependency and no longer holds a "change"; the page gives it the window's notices (`useMaybeNotices`). The outcome panel, its `Done` action, the focus effect and the `covered` flag of `StatePanel` are gone. A window with no notices raises nothing.
- The probe's fixture (`credentials-fixture.tsx`) lists `ui` among its plugins' capabilities. Main's `describePlugins` (CRR1) now gives no entry to a plugin that lists its capabilities and not `ui`, so the rail's Plugins group was empty and the `rail` section and its six controls timed out (rc 201 of `task local:probes -- credentials` on the rebased stack). It is main's change meeting the fixture, not this PR's; the fixture is the page's own, so it is fixed here.

Files, all in `ui-next/shell/credentials-page/` unless named: `store.ts`, `CredentialsPage.tsx`, `StatePanel.tsx`, `BindSheet.tsx` (the refusal Notice), `look.ts`, `core/types.ts` (`OutcomeSeverity`, `ChangeOutcome` is `{severity, title, line}`), `core/bindings.ts`, `core/issuers.ts`, `core/entry.ts` (`savedOutcome`), `core/body.ts`, `core/words.ts`; the tests of each; `README.md`; the probe `ui-next/shell/probes/credentials-probe.mjs`, `scripts/ci/probe-units/credentials.mjs` and `scripts/ci/probe-units.manifest.json`. Shared files: none.

## Not done yet (stacked PRs and notes follow)

- Defect 10, the bind sheet's button: one name (`Bind`) with the consequence beside it (`Replaces ci-token`).
- Defect 8, the new credential form: no plugin preselected unless there is one; Create is off until the required fields are valid.
- Defect 9, the rail's key from the Connections side back to the Credentials list (needs an additive hook in `plugins/host/hostPages.ts`).
- Defect 4, words: an issuer's rejected login is not about the keychain; no Ask again where the input is gone; a recipe after Ask again shows its real state.
- Defect 5, Used by: an expired or parked credential's connections say they cannot authenticate.
- Defect 2, a renewed lease's countdown that did not move in the native window: **not reproduced** in a real host in browser mode (the commands and what was seen are in `CUV2C.md`, in the last PR of the stack); decided and done here: a window shown again reads once (below). Not claimed as proven to be the cause: the native window was not run.
- Defect 7, Replace values pre-fill: a backend gap (below), not built.

## Backend gaps (catalog)

| Class | Where | What | Evidence |
| --- | --- | --- | --- |
| TANGENTIAL | `backend/pkg/plugin/credential_stored.go:235` (`CredentialInfo`) | The replace form cannot pre-fill the non-secret fields of a credential: no service call or `CredentialInfo` field carries the values of the fields a type declares non-secret (a username, a server, a region), only the declared names. Needed: a call, or a field of `CredentialInfo`, returning the non-secret values. | The page holds `CredentialInfo` and the type's declarations; neither has a value. The form therefore opens empty, as before. |
| TANGENTIAL (mitigated in the page) | `backend/pkg/plugin/credentialhost/lease_cache.go` `Observe`/`noteLocked`, `backend/pkg/plugin/credential_service_events.go` | Defect 2 (stale countdown after a renewal in the native window). The host emits: a renewal installs a lease, `noteLocked` tells the observer, the service emits `credential/lease_changed` (Go test `TestLeaseCacheEveryChangeOfStateIsNotedForTheObserverOnceAndABeginningOrEndOfARenewalIsNot` passes; Wails 3.1.0's emit path drops nothing that was read). A native webview that is hidden, occluded or suspended may be told nothing, and nothing replays it. | Decided, not reproduced natively: the page re-reads once when the window is shown again (`visibilitychange` to visible), so that what was missed is shown. Whether the native window drops events while hidden is not confirmed; a diagnosis there (log `credential/lease_changed` and `document.visibilityState` across a renewal, with the window visible, occluded and minimised) would settle it. |

## Rules this keeps

- **Visibility is not focus.** The page reads when somebody has a reason: it is shown, a person asks, the host says something changed, or the window is shown again after it was hidden (one read of everything, the status first, which never prompts; coalesced with any event read that is waiting). Never a focus, a timer or a hidden window. The ruling sits beside the no-read-on-focus rule in `core/plan.ts`, the page's `README.md` and the probe (`idle.focus`, `idle.visible`).
- A result is not a state of the page. A page state is something a person has to deal with (a store that cannot be used, nothing to list); a result is told once, and the page stays where the person was.
- A failure is said where the person can act on it: the host's own sentence, in the sheet that was open.
- Words stay short: a title of at most 32 characters and one line of at most 80 (`outcomeOf`, `savedOutcome`, tested), the credential's name cut by characters.

## What ran

Clean environment (no `ENGINES`, `VIEWPORTS`, `NEGATIVE_CONTROL`, `ASSERTION_OFF`, `SECTIONS`, `REPORT` except where a command says), `FONT_DELAY_MS=40`, load average 28 to 38 on a shared machine (`uptime` at the start of the probe runs: `0:07 up 8 days, load averages: 32.49 27.63 28.01`, and `0:11 ... 28.79 29.67 28.91`).

- `pnpm exec vitest run ui-next/shell/credentials-page`: 18 files, 451 tests pass. The outcome-panel tests are replaced by tests of the announced outcomes, the list that stays, the refusal in the sheet and in the detail (for Ask again), and the focus that stays with the control that opened the sheet; one test shows a renewal moves the countdown of the row and of the detail when the host says so, and not before; the window shown again is tested in the plan (`shown`), the store (one read with an event that was waiting, the status alone of a store that cannot be used, nothing once nobody listens, the notice of a stop put away once every list is read) and the page (a renewal never told shows after the window is shown again; a focus and a hidden window read nothing).
- `pnpm exec tsc -p tsconfig.app.json --noEmit`, `-p tsconfig.test.json --noEmit`: clean. `pnpm exec eslint ui-next/shell/credentials-page` and the probe files: clean. `pnpm --filter @omniviewdev/kit run verify`, `pnpm lint:ui-policy`, `node scripts/ci/probe-shards.mjs check` (130 units, 598 controls): ok.
- The whole credentials unit at this head, `task local:probes -- credentials` (every section, `idle` included, in WebKit and Chromium at 1440x900 and 1280x800, and every control of the credentials units with its assertion on): rc 0 (the count of units is in the pull request). The sections follow the new behaviour: after each result the list, the header and (where a credential is shown) the detail stay and a toast says it (`confirm.stays`, `confirm.toast`); a refused bind is said in the sheet with no toast (`scene.bind`, flow F); a refused Ask again is said in the detail (`scene.issued`); a focus and a hidden window read nothing and a window shown again reads once (`idle.focus`, `idle.visible`). The first run of the unit on the stack rebased onto main failed at the `rail` section for a reason of main's (the fixture's plugins listed no `ui`), which the fixture now lists.
- Negative controls of this PR, each run alone with its assertion on (must print `detected`) and with `ASSERTION_OFF` (must print `NOT DETECTED`):
  - `result-covers` (the old panel is put back in the main area when the first confirmation is drawn) -> `confirm.stays`: detected; `ASSERTION_OFF='^confirm\.stays '`: NOT DETECTED.
  - `toast-silent` (the window's toasts are not drawn) -> `confirm.toast`: detected; `ASSERTION_OFF='^confirm\.toast '`: NOT DETECTED.
  - `ask-silent` (the host's refusal of Ask again is not drawn in the detail) -> `scene.issued`: detected; `ASSERTION_OFF='^scene\.issued '`: NOT DETECTED.
  - `hidden-reads` (the page reads when the window becomes hidden) -> `idle.focus`: detected; `ASSERTION_OFF='^idle\.focus '`: NOT DETECTED.
  - `visible-silent` (the page does not hear that the window is shown again) -> `idle.visible`: detected; `ASSERTION_OFF='^idle\.visible '`: NOT DETECTED.
  - `result-covers` also trips `scene.bind` (the same fault: the panel in the main area is what a bind that was refused would show), so it allows both; `poll` also trips `idle.visible`.

## Screenshots

In `CUV2-assets/`, WebKit 1440x900 (`<name>-webkit-1440x900.png`), by `SHOTS=<dir> SECTIONS=bind,issued node ui-next/shell/probes/credentials-probe.mjs`:

- `bind-done`: ci-token bound to a slot: the toast "Bound" while the list, the header and the detail (now listing Review apps in Used by) stay.
- `bind-replaced`: dev-login replaces ci-token: two toasts, the detail of dev-login lists Staging.
- `bind-failed`: Now on a connection the host cannot restart on that credential: the warning toast "Saved, but it didn't start" with why.
- `bind-clear`: a dangling binding cleared: the toast "Cleared", the credential gone from the list.
- `bind-refused`: the host refuses a bind: the sheet stays open with the choices and says "Couldn't bind" with the host's sentence; no toast.
- `issued-created`: an issued credential made: "Created, Nothing is issued yet..." as a toast, the new credential in the detail.
- `issued-again`: Ask again on a credential the host stopped asking for: the toast "Asking again" and the credential's detail.
- `issued-ask-refused`: the host refuses Ask again: the detail says "Couldn't ask again" and the host's line under its actions, where the button was pressed, and the error toast says it as well.

## Not verified

Not run in the native window or against a real host: the twin answers as the host's Go does, and the toasts are the shell's own layer in the probe's real `PluginHost`. Not run: Windows, a locked or missing keychain on the native build, and the root `pnpm test` (CI runs it). Playwright's WebKit and Chromium only.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: sections `bind`, `connections`, `issued`; assertions `confirm.stays` and `confirm.toast` (new) with `scene.bind`/`scene.connections`/`scene.issued`; controls `result-covers` (its allowed assertions are `confirm.stays` and `scene.bind`: the same fault shows in both) and `toast-silent`; the rule of reads (`idle.focus`, `idle.visible`, controls `hidden-reads` and `visible-silent`) and the refused Ask again (`scene.issued`, control `ask-silent`). Units: `scripts/ci/probe-units/credentials.mjs` (`credentials-controls-boxes`) and `scripts/ci/probe-units.manifest.json`.
- `SHOTS=<dir> SECTIONS=bind,issued node ui-next/shell/probes/credentials-probe.mjs` writes the screenshots above.

## Log

- 2026-12-09 (review): `result-covers` allows `scene.bind`; a refused Ask again is said in the detail (`data-cu-part="ask-refused"`), with the toast kept; a window shown again reads once (`wantsAfter` `shown`, the store's `shown` dependency, the document's visibility by default), documented as the ruling beside the no-read-on-focus rule; tests of each; the probe's idle section follows, with `idle.visible` and the controls `hidden-reads`, `visible-silent` and `ask-silent`.
- 2026-12-09: the store's `announce`, the page's notices, the outcome panel and its `Done` removed, the host's refusal in the bind sheet; tests of the store, the core and the page for each; the probe's sections follow, with `confirm.stays`, `confirm.toast`, the refused-bind flow and the two controls.
