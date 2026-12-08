# CUP1 · The Credentials page says why a credential fails, shows the chain, and stops cutting its words

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-polish`, branch `feat/credentials-page-polish`, cut from `origin/main` `20644cf03`. PR: <https://github.com/omniviewdev/omniview/pull/999> (non-draft).

What a native-window check of the page (CU1 and CU2) found wrong with it, and what this PR changes. The page stays read-only; no file outside the page's folder, its probe and the probe's unit changes in this PR. The production files are all in `ui-next/shell/credentials-page/` and one concern (what the page says of a credential and of what it is made of), so they are one PR rather than a stack: `core/types.ts`, `core/read.ts`, `core/leases.ts`, `core/words.ts`, `core/model.ts`, `catalog.ts`, `CredentialsList.tsx`, `Detail.tsx`, `store.ts` (one line of wiring in `CredentialsPage.tsx`).

## What was wrong, and what is now true

1. **A failure of an input read "Last failure: Unknown".** The host says eight ways a lease failed or was stopped (`credential_issued.go`: `unavailable`, `access-required`, `not-configured`, and the five added later: `sign-in`, `refused`, `rejected`, `input-gone`, `input-sign-in`); the page knew three. Now every word has a label and one line that says what is at fault and the one thing that helps, and an input failure names the input: "“vault login” can't be used. Replace it or unlock the keychain." (the credential the input reads, by its label, where the page lists it; else `Input “login”`). A word of a newer host is "Other", never "Unknown". `leases.test.ts` reads the host's Go source and fails for a failure the host says that the page has no words for, which is how this defect came in. A credential its target rejected says "Its target rejected it. Replace it." (it named no action).
2. **The chain was invisible.** An issued credential reads credentials of its issuer's plugin (`issued.inputs`, `issued.lease.input`: the service already answers both, so there is no backend gap). The page now draws it both ways: the detail of an issued credential has an **Inputs** section (each credential it reads, by name, state and the input it fills; choosing one shows it), and the detail of a credential has the issued credentials that read it in **Used by**, beside its connections. The table's Used by counts both ("3 recipes"), the Use filter and the search know them. An input whose credential the issuer's plugin no longer holds is "Missing credential"; one whose plugin was not read yet claims nothing.
3. **Used by kept the state it first read.** The page followed the window's connections as they moved (and still does, from the host's events), but read them only when the window did. It now asks the window to read its connections when it is shown and when a person refreshes (`store.ts`: `connections.refresh()`), as the Home page does, so a connection that changed while the page was off the screen, or whose event was not heard, is not shown as it was. Nothing is read for the `credential/*` events.
4. **Words were cut.** The Kind column (76 px) cut "Entered" to "Enter…": it is 92 px. In the detail, a long connection name and its state word shared a line of a list row, whose trailing cell is a third of the line, so "Connection failed" was cut: the state is now under the name, with what the thing is to the credential ("Needs attention · Input login", "Connected · Slot deploy"). The Id wrapped over two lines in a 232 px column: it is the kit's `MiddleEllipsis` in the facts, one line, cut in its middle, whole to a reader and a copy.

## Not done yet (the next stacked PRs)

- **The reason a connection was refused** (a target or audience mismatch of the credential) is not on the credential's Used by: the window's connection store keeps the host's line only if it is 200 characters or fewer, and drops its error code; the host's sentences for these refusals are longer. The store needs to carry the code (`ui-next/plugins/host/connections/`, three files), then this page words it.
- **The "Updated" notice after Refresh** is the shared list page's acknowledgement of a Refresh (`ui-next/page/useRefreshFeedback.ts`), drawn for every list. Dropping it for this page needs an option on the shared page.
- **Enter, replace and delete a stored credential** (CU3) is the next PR.

## Screenshots

What the probe draws (`SHOTS=<dir>`) and a crop of the detail, dark theme: the real window with this page over the credential service in memory. The store has an issuer's plugin (Delta Vault) that holds a login its target rejected, three issued credentials that read it, one whose login was deleted (it has a long Id) and one whose lease failed for want of it.

| What | Chromium | WebKit |
|---|---|---|
| The list at 1280 x 800: Kind words whole, "3 recipes" for the login | ![](CUP1-assets/filled-chromium-1280x800.png) | ![](CUP1-assets/filled-webkit-1280x800.png) |
| The login: its target rejected it, and three issued credentials read it (1440 x 900) | ![](CUP1-assets/detail-vault-login-chromium-1440x900.png) | ![](CUP1-assets/detail-vault-login-webkit-1440x900.png) |
| An issued credential that reads it: Inputs (1280 x 800) | ![](CUP1-assets/detail-deploy-token-chromium-1280x800.png) | ![](CUP1-assets/detail-deploy-token-webkit-1280x800.png) |
| A lease that failed for want of the login: the line names it (1440 x 900) | ![](CUP1-assets/detail-preview-token-chromium-1440x900.png) | ![](CUP1-assets/detail-preview-token-webkit-1440x900.png) |
| The login was deleted; the Id is one line (1280 x 800) | ![](CUP1-assets/detail-release-token-chromium-1280x800.png) | ![](CUP1-assets/detail-release-token-webkit-1280x800.png) |

## What the presentation is, and why

1. **The state word stays the host's.** A lease that is still served says Active even when its next lease cannot be made; what a person must do is the notice's one line, which names the input. A failure the host retries by itself (`unavailable`) is only the Lease section's "Last failure"; one that needs a person (`access-required`, `not-configured`, `sign-in`, `refused`, `rejected`, `input-gone`, `input-sign-in`) is the notice and asks for attention.
2. **The chain is two sections of the detail, not a new view.** Inputs and Used by are lists of the kit's `ListRows`; a credential the page lists is a button that shows it. The graph of CU6 is not started.
3. **The state is on the second line of a list row.** The kit's trailing cell is at most a third of the line and clips; the glyph and the word are a state a person came to read, so they are not put there.
4. **The detail draws its own facts and notice** (children of the kit's `InspectorPanel`, in the order the panel draws them: facts, notice, sections) because the panel's fact rows take text only and the Id needs `MiddleEllipsis`.

## What ran

From this worktree. `uptime` before the final probe: load 26 25 20 (other agents share the machine).

- `vitest run ui-next/shell ui-next/plugins/host ui-next/page`: 438 files, 11,811 tests pass. The page's folder: 13 files, 228 tests (30 new: the readers of the inputs and the new failure words, the words held to the host's source, the chain in the model, the page's detail and table for it, the connections read when shown and on Refresh).
- `tsc` for both root projects, `pnpm exec eslint ui-next/shell/credentials-page ui-next/shell/probes scripts/ci/probe-units --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`, `pnpm --filter @omniviewdev/kit run verify`, `node --test scripts/react-compiler.test.mjs`, `node scripts/ci/probe-shards.mjs check`: exit 0.
- The probe from a clean environment (`env -i`, `FONT_DELAY_MS=40`), WebKit and Chromium at 1440 x 900 and 1280 x 800: every section passes in both engines (77 s in all, at a load of 26).
- The four new negative controls (`kind-cut`, `line-cut`, `id-wrap`, `chain-hidden`), each detected with its assertion on and passing undetected with `ASSERTION_OFF=<its assertion>` (rule 28). The existing `tall-row` control (a 30 px countdown) also trips the new `layout.cut`, which follows from the same fault, so its `allowed` list has `layout.cut`; every control of the unit (`credentials-controls-boxes`) was run at this head.

## Not verified

- The page was run over the in-memory twin, not over the real host's credential service, and the connection reads were run over a fake connection store: that the host's `credential/*` and `connection/status` events reach a window as the page expects, the native window (WKWebView) and Windows are not verified.
- Item 3 was not reproduced on the real host. What the page can do about a "Connected" that is stale is read the list when it is shown and when a person refreshes; a connection whose credential has gone is still "Connected" until the host's own health check says otherwise (it asks every 30 s and says a loss after two failed checks), and the page does not say more than the host does.
- The seam and the kit, table, fonts, tooltip, strip, rail and detail probes of rule 17 and the full root `pnpm test` were not run (the change touches the Credentials page, its probe and its probe unit only).

## What was decided

- **The failure's label for `input-sign-in` is "Input can't be used"**, not "needs sign-in": the host says it is a credential the service rejected or a locked store. Its line gives both ways out, "Replace it or unlock the keychain.": the locked store has a panel of its own, but the line can be read between an unlock and the host's next attempt.
- **"Recipe" is the word of the table's Used by** for an issued credential that reads a credential ("3 recipes"); the rest of the page says "issued credential" (the Kind). It is the host's own word for what an issued credential is (`credentialhost.Recipe`).
- **A failure this version cannot name is "Other"** with one line saying so, and asks for no attention.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: the filled scene reads the chain, the Id and the cut words (`DETAIL_READ`, `SELECT`, `layout.cut`, `layout.id`, `scene.chain`) and the four controls above. `scripts/ci/probe-units/credentials.mjs` and its manifest entry list them.
- `ui-next/shell/credentials-page/testing.ts`: `issued({ inputs })` for an issued credential that reads credentials, the filled world's login and its readers, and `fakeConnections().reads()`.

## Backend catalog

None. The service answers what the chain needs (`CredentialIssuance.inputs`, `IssuedLease.input`).
