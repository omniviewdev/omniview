# CUV2C · The credentials page after the owner's native demo: the words of a failed input, Ask again, and Used by

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-v2`, branch `fix/credentials-page-demo-v2-words`, stacked on `fix/credentials-page-demo-v2-forms` (CUV2B, #1032), which is stacked on CUV2 (#1030). PR: see the pull request that carries this file.

Defects 4 and 5 of the owner's native demo (`UI defects and rough edges`).

## What changes

- **Defect 4a, a login the issuer rejected is not about the keychain.** The host says one word, `input-sign-in`, for an input credential the service rejected and for a store that is locked (`backend/pkg/plugin/credential_issued.go:718`). The page tells them apart by what it already holds: the input credential's own state (the service rejected it: it needs attention). `InputUse` has `rejected`; a rejected one says `“vault login” was rejected. Replace it.`; any other says `“vault login” can't be used now. Omniview tries again.` No line names the keychain: a locked store is the page's panel and its detail is never drawn.
- **Defect 4b, no Ask again where asking cannot help.** A recipe keeps its inputs for its life (`input-gone`), so Ask again is not offered for one whose input was deleted; the detail offers **New issued credential** (the sheet that makes one) in its place. Ask again stays for every other way the host stopped asking.
- **Defect 4c, a recipe left on Requesting with Needs sign-in under Used by after Ask again.** No separate change here: the row shows the lease state the host reported and follows its lease events. That it stayed on `Requesting` in the native window is the same symptom as defect 2, which #1030 now meets by reading once when the window is shown again (a window that was hidden may have missed the event); not proven natively. The `Needs sign-in` beside it was the connection's own last state: Used by no longer replaces it for a lease that has no fault of its own (below), and says the lease's state beside it.
- **Defect 5, Used by says what is known, and makes up nothing.** (The review of this PR: an expired lease is not "Can't authenticate".) Two facts, said apart: the connection's own state (the window's: Connected, Disconnected, Needs sign-in) and the lease's (the host's). A lease that does not back the connection now says so beside the connection's state, in few words from the host's meaning (`credential_issued.go`): `idle`, the host holds no lease (`No lease`: the issuer is asked when a connection bound to the credential starts); `expired`, the lease reached its expiry and no other has been made yet (`Lease ended`: the issuer is asked again when the connection next needs one, which the detail's banner says). `Connected · Lease ended · Slot deploy`; the connection keeps its own word. Only where the host cannot serve at all does the connection say `Can't authenticate`: a record it cannot read, a stored credential its service rejected, a recipe it stopped asking for with no lease left to serve (a parked one whose lease is still served keeps the connection's face), a credential that is gone, or a damaged record of a connection's bindings; the faces that already say it is not working (connecting, disconnected, failed) are left. All of it is read from the facts the page already holds.

Files, in `ui-next/shell/credentials-page/`: `core/leases.ts`, `core/model.ts`, `core/types.ts`, `core/words.ts` (`CANNOT_AUTHENTICATE`, `USED_LEASE`), `Detail.tsx`, `CredentialsPage.tsx` (the new recipe command is wired to the header's sheet), the tests of each, `README.md`; the probe `ui-next/shell/probes/credentials-probe.mjs`, `scripts/ci/probe-units/credentials.mjs` and `scripts/ci/probe-units.manifest.json`. Shared files: none.

## Not done yet

- Defect 2 (a renewed lease's countdown that did not move in the native window): **not reproduced** in a real host in browser mode, in Chromium and WebKit (section "Defect 2: the reproduction" below); decided and done in #1030: a window shown again reads once. No claim that this was the cause: the native window was not run.
- Defect 7 (Replace values pre-fill): a backend gap (`CUV2.md`'s catalog); not built.

## Backend gaps (catalog)

| Class | Where | What | Evidence |
| --- | --- | --- | --- |
| TANGENTIAL | `backend/pkg/plugin/credential_issued.go:718` (`IssuedFailureInputSignIn`) | One failure word for two causes (a rejected input, a locked store). The page tells them apart by the input's state; a field of the lease that says which would make the line exact where the input's state has not been read. | The page reads the input only where its plugin was listed; otherwise the line is the neutral one. |

## What ran

Clean environment, `FONT_DELAY_MS=40`, load average 5 to 33 on a shared machine (`uptime` at the start of the runs: `2:04 up 8 days, load averages: 20.69 13.94 13.61`, and for the whole unit ``2:08 up 8 days, load averages: 10.27 12.82 13.26``).

- `pnpm exec vitest run ui-next/shell/credentials-page ui-next/plugins/host`: 139 files, 3622 tests pass (the page alone: 18 files, 462 tests). New: `failureWords` for a rejected and for an unread input (and no keychain in either), `rowsOf` for what the connections that use a credential say (the host cannot serve: parked with no lease, a stored one that was rejected, unreadable, damaged, gone, a damaged record of bindings; an ended lease and one never made said beside the connection's state, none made up; every other state keeps the connection's own word), the detail for a recipe whose input was deleted (no Ask again, a new issued credential that opens the sheet) the lines of Used by on the page, and the focus the recovery button takes before it opens its sheet (a Mac pointer click does not focus a button, so Cancel gave the focus to nothing).
- `tsc` (app and test projects), `eslint` on the page, the host pages and the probe files, `lint:ui-policy`, `probe-shards check` (605 controls): ok.
- The whole credentials unit, `task local:probes -- credentials` (every section in WebKit and Chromium at 1440x900 and 1280x800 and every control of the credentials units with its assertion on) at this head: 52 units pass, rc 0 (the stack was rebased onto main `afe1f89db`; 02:07 to 02:15).
- Negative controls of this PR, each alone with its assertion on (must print `detected`) and with `ASSERTION_OFF='^scene\.used '` (must print `NOT DETECTED`): `used-connected`, `used-bare` and `used-invented`: all three detected on, and NOT DETECTED off.

## Screenshots

In `CUV2C-assets/`, WebKit 1440x900 (`<name>-webkit-1440x900.png`), by `SHOTS=<dir> SECTIONS=issued node ui-next/shell/probes/credentials-probe.mjs`:

- `issued-recreate`: the detail of a recipe whose input was deleted: Bind, New issued credential and Delete, no Ask again, and the line that says what helps.
- `issued-used`: the detail of an expired recipe bound to a connection that runs: Used by says `Connected · Lease ended · Slot deploy`, the connection's own state and the lease's, apart.

## Not verified

Not run in the native window or against a real host (the twin answers as the host's Go does); the root `pnpm test` is left to CI. Whether a person reads `Lease ended` and `No lease` as the host means them was not tried with one. A recipe's `Requesting` state after Ask again and a renewal's countdown in a real host: see defect 2.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: sections `scenes`, `issued`; assertions `scene.chain`, `scene.issued`, `scene.used`; controls `used-connected` (a connection under a credential the host cannot serve says Connected), `used-bare` (the lease's word is not drawn) and `used-invented` (an ended lease says it cannot authenticate), each for `scene.used`. Units: `scripts/ci/probe-units/credentials.mjs` (`credentials-controls-boxes`) and `scripts/ci/probe-units.manifest.json`.

## Defect 2: the reproduction

Own throwaway workspace (`tryit`, a collection and `HOME` under `/tmp`, never the owner's demo), started with `omniview-dev workspace up tryit --mode browser --live-frontend=false --watch=false` and `OMNIVIEW_UI=next OMNIVIEW_KUBERNETES_CREDENTIALS=1 FAKEVAULT_CA_FILE=<ca>`. Sources: the host at `fda133ad0e` (CUV2B's head), the Kubernetes plugin at `feature/ui-next` `c5cdc7029e`, and a copy of `e2e/fixtures/fakevault`.

1. A kubeconfig whose cluster is the fixture endpoint (`server: https://127.0.0.1:18200`, `certificate-authority: <ca>`), set as the plugin's `kubeconfigs` setting; the plugin restarted.
2. `credentials create-issued --plugin kubernetes --issuer-plugin fakevault --issuer token --label "fixture token" --parameters-file <{"candidate":"renewable","maxLeaseSeconds":"30"}>`; `credentials bind ... --slot access --apply next-start`; the connection started with the runtime call `StartConnection`, which answered 422 (the endpoint is not a cluster) as `docs/development-cli.md` says, and the lease was issued at that start (`credentials list`: `active`, an expiry).
3. A Playwright page on the Credentials page (1440x900), sampled every 3 s, the row's `Active in Ns` against `credentials list --plugin kubernetes`' expiry: Chromium 34 samples (about 100 s), WebKit 24 samples (about 70 s).

Seen: the host renewed about every 22 s (`06:41:30Z`, `06:41:52Z`, `06:42:14Z`, `06:42:36Z`, `06:42:58Z`, `06:43:21Z`); at the first sample after each, the row's countdown jumped to the new expiry (for example `8s` then `27s`, `9s` then `28s`), in both engines, with no refresh and no console error. The page follows a renewal.

Not covered: the native WKWebView window; the AWS and Vault recipes of the demo (leases of minutes); a hidden or occluded window; the demo's own state. A first run without `OMNIVIEW_UI=next` served the shipped shell (`ui/`), which cannot identify a browser window ("window browser-N is not registered with the window service"): unrelated to this page.

## Log

- 2026-12-09: `rejected` on an input, the words of `input-sign-in`, no Ask again for a deleted input, Used by for what cannot authenticate; tests of each; the probe follows, with `scene.used` and `used-connected`.
- 2026-12-09: defect 2 not reproduced in a browser-mode host (Chromium and WebKit); the commands and what was seen are in "Defect 2: the reproduction".

- 2026-12-09 (review): an expired lease no longer says `Can't authenticate` and an idle one no longer says only `Connected`: Used by says the connection's own state and, beside it, the lease's (`Lease ended`, `No lease`), and keeps `Can't authenticate` for what the host cannot serve; `scene.used` follows, with the controls `used-bare` and `used-invented`; the stack is rebased onto main and the whole credentials unit runs at this head.
- 2026-12-09 (review, CodeRabbit): the recovery button (New issued credential, for a recipe whose input was deleted) takes the focus before it opens the sheet, as Bind does, so that Cancel gives it back; a page test shows it (it failed before).
