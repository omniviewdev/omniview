# CUP4 · Delete a credential from the Credentials page (the first part of CU3)

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-polish`, branch `feat/credentials-page-delete`, stacked on `feat/credentials-page-quiet-refresh` (CUP3, PR #1001). PR: <https://github.com/omniviewdev/omniview/pull/1003> (non-draft).

The page was read-only. This part gives it the one command that needs no form: delete.

## What changes

- **Delete** is the detail's primary command for a credential the host can remove: a credential it can read, and a record it cannot read (it has an id and nothing more). Not a binding whose credential is gone, a damaged record of bindings or a plugin that could not be read.
- It opens kit `ConfirmDialog` (danger tone): what is removed, what becomes of what uses it (the connections are refused their next start until bound to another credential or cleared, the issued credentials that read it need attention), and what is not undone (a lease already given is not revoked at the service). A credential that something uses asks for its name to be typed first (destructive tier); one that nothing uses is confirmed in one press.
- Confirming calls the host's `DeleteCredential` through the seam (`CredentialsClient.remove`, `service.ts`; the twin of `testing.ts` removes the credential and tells the window), reads that plugin again and puts the detail away. A refusal of the host is said in the dialog, which stays; asking again works. It is a plain async call: no query, no mutation hook, nothing kept of it.
- All files are in `ui-next/shell/credentials-page/`: `core/types.ts` (the seam), `service.ts`, `store.ts` (`remove`), `Detail.tsx`, `DeleteDialog.tsx`, `core/words.ts` (`DELETE`, `deleteMessage`), `testing.ts`, the README and tests. No shared file.

## What ran

`vitest run ui-next/shell/credentials-page`: 14 files, 239 tests pass (new: the dialog's asking and Cancel, the deletion at the host and the list without it, the typed name for a used credential, a refusal said and a second try, no Delete for a binding whose credential is gone; the test that the page draws no control that changes a credential now allows the detail's Delete). Both `tsc` projects and `eslint ui-next/shell/credentials-page --report-unused-disable-directives`: exit 0.

Probe section `delete` (the fixture's detail of `dev-login`, which nothing uses, and of `ci-token`, which two connections use): Delete asks first, in a dialog that names the credential and lies inside the window; one nothing uses is confirmed in one press, the other keeps Delete off until its name is typed; Cancel asks the host nothing; the confirmed deletion reaches the host once and takes the credential off the list. Ok in WebKit and Chromium at 1440x900 and 1280x800; control `delete-hidden` (the dialog is not drawn) is detected in Chromium, and passes undetected with `ASSERTION_OFF='^scene\.delete '`. Also `eslint` on the probe and the unit, and `node scripts/ci/probe-shards.mjs check`.

## Screenshots

`CUP4-assets/delete-dialog-webkit-1440x900.png` (a credential nothing uses) and `delete-dialog-used-webkit-1440x900.png` (one that connections use: the name to type), and the same two in Chromium (`-chromium-`), taken by the probe.

## Not verified

Not run against the real host or in the native window.

## Not done yet (the rest of CU3)

- **Enter** a stored credential, **replace** its material and **rename** it: a form drawn from the declarations of the plugin's types (`GetCredentialDeclarations`, the field model of `ui-next/shell/core/fields`), secrets in the kit's `SecretInput` and never echoed, grouped as the Lockstep forms are. Not started.
- Multiline types (a private key, a certificate) stay single-line until the kit's multiline parts (CK1, built elsewhere) are merged; there is no form yet, so none is listed here.
