# CU2 · The Credentials page resets the store

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-cu2`, branch `feat/credentials-page-reset`, cut from `origin/main` `55a6cbd7c` and rebased onto `cd44b6b9b`. PR: <https://github.com/omniviewdev/omniview/pull/992> (non-draft).

The one thing the page changes: the whole credential store, for a state that only a reset ends. **Reset store** is the action of the page's panel when the host says only a person ends the state (a key missing from the keychain, a keychain of another kind, a damaged store, a store written by a newer version, an unreadable list of erasures, and a build with no keychain), and of no other. It opens a kit `ConfirmDialog` (destructive tier) where the person types `erase credentials`; confirming calls the host's `ResetCredentialStore` and the page reads again. How it ended is shown in the main area, as the page already shows every state. The look of the merged page is unchanged.

## Screenshots

What the probe draws (`SHOTS=<dir>`): the real window with this page over the credential service in memory, dark theme, 1440 x 900 (the dialog also at 1280 x 800).

| Scene | Chromium | WebKit |
|---|---|---|
| A damaged store: the panel now offers Reset store | ![](CU2-assets/damaged-chromium-1440x900.png) | ![](CU2-assets/damaged-webkit-1440x900.png) |
| A build with no keychain: Reset store too | ![](CU2-assets/nokeychain-chromium-1440x900.png) | ![](CU2-assets/nokeychain-webkit-1440x900.png) |
| The confirmation: the phrase to type, Reset off | ![](CU2-assets/reset-dialog-chromium-1440x900.png) | ![](CU2-assets/reset-dialog-webkit-1440x900.png) |
| The same at 1280 x 800 | ![](CU2-assets/reset-dialog-chromium-1280x800.png) | ![](CU2-assets/reset-dialog-webkit-1280x800.png) |
| The store was reset (main area) | ![](CU2-assets/reset-done-chromium-1440x900.png) | ![](CU2-assets/reset-done-webkit-1440x900.png) |
| The host refused the reset (main area, Try again) | ![](CU2-assets/reset-failed-chromium-1440x900.png) | ![](CU2-assets/reset-failed-webkit-1440x900.png) |

## What the presentation is, and why

1. **No new text on the page.** The panel keeps its title and one line; the action is one button, "Reset store". The result and the failure are panels of the same kind as the existing states: "Store reset / Every stored credential is erased." and "Couldn't reset the store / You can try again." with Try again. No banner, no paragraph; `reset.short` in the probe holds every one of them to 80 characters.
2. **The dialog is the kit's, as it is.** `ConfirmDialog`, `tier="destructive"`, `tone="danger"`: one line of what it erases (the host's own wording: "Erases every stored credential and binding of every plugin on this installation."), the typed phrase, Cancel and Reset. Reset stays off (and says why) until the phrase matches; Enter in the field confirms only once it matches. While the host works the dialog stays, busy, with no Cancel; when the reset has ended it is gone and the main area says how.
3. **Offered for exactly the states only a reset ends** (`core/reset.ts`: `recovery: user`, which includes `no-custody` on a build with no keychain, where the host's own sentences offer it). Not for a locked keychain, a keychain that did not answer, a failed file system, or a store that can be used. The reset is never called by an event, a read, a retry, a route or a command: only the dialog's confirm.
4. **The result.** A reset that ended says so while there is nothing to list and the store is usable or has no keychain (a reset does not change that status); it stays until a person reads again (Refresh, Try again), which puts the store's own state back. A store that is still in a state only a reset ends shows that state, with the reset offered again.
5. **A failure.** A failed reset rejects with the error alone (`credential_service.go:201-239`), so the page reads the status afterwards, and shows "Couldn't reset the store" with Try again, which opens the same dialog whatever the status says now: a reset that failed may have erased the store's files and left the rest undone, so that the store reads as usable while the reset is owed, and the host says a failed reset is made again, which finishes it. A person's Refresh forgets the failure (the status is then what says whether to reset); the typed phrase still gates the call, and a store that can be used is refused a fresh reset. The host's long sentence is not shown: the page's one line is.
6. **While the reset runs the dialog stays**, whatever the host says of the store meanwhile (it tells the new status before the call answers). A status that cannot be read after a reset is the page's "Can't reach the store" panel with Try again, not "Store reset".

## What ran

From this worktree, on `57a6830d2` plus the status file. `uptime` before the final probe: load 14.2 9.6 8.7 (the run itself 13.0 9.5 8.7).

- `vitest run ui-next/shell/credentials-page ui-next/plugins/host` (VM pool): 129 files, 3,217 tests pass. The page directory: 13 files, 198 tests (the new ones: the pure rule `core/reset.test.ts`, the main area's panels `core/body.test.ts`, the store's reset `store.test.ts` (10), the page's reset `CredentialsPage.test.tsx` (15, including axe on the dialog and both panels), the call's argument `service.test.ts`, the words `core/words.test.ts`). Ten mutations of the product code (the guard in the store, the destructive tier, the rule, the status read after a failure, the hand-over of the dialog, the result's condition, the outcome, and the three fixes of the review below) each turned a test red.
- `tsc` (both root projects and the kit's), `pnpm exec eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`, `pnpm --filter @omniviewdev/kit run verify` (the vocabulary guard): exit 0. `node --test scripts/react-compiler.test.mjs` and `node --test scripts/ci/`: pass. `node scripts/ci/probe-shards.mjs check`: ok (129 units, 70 control units, 561 controls).
- The probe, `FONT_DELAY_MS=40` from a clean environment (`env -i`), WebKit and Chromium at 1440 x 900 and 1280 x 800: every section passes in both engines (scenes 4 s, axe 4 s, keyboard 1 s, idle 5.5 s, live 3.7 s, reset 8.7 s at the first viewport and 2.2 s at the second). The new `reset` section has nine assertions (`reset.offer`, `.dialog`, `.tab`, `.focus`, `.gate`, `.call`, `.result`, `.failed`, `.short`) over five flows: the states where it is not offered, a build with no keychain (reset, then Refresh shows the build's state with Reset store again), a damaged store (offered, dialog, Tab and Shift+Tab round the dialog, Escape returns the focus to the button, wrong phrases, the call once, busy, the result), and a damaged store whose first reset the host refuses (the panel, the status read, Try again, the second reset).
- The seven new negative controls (`reset-everywhere`, `dialog-wide`, `tab-escape`, `gate-open`, `reset-twice`, `result-hidden`, `reset-chatty`), each with its assertion on (detected) and with `ASSERTION_OFF=<its assertion>` (passes undetected, rule 28).

## Not verified

- The page was run over the in-memory twin, not over the real host's credential service: a real `ResetCredentialStore` (the keychain's behaviour, the files the host erases, the events it tells), the native window (WKWebView) and Windows are not verified. A run on the real surface (a development workspace with a store damaged on purpose) was not done.
- **An `isTrusted` guard is not in.** The kit's `ConfirmDialog` gives `onConfirm` no event, so the page cannot check it; and plugin code in this realm could call the binding itself in any case (the binding is imported privately and the audit gate denies the method to a remote view-only browser, as for the other changing calls). What is in: the only path to the call is the dialog's confirm.
- The seam and the kit, table, fonts, tooltip, strip, rail and detail probes of rule 17 and the full root `pnpm test` were not run (the change touches the Credentials page, its probe and its probe unit only).
- The pre-existing red of the list-page probe and of the seam on `main` (see `CU1.md`) was not looked at again.

## What was decided

- **The phrase is `erase credentials`**, the one the assignment gave (an earlier plan had `reset credentials`).
- **No counts and no second sentence in the dialog.** Counts of what is erased, a note that nothing is revoked at the services that issued credentials, and a note on the keychain were left out: the page says as little as it can, and the host's one sentence of what is erased is the dialog's one line.
- **Reset is offered by the host's recovery word, not by reason**: any state the host says only a person ends, including a reason this page has no words for.
- **The result panel is the page's own state, not the dialog's `result` phase.** The dialog goes when the host has answered.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: the `reset` section and the seven controls above (`SECTIONS=reset`, `SHOTS=<dir>` writes `reset-dialog`, `reset-done`, `reset-failed`, `NEGATIVE_CONTROL=<name>`, `ASSERTION_OFF=<regex>`). `scripts/ci/probe-units/credentials.mjs` and its manifest entry: a fourth unit, `credentials-controls-reset`.
- `ui-next/shell/credentials-page/testing.ts`: the twin's `reset` (tells the host's events, erases, tells the status if it moved; `fail('reset', undefined, error)` refuses it; `hold('reset')` keeps it running).

## Backend catalog

1. TANGENTIAL · `backend/pkg/plugin/credential_service_types.go:93-103` (`CredentialStoreStatus`), `credential_service_errors.go:80-83`. Evidence: the status does not say whether this build has a keychain, so the dialog cannot say, for a build with none, that nothing can be entered afterwards (the host's own sentence does). Interim: the dialog says only what is erased. Same gap as CU1's item 5.
2. TANGENTIAL · `credential_service.go:225-239`. Evidence: a failed reset rejects with the error alone and the status comes only from a second call; the page reads it, as the host's comment says a window must. A binding that carried the status with the error would save the call.

3. TANGENTIAL · `backend/pkg/plugin/credential_reset.go` (a reset that failed after it erased the store's files), `credential_service_types.go:93-103`. Evidence: the status cannot say that a reset is still owed, so after a failed reset that left the store reading as usable the page knows it only until a person reads again (or the page is reloaded), and it has no reset action for a usable store. Interim: the failed panel's Try again opens the dialog whatever the status says. A status field for an unfinished reset would let the page offer it for as long as it is owed.

## Log

- 2026-12-08 worktree from `origin/main` `55a6cbd7c`; `pnpm install`, `OMNIVIEW_UI=next task packages`.
- 2026-12-08 `core/reset.ts`, the seam's `reset`, the store's `reset` (outcome, `resetting`), the panels, `ResetDialog.tsx`, the twin's `reset`; tests (VM pool); the probe's `reset` section and seven controls; the status file.
- 2026-12-08 rebased onto `cd44b6b9b`; checks above run; PR opened (non-draft).
- 2026-12-08 CodeRabbit's three comments: a status that could not be read after a reset is no longer "Store reset"; the dialog stays while the reset runs; a failed reset can be made again whatever the status says (the page's session only: see the backend catalog); each with a test and a mutation that turns it red. CI: `PluginsPage` "renders the README and six sections" failed once in `UI component tests` (a `findByRole` that timed out at 1,055 ms; the file is not in this change and passes here three times in three): rerun.
