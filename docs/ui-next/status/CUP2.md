# CUP2 · The Credentials page says why the host refused to start a connection on a credential

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-polish`, branch `feat/credentials-page-refusal`, stacked on `feat/credentials-page-polish` (CUP1, PR #999). PR: <https://github.com/omniviewdev/omniview/pull/1000> (non-draft).

A connection whose credential the host refuses to send (the connection now points at a server other than the one the credential was approved for, or than the ones its issuer said it is valid for) failed with "The connection did not start.": the window's connection store keeps the host's line only up to 200 characters, the host's sentences for these refusals are longer, and the store dropped the error's code. Nothing on the Credentials page could say which refusal it was.

## What changes

- **The window's connection store keeps the host's code** (shared files, additive: `ui-next/plugins/host/connections/types.ts` `HostConnection.code`, `words.ts` `stateOfReadiness` reads it for a FAILED readiness, `store.ts` carries it and compares it; their tests). A code is an upper-case identifier of at most 64 characters; anything else an envelope says in `code` is not kept, and it is never drawn as it is. No other reader of the store changes: the member is optional.
- **The page words it** (`core/words.ts` `REFUSALS`: `CREDENTIAL_AUDIENCE_MISMATCH`, `CREDENTIAL_TARGET_MISMATCH`, `CREDENTIAL_ISSUER_UNAVAILABLE`, `CREDENTIAL_RECORD_DAMAGED`, each a title and one line of what to do; `core/refusals.test.ts` holds the codes to `backend/pkg/apperror/resource.go`). A used-by connection that failed with one of them has a notice under the credential's **Used by**: the connection's name in bold and "Not valid for this server. Use another credential, or point the connection at the server it was issued for." The store's own states (`CREDENTIAL_STORE_UNREADABLE`, `CREDENTIAL_REMOVAL_LIST_UNUSABLE`) are the page's panel, not a connection's.
- **The probe draws it** (`credentials-probe.mjs` section `refusal`; the fixture lists the connection `review` FAILED with the host's own error when the address has `?refused=review`): assertion `scene.refusal` (one notice in the detail of "build token", naming "Review apps", holding the page's words, 20 px tall or more, inside the detail, not cut) and control `refusal-hidden` (the notice is not drawn).

## What ran

- `vitest run ui-next/shell/credentials-page ui-next/plugins/host/connections`: 22 files, 582 tests pass (new: the readiness code, the store keeping it, the words and model, the page's notice).
- Both `tsc` projects, `eslint` on both folders and on the probe, the fixture and the unit, `node scripts/ci/probe-shards.mjs check`: exit 0.
- Probe section `refusal`, from `env -i`, `FONT_DELAY_MS=40`: ok in WebKit and Chromium at 1440x900 and 1280x800. Control `refusal-hidden`: detected in Chromium, and passes undetected with `ASSERTION_OFF='^scene\.refusal '`.

## Screenshots

`CUP2-assets/refused-webkit-1440x900.png`, `refused-chromium-1440x900.png`, `refused-webkit-1280x800.png`: the detail of "build token" with "Review apps" refused, the notice under Used by.

## Not verified

Not run against the real host: the refusal comes from the fixture's list, with the shape the host's list has (`readinessError` with the class's code).

## Not done yet

- Enter, replace and delete a stored credential (CU3).

## Backend catalog

TANGENTIAL · `backend/pkg/apperror/resource.go` (the sentences of `CredentialTargetMismatch`, `CredentialAudienceMismatch` and `CredentialIssuerUnavailable` are 190 to 290 characters) and `ui-next/plugins/host/connections/words.ts` (`REASON_LIMIT` 200). Evidence: the connection page's "The connection did not start." for a refused connection. Interim: the page words the code. A host-side fix is a shorter fixed sentence for these classes, which the connection page would then show.
