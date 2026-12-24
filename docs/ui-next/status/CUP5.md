# CUP5 · Enter, replace and rename a stored credential (the rest of CU3)

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-polish`, branch `feat/credentials-page-entry`, stacked on `feat/credentials-page-delete` (CUP4, PR #1003). PR: <https://github.com/omniviewdev/omniview/pull/1005> (non-draft).

## What changes

- **New credential** is the header's one filled command, beside Refresh. It says why where it cannot be used (a store that cannot be used, no running plugin that keeps credentials).
- **Replace values** and **Rename credential** are actions of the detail of a credential that was entered, in one row with **Delete** above the facts (the footer's Delete of CUP4 moved there; a credential a plugin issues holds no material, so it has Delete only).
- All three open one kit `Sheet` (`EntrySheet.tsx`), a form drawn from what the plugin declares (`GetCredentialDeclarations`): for a new credential the plugin (when several are running) and the type, the name, and one field for each field the type declares, grouped as Credential and Values. A field has no label in the declaration, so it is named by its name; a type, by the host's word for a canonical one, else its id.
- **Secrets are never echoed, and the form is no buffer of one.** A secret field is the kit's `SecretInput` (it takes no value; the typed text is in the form's state, and goes in the one call that keeps it), the rest a `TextInput`. No query, no mutation hook, no persisted draft, no log; the probe asserts the secret is nowhere in the page's markup. Once the host refuses, the secrets are dropped from the form's state (and so from their boxes) and typed again; choosing another type drops what was typed, so a secret typed for one type is not sent for another that has a field of the same name. The twin keeps what it was sent in its calls, for a test to read.
- **Replace states what the host does**: `ReplaceCredentialMaterial` replaces everything a credential holds and checks the new material against its type as a new credential's, so there is no "empty means unchanged": every required field is entered again, and the sheet says so ("Replaces everything it holds. Enter every required field again: the old values are not kept or shown.").
- **Rename** starts from the credential's own name.
- The form asks what the host asks before it sends (a name of 1 byte to the host's longest, each required field, no field longer than the type allows; bytes, not characters), in short "Problem. Fix." lines that hold no value. The host has the last word; its refusal is said in the sheet, which stays with the name and what is not secret.
- **Multiline types stay single-line, so they are listed, not offered.** A type with a field that takes several lines (a private key, a certificate: in the fixture, `core.x509/v1`) is in the type list as "<type> (several lines: not yet)", off. Replacing the values of a credential of such a type is blocked the same way. This ends when the kit's multi-line parts (CK1, built elsewhere) are merged; this PR does not depend on them.
- Files, all in `ui-next/shell/credentials-page/`: `core/entry.ts` (the model), `EntrySheet.tsx`, `core/types.ts` (the seam: `declarations`, `create`, `replace`, `rename`), `service.ts`, `store.ts` (`offering`, `declared`, `create`, `replace`, `rename`), `Detail.tsx`, `CredentialsList.tsx`, `CredentialsPage.tsx`, `core/words.ts` (`ENTRY`), `testing.ts`, the README and tests. In the probe: section `entry`, assertion `scene.entry`, control `secret-shown`. No shared file.

## Also in this PR (the review of #999)

- The detail shows what a lease failure means (`failure.line`) when the state's note does not say it, for a retryable failure on an active or idle lease too (a comment on #999: the explanation of "unavailable" was never drawn). A test holds it.
- Choosing a credential from the detail's own lists (an input, a recipe that reads this one) moves the focus to the detail, which has a name, so that a keyboard user is not left on the control that went (a comment on #999). A test holds it.

## Also in this PR (the review of the stack)

- **A refusal keeps no secret** (S1): create and replace drop the secret fields from the form's state on any refusal; the tests that held the form to keep them now hold it to forget them (the box is empty, and asking again without typing sends nothing).
- **A field named like a member of every object works** (S2): a declared field named `constructor`, `toString` or `__proto__` (the SDK takes any lower-case name) read an object's own member as its value and threw on Create, and `__proto__` was silently dropped. What was typed and what is wrong with it are now kept by field name in a `Map`, and the material is built with own members. Tests name a field `constructor`, `__proto__` and `toString`, secret and not, in the model and in the page.
- **The sheet that replaces values draws no empty "Credential" section** (S3): it has no plugin, type or name to ask.

## What ran

- `vitest run ui-next/shell/credentials-page`: 15 files, 270 tests pass (new: the model's rules and bytes, the form's types and masking, the create of a credential once with the secret nowhere in the page, what is missing before anything is sent, a refusal that keeps the name and forgets the secret and a second try that must type it again, the same for a replacement, a type change that forgets what was typed, a field named `constructor`, `__proto__` or `toString`, no empty section in the sheet that replaces values, a replacement that says every field is entered again and moves the revision, a rename, no Replace or Rename for an issued credential; the keyboard-order and no-control tests know the new commands). The new tests of the review fail on the code before the fix. Both `tsc` projects and `eslint ui-next/shell/credentials-page --report-unused-disable-directives`: exit 0.
- `task local:probes -- credentials` at this head, in a clean environment: the four units pass. `credentials`: 30 runs (the sections scenes, a11y, keyboard, idle, live, reset, refusal, delete and entry, in WebKit and Chromium at 1440x900 and 1280x800), none failed; `credentials-controls-boxes`: 13 controls (`tall-row` among them, which #999's `layout.cut` had broken until its `allowed` list took it); `credentials-controls-page`: 5; `credentials-controls-reset`: 7. The screenshots of the sheet that replaces values were taken again after S3.

## Screenshots

In `CUP5-assets/`, WebKit and Chromium at 1440x900: `entry-form-*` (a new credential of type Username and password, filled), `entry-replace-*` (replacing the values of "ci-token": the one section, Values), `entry-rename-*` (renaming it).

## Not verified

Not run against the real host or in the native window. The form is drawn from the twin's declarations (a bearer token, a username and password, a certificate with its key, an opaque value), not from a real plugin's.

## Not done yet

- Multi-line fields (a private key, a certificate): listed as "not yet", until the kit's multi-line parts are merged.
- Grouping by a type's own sections: the declaration has none, so every field is under Values.
- The format hint of a field (`bearer-token`, `pem-private-key`) is not drawn.
