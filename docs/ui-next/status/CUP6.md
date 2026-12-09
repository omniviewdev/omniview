# CUP6 · Enter a key or a certificate: the fields of several lines (the last of CU3)

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-cu4`, branch `feat/credentials-page-multiline` (cut from `origin/main` `67bb8e957`, which has the kit's `TextArea` and the multiline mode of `SecretInput`, #1006 and #1007, and rebased onto `origin/main` `7da5123ab` when the rail entry and the README of the page, #1016, landed: the probe's registry and the unit's manifest were the only conflicts, and both sets of sections and controls are kept). PR: <https://github.com/omniviewdev/omniview/pull/1015> (non-draft). The first of three stacked PRs: this, the bindings (CU4, `CU4.md`: not finished, saved on `wip/credentials-page-bindings`) and, if it lands, the issued credentials (CU5).

## What changes

- **Every type the plugin declares is offered.** A type with a field that takes several lines (the SDK's canonical `core.x509/v1`: a certificate chain and a private key; `core.ssh-key/v1`: a private key; `core.ssh-cert/v1`: a certificate and a private key) used to be listed as "<type> (several lines: not yet)", off, and replacing its values was blocked the same way. That listing, `enterable` and the word `unfinished` are gone; nothing is listed that cannot be used.
- **A field is drawn as it is declared** (`EntrySheet.tsx`):

  | Declared | Drawn |
  |---|---|
  | one line, not secret | kit `TextInput` (as before) |
  | one line, secret | kit `SecretInput` (as before) |
  | several lines, not secret | kit `TextArea`, in the code face |
  | several lines, secret | kit `SecretInput` with `multiline`: a covered field that holds bullets and the line breaks, never the text, until Show |

  A field of several lines has its label above it (`Field layout="stacked"`), shows six lines (the person can pull its lower edge), and says under itself "N lines, N of 65,536 bytes" against the limit the declaration gives (`maxBytes`, in UTF-8 bytes: the unit the host counts in). A paste is kept as the field holds it (the kit's `pasteExactly`): every line, blank line and the break at its end, with line endings turned to LF as a textarea holds them (a CRLF becomes LF: see "Review"). One that would pass the limit is refused whole with its words, never cut: a key that lost its end is worse than none. The form's own check (`problemsOf`, "Too long. Use N bytes or fewer.") still runs before anything is sent, and the host has the last word.
- **The sheet is the standard one (640 px) for a type with a field of several lines and the narrow one (440 px) for the others**: a line of a key is 64 to 70 characters and does not fit 440 px.
- **Also found and fixed here: Escape in a secret emptied the box and not the form.** A `SecretInput` takes Escape while something is typed in it and empties its box, but tells the form only through `onRevert`, which the form did not give. The box looked empty (it said "Changed") while the form still held the text, and Create sent it. The form now gives `onRevert` (and so Clear, for a field of several lines) and forgets the text with the box. A test names it for a field of one line and one of several: both fail on the code before.
- Files, all in `ui-next/shell/credentials-page/`: `EntrySheet.tsx`, `core/entry.ts` (no `enterable`), `core/words.ts` (no `ENTRY.unfinished`), `testing.ts` (the twin declares the SDK's canonical types with their real field names and limits, and an SSH key and an SSH certificate beside them), the tests, and `ui-next/shell/probes/credentials-probe.mjs` with its unit and the manifest. No shared file.

## Rules this keeps

- A secret typed in the form is in the covered field and the form's state only: the new tests search the markup, the value of every field and both storages for a sentinel of the key and find it nowhere, before and after Create and after a refusal.
- No query, mutation hook, draft or log: the material goes in the one call that keeps it. A refusal drops the secrets from the form (the box empties itself; the person pastes again), and a type change drops what was typed.

## What ran

Clean environment (no `ENGINES`, `VIEWPORTS`, `NEGATIVE_CONTROL`, `REPORT` or `DIST`), the kit built with `OMNIVIEW_UI=next`, load average 11 to 27 on a shared machine (the probe times are laptop numbers under load, not a budget).

- `pnpm exec vitest run ui-next/shell/credentials-page`: 15 files, 281 tests (270 before). The new ones: the types are all offered, a chain is a text area and a key a covered field with its size line, a pasted key is sent as pasted (LF line endings) beside a typed chain and is in no field, markup or storage, an SSH key from one field, a paste past the limit refused whole, a text typed past it is too long in bytes, a key the host refused is forgotten and asked for again, Escape empties a secret and the form (two cases), the values of a certificate are replaced, the sheet is wider for several lines. The failing tests were written first and failed on the code before (11 failed).
- `pnpm test`: 664 files, 15,420 tests pass, 3 skipped.
- `pnpm exec tsc -p tsconfig.app.json --noEmit`, `-p tsconfig.test.json`, `pnpm --filter @omniviewdev/kit run typecheck`: clean. `pnpm exec eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. `pnpm lint`: 0 errors, the 8 warnings of `main` (at the default heap it crashed twice here with Node's exit 134, once in a clean environment and once in the usual one; with `NODE_OPTIONS=--max-old-space-size=12288` it ran). `pnpm --filter @omniviewdev/kit run verify`: passes. `node --test scripts/react-compiler.test.mjs`: 13 pass.
- `task local:probes -- credentials` (the four units of the page's probe, WebKit and Chromium): 28 runs, all passed: `credentials` 128 s (the new section `multiline` and the changed `entry`, at 1440x900 and 1280x800), the three units of controls with the 27 controls, among them the two new ones.
- The new negative controls, each run alone with its assertion on and then off (rule 28): `key-shown` (the covered field of a key holds the key's text) is detected by `scene.multiline` and prints NOT DETECTED with `ASSERTION_OFF='^scene\.multiline'`; `key-narrow` (the sheet is 440 px) likewise.
- **After the rebase onto `7da5123ab`** (this head): `pnpm exec vitest run ui-next/shell/credentials-page` 15 files, 281 tests; both tsc projects, `pnpm exec eslint ui-next/shell scripts/ci/probe-units --report-unused-disable-directives` and `node --test scripts/ci/probe-shards.test.mjs scripts/ci/changes.test.mjs scripts/react-compiler.test.mjs` (133 pass): clean. The whole probe (`node ui-next/shell/probes/credentials-probe.mjs`, WebKit and Chromium at both viewports, with the rail's section of #1016): 38 runs, all ok. `key-shown` and `key-narrow` each alone: detected by `scene.multiline` with the assertion on, and NOT DETECTED with `ASSERTION_OFF='^scene\.multiline'`. The screenshots below were taken again at this head (the window has the rail's key entry now).
- CI on the first push (`b7a1b9a68`) and on the amend of this file (`1190c5308`): every check that ran passes: C02 corpus and runtime contract, UI build, lint and contracts, UI checks, UI component tests, Repo guard and Changed paths (CodeRabbit too, on the first); Go checks and Go lint are skipped (a UI-only change).

## Screenshots

In `CUP6-assets/`, WebKit and Chromium, 1440x900 and 1280x800 (`<name>-<engine>-<viewport>.png`):

- `entry-ssh-key-*`: a new credential of type SSH key, the key pasted with the keys into the covered field: bullets, "8 lines, 496 of 65,536 bytes", Show and Clear.
- `entry-certificate-*`: a new credential of type X.509 certificate: the chain typed in a text area (code face, visible) and the key covered under it.

## Not verified

Not run against the real host or in the native window: the form is drawn from the twin's declarations, which are the SDK's canonical ones (`pkg/credential/material.go`), not from a running plugin's. The covered field was proven in Playwright's WebKit and Chromium with the engine's own copy and paste, not in the native WKWebView (the kit's design note says so too). A paste of 70,000 bytes was refused whole in both engines; a paste of exactly the limit was not tried here (the kit's form probe does). The tests and the probe paste text with LF line endings: what a CRLF paste sends is the question under "Review".

## Review

CodeRabbit left one finding (minor): a key or a certificate pasted with CRLF line endings reaches the host with LF, because the kit's `pasteExactly` and `pasteMasked` turn every line ending into one line feed (a textarea's value cannot hold a CR, and a trailing CR must not join a line feed already in the field: `pasteExactly.ts:17`). That is the contract of the merged kit parts (#1006 and #1007, `TextArea.test.tsx` and the kit's form probe hold it), and this page sends what the field holds; keeping CR would be a change of the kit parts and their API and tests, which is not this PR's. Answered on the thread, nothing changed in the code. Whether any plugin needs CRLF in a PEM or an OpenSSH key is not known and was not checked: if one does, the fix is in the kit (store the pasted text beside the DOM value), and this page needs nothing. CodeRabbit withdrew the request, and noted that the comment of `EntrySheet.tsx` still said "exactly as it was copied": it, the test's name and the probe's words now say "as the field holds it" and "as it was pasted". The wording above and in the PR says the same.

## Backend catalog

Nothing new. The SDK's declarations still carry no label for a field or a type (CB2 of the design: WIRE, plugin-sdk): the form names a field by its declared name and a type by the host's word for a canonical one.

## README

The page's `README.md` is brought up to date once, in the top PR of the stack (#1020), for everything the stack adds, on top of the rail entry's text (#1016): its sentence that a type with several lines "is listed as 'not yet'" is made true there.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: section `multiline` (`SECTIONS=multiline`), assertion `scene.multiline`, controls `key-shown` and `key-narrow`, the helper `pasteWithKeys` (copies a text with the keys from a scratch field inside the dialog and pastes it with the keys: the engine's own paste). Units: `scripts/ci/probe-units/credentials.mjs` and `scripts/ci/probe-units.manifest.json`.
- `SHOTS=<dir> SECTIONS=entry,multiline node ui-next/shell/probes/credentials-probe.mjs` writes the screenshots above.

## Log

- 2026-12-08: tests first (they failed), then the sheet drawn from the declaration; probe section and controls; found the Escape defect while writing the secret tests.
- 2026-12-08: verified as above; screenshots taken.
