# CU4B · The connections' side: the slots of each connection and what is bound to them

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-cu4`, branch `feat/credentials-page-connections`, stacked on `feat/credentials-page-bindings` (CU4, PR #1018), which is stacked on `feat/credentials-page-multiline` (CUP6, PR #1015). PR: <https://github.com/omniviewdev/omniview/pull/1019> (non-draft). It is the other half of CU4: the first starts from a credential, this one starts from a connection. After the review of the stack (`cred-ui-1015-1020`) it was rebased onto the fixed CU4 (S1 and S2, `CU4.md`), onto `main` `7da5123ab`, and the second fix is made here for this side too (below).

## What changes

- **The header's Connections command** (between New credential and Refresh, in the credentials' list) opens the connections' side of the same page, and **Credentials** goes back. The page opens on the credentials. Where the design has kit `Tabs` (they arrive with the broker view, CU6), a tab strip would add a row of 40 px and a Tab stop to a page whose header, filter bar and table are the host's list page's; a command in the header is what its other commands are.
- **The list**: one row for each slot of each connection of a plugin that keeps credentials (`core/slots.ts`): the connection by name with its plugin under it, the slot, what is bound to it and where it stands. It is the host's list page, as the credentials' list is: its search, a filter bar with State (**Needs binding**, **Problems**, Ready), Plugin and Slot, a sortable table and the footer count ("11 Slots").
  - A slot nothing is bound to says **Not bound** in the words of an idle state, not of a fault (a plugin may find its credential itself), and the filter "Needs binding" finds it. A slot that is bound says its credential's state (Ready, Active, Renewing, Needs attention...); **Missing** is a binding whose credential is gone, **Damaged** a credential or a connection's record of bindings that fails authentication, and a connection the host refused to start on what is bound is a problem too.
  - What is bound comes from the credential rows' own Used by, so the two sides cannot disagree; what is not is every slot a running plugin declares for a connection the window lists. A binding of a connection the window does not list is a row all the same (**Unlisted connection**), so that it can be seen and cleared.
- **The detail** of the slot on screen (360 px, as the credential's): the plugin, the connection, the slot, what it takes (the host's words for the SDK's types) and its credential; the reasons it is in trouble in a notice, and why the host refused to start the connection, in the page's words. **Choose…** (it binds a slot nothing is bound to and changes one that is bound) and **Clear** go through the same sheet that asks first (`BindSheet`: "Bind credential" for a slot nothing is bound to, "Change credential", "Clear credential"), with Apply at the next start by default and Now only for a connection that runs. A connection's damaged record of bindings has no slot to choose for: it has Clear alone. A plugin that does not run is asked nothing.
- **A Choose… or a Clear from here is made on what the slot holds as the host says it as the person confirms (S2).** The sheet is the one of the credentials' side, and a `Change` or `Clear` of a slot's detail is opened on what the slot held then: a credential, or nothing for a slot that was not bound. When another window changes that, the sheet says "Changed meanwhile. Now: deploy token." (or "Nothing is bound now."), its button is off ("The slot changed meanwhile."), nothing is asked of the host, and the slot's row and detail follow the window's own read. As the person confirms, the store asks the host what the connection's slot holds (the same re-read as CU4's) and asks for no change when it is not what the sheet showed. A Change is off while the choice is the credential bound now. What `CU4.md` says of S1 (a bind that replaces says so, with Replace and both names in the outcome) holds for a Choose… that binds a slot another window has bound meanwhile: it is refused, not replaced.
- **How a change ended** is the same panel of the main area, with Done, which replaces the list and the detail of either side; Done goes back to the side the person was on.

Files, all in `ui-next/shell/credentials-page/`: `ConnectionsView.tsx`, `ConnectionsList.tsx`, `SlotDetail.tsx`, `core/slots.ts` (the rows), `hooks.ts` (what each plugin declares, `useSlotDeclarations`), `catalog.ts` and `source.ts` (the filters and the source of the second list), `BindSheet.tsx` (its modes now say what a slot is bound to, so that it serves both sides), `CredentialsList.tsx` (the command), `CredentialsPage.tsx`, `Detail.tsx` (`statusOf` is shared), `core/words.ts` (`SLOTS`), the tests, `ui-next/shell/probes/credentials-probe.mjs` with its unit and the manifest. No shared file, and none of the rail agent's.

## Rules this keeps

- A connection's key is what the host is asked by and it is drawn nowhere: not in a cell, a label, a value or an attribute. The row's own key holds it and is the table's, not the page's markup; a test and the probe search the markup, and a negative control puts one in an attribute.
- What a plugin declares (a slot's name, the types it takes) is plain text before it is a row, as everywhere else on the page.
- What each plugin declares is read **only while the connections' side is shown**, one plugin after another, and kept: the credentials' side reads none of it (the page's idle cost is unchanged), and coming back from a change's panel reads nothing again.
- Nothing is asked of the host before the sheet is confirmed (the same sheet, the same rules as CU4).

## Backend gaps

None for this. The damaged record of a connection the window no longer lists still cannot be cleared (CU4.md says why: it is a new method over the credential store, not the smallest read); here it is the row "Damaged binding record" of a connection the window lists, which has Clear.

## What ran

Clean environment (no `ENGINES`, `VIEWPORTS`, `NEGATIVE_CONTROL`, `REPORT` or `DIST` except where a command says), the kit built with `OMNIVIEW_UI=next`, load average 25 to 50 on a shared machine.

- `pnpm exec vitest run ui-next/shell/credentials-page`: 17 files, 361 tests (347 on CU4; 341 and 334 before the reviews). CodeRabbit's review of #1018 gives this side one more: the slot detail's Choose… and Clear take the focus before their sheet opens, and the shared sheet's other fixes (Replace for every occupied slot, Now as the window says it now, Cancel waiting while a change runs, the outcome taking the focus) hold here too. The review's four are the page's, for the slots' side with two windows' worth of change (a Change from a slot's detail, a Choose… for a slot nothing was bound to, a Clear, and a race at the confirm). The first version's: The new ones: `core/slots.test.ts` (7: every slot of every connection with what is bound and nothing for what is not, one row for a slot, the problems, the refusal, the damaged record and the unlisted connection, a plugin that is not asked, the order) and the page (`CredentialsPage.test.tsx`, 7: the two sides and when declarations are read; the 11 rows by name with no key in the markup; the search; Choose binds a slot nothing is bound to; Choose changes a bound slot and Clear clears one; Clear alone for a damaged record, Choose and Clear for an unlisted connection; the refusal in the detail). Two older tests changed for the new header command (the Tab order and the controls the page draws).
- `pnpm test` (the whole root suite) ran on the first version of this PR (666 files, 15,473 tests pass, 3 skipped); on the rebased and fixed head the run was the page's folder and the commands below, and CI runs the rest. `pnpm exec tsc -p tsconfig.app.json --noEmit` and `-p tsconfig.test.json`, `pnpm exec eslint ui-next/shell scripts/ci/probe-units --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. `node --test scripts/ci/probe-shards.test.mjs scripts/ci/changes.test.mjs scripts/react-compiler.test.mjs` (they read the manifest and admit the files to the compiler): 133 pass.
- The whole probe, `node ui-next/shell/probes/credentials-probe.mjs` at this head (WebKit and Chromium at 1440x900 and 1280x800, the rail's section of #1016 and the fixed `bind` section of CU4 included): 46 runs, all ok, with the section `connections` (about 2.5 s a run) and axe on the connections' side.
- The new negative controls, each run alone with its assertion on and then off (rule 28): `choose-hidden` (the Choose… button of a slot's detail is not drawn) and `key-drawn` (a connection's key is in an attribute of the list) are detected by `scene.connections` and print NOT DETECTED with `ASSERTION_OFF='^scene\.connections'`, at this head.

## Screenshots

In `CU4B-assets/`, WebKit and Chromium, 1440x900 and 1280x800 (`<name>-<engine>-<viewport>.png`):

- `connections-list-*`: the connections' side: the 11 slots of the fixture, each with its credential and state, and the detail of the first.
- `connections-choose-*`: Choose… on a slot nothing is bound to (Review apps, deploy): the sheet reads the connection and the slot and offers the credentials the slot takes.

## Not verified

Not run against the real host or in the native window: the twin answers as the host's Go does, the slots are its declarations, and the connections are the fixture's. The filter bar's State filter was not driven in a browser: the rule behind it (`standingOf`) is a unit test, and the search that finds the same rows is a page test. Playwright's WebKit and Chromium only.

## README

The page's `README.md` is brought up to date in the top PR of the stack (#1020), once, for everything the stack adds, including this page's two sides.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: section `connections` (`SECTIONS=connections`), assertion `scene.connections` (and `a11y.axe`), controls `choose-hidden` and `key-drawn`; the helpers of the `bind` section (`asked`, `changedPanel`, `ends`) are now the file's. Units: `scripts/ci/probe-units/credentials.mjs` and `scripts/ci/probe-units.manifest.json`.
- `SHOTS=<dir> SECTIONS=connections node ui-next/shell/probes/credentials-probe.mjs` writes the screenshots above.

## Log

- 2026-12-08: the slot rows first (tests first), the list, detail and the page's second side, the probe section and its two controls.
- 2026-12-09: after the review (S2): rebased onto the fixed CU4 and `main` (`7da5123ab`); the sheet's change-meanwhile check follows `BindMode.current` (what the slot held when the sheet opened), and the store's re-read at the confirm takes `current`'s id; four page tests with two windows.
