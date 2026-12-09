# CU5 · Issued credentials: make one from an issuer's candidate, and ask the issuer again

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-cu4`, branch `feat/credentials-page-issued`, stacked on `feat/credentials-page-connections` (CU4B, PR #1019), which is stacked on CU4 (#1018) and CUP6 (#1015). PR: <https://github.com/omniviewdev/omniview/pull/1020> (non-draft). The page already lists issued credentials with their leases (CU1); this is the part that makes one. After the review of the stack (`cred-ui-1015-1020`) it was rebased onto the fixed CU4B and `main` (`7da5123ab`) and one thing was fixed here (S3): the sheet checks a setting as the host does, and sends it as it was typed. The page's `README.md` is brought up to date in this PR, for the whole stack.

## What changes

- **New issued credential**, a command of the credentials' header (the second of the two labelled commands, with Connections), says why where it cannot be used now, as New credential does. It opens a sheet (640 px) in the order a person decides:
  1. **Issuer**: the issuers the plugins that run declare, each as `plugin · issuer · the type it makes`. The ones the host does not serve are listed with why after the name ("may ask you to sign in", "revokes what it makes") and cannot be chosen: the host refuses them. **For plugin**: the plugins that keep credentials; only one with a slot that takes what the issuer makes can be chosen (the others are off), and a single one is chosen already.
  2. **Candidate**: asked of the issuer when it is chosen (the host's deadline is ten seconds, and it is a call to a plugin that may fail): each candidate with what the issuer says of it (its name, where it comes from, "level 3 of vault", its claims as `kind: value`), in the order a person reads them: by the scale of the tier and, within one, the lower level first; one with no tier last. A tier is for order and for reading, never a grant. A failure is the host's own sentence (it says nothing the issuer said) in the sheet with **Try again**, which asks the issuer again; Create is off until a candidate is chosen.
  3. **Settings**: the typed parameters the issuer declares, one field each (the declared format is the hint after the name; required ones are marked), a value of printable text as the host holds it (every character one that Go's `unicode.IsPrint` says is printable: letters, marks, numbers, punctuation, symbols and the ASCII space, so a no-break space, another space, a zero-width or private-use character is refused here, at its field, with "Not valid. Use plain text and ordinary spaces."), 1 to 2048 bytes, **sent exactly as it was typed**: the host does not trim, and a value of spaces is a value (only an empty one is missing or left out). The name is the one text that is trimmed, as the entry form trims one (what is checked is what is sent, and it is held to the same rule and 256 bytes). **Reads**: for each input the issuer declares, the credentials of the issuer's plugin that a person ENTERED (an issued credential does not fill an input) and of a type the input takes, with the state of one that needs attention.
  4. **Name** and **Longest lease**: the host's default, 5 minutes, 15 minutes, 1 hour, 8 hours, 24 hours, or **Other…** for the seconds, 0 or 2 to 86,400.
- **Create** asks the host once with exactly what was chosen and typed (an optional setting nobody gave is not sent). Nothing is issued by it, and the main area says so as a panel with Done: *Created — Nothing is issued yet. The issuer is asked at a connection's start.* The new credential is the one in the detail when Done is pressed, a press away from **Bind**. A refusal of the host is its own sentence in the sheet, which stays open with what was typed.
- **Ask again**, in the detail of an issued credential whose lease says it needs attention (the host stopped asking the issuer for it) and of no other: it asks the host to ask the issuer again, and the main area says what the host answered: *Asking again*, or *Nothing changed — Omniview had not stopped asking*, or *Couldn't ask again* with the host's sentence.

Files, all in `ui-next/shell/credentials-page/`: `IssuedSheet.tsx`, `core/issuers.ts` (the issuers and candidates as the page holds them, the order, what a recipe needs, what is wrong with a draft, the request, the words of how it ended), `store.ts` (`issuers`, `candidates`, `createIssued`, `askAgain`; `settle` serves the binding changes and this one), `service.ts` and `core/types.ts` (the seam's four calls), `Detail.tsx`, `CredentialsList.tsx`, `CredentialsPage.tsx`, `core/words.ts` (`ISSUED`), `testing.ts` (the twin declares issuers and candidates and checks a recipe in the order the host does, with its codes and sentences), the tests, `ui-next/shell/probes/credentials-probe.mjs` with its unit and the manifest. No shared file, and none of the rail agent's.

## Rules this keeps

- Every text of an issuer's or a candidate's (the issuer's id, its parameters and inputs, the candidate's name, provenance, tier and claims) is a plugin's own: it is bounded and cleaned before it enters the page (`issuersOf`, `candidatesOf`) and is drawn as text and nothing else. A name that cleaning makes the same as another is one name.
- No secret is in this form at all: the credentials an issuer reads are chosen, never typed, and the host passes the issuer a reference that works for one call. The calls carry ids, names and the typed settings (which the SDK holds to printable text and never makes secret).
- A person confirms: nothing is asked of the host but the issuer's list and candidates (reads, only when the sheet is open) until Create or Ask again is pressed. One change at a time with a change of a binding.
- A value that was typed is in no problem line.
- **What the host refuses, the page refuses first, in the same terms (S3).** `printable` in `core/issuers.ts` is Go's `unicode.IsPrint` (`/^[\p{L}\p{M}\p{N}\p{P}\p{S} ]*$/u`), where the first version of this PR refused only controls, format characters and line separators and let a no-break space, an em or ideographic space and a private-use character through, to be refused by the host by the setting's name. `core/issuers.test.ts` holds a table of both lists (kept and refused, including a joiner of an emoji sequence); the twin (`testing.ts`) holds a text to the host's rule written again, so that a page that let one through would fail its own test. The one difference left is Unicode's own: a character that the table of the engine's JavaScript has assigned and Go's has not (or the other way), which the host settles.

## Backend gaps

None for this. Everything is the four calls the service already has (`ListCredentialIssuers`, `ListCredentialCandidates`, `CreateIssuedCredential`, `ResetIssuedCredential`). Recorded and not blocking: the SDK gives a parameter, an input and a candidate no label beyond the id (CB2: WIRE), so each is named by its id.

## What ran

Clean environment (no `ENGINES`, `VIEWPORTS`, `NEGATIVE_CONTROL`, `REPORT` or `DIST` except where a command says), the kit built with `OMNIVIEW_UI=next`, load average 25 to 50 on a shared machine.

- `pnpm exec vitest run ui-next/shell/credentials-page`: 18 files, 447 tests (366 on CU4B, with the review of #1018 and its fixes; 359 before it; 373 before the review, the rest are S3's: the table of kept and refused characters, a setting of spaces counted as given and sent as typed, only the name trimmed, and the sheet that refuses a no-break space, an em space, an ideographic space and a private-use character with nothing sent). The first version's: The new ones: `core/issuers.test.ts` (22: the issuers and candidates as the page holds them, cleaned, once each and in the order a person reads them; the plugins a recipe may go to and the credentials an issuer may read; every problem of a draft, in bytes and in lines, and never a value; the lease, 0 or 2 to 86,400; the request; the words of how it ended), the store (`store.test.ts`, 6: the issuers, the candidates and their failure and cancelling, a recipe kept once and the credential on screen, the host's refusals in its sentences, asking again in its three answers, nothing while nobody listens), the service (`service.test.ts`, 2: the four calls and the id of the recipe) and the page (`CredentialsPage.test.tsx`, 9: the issuers with the unserved ones off and why; the candidates in order and only the plugin with a slot; the recipe made once with what was chosen; what is missing before anything is sent; the settings and the credentials an issuer reads, dropped when another issuer is chosen; a failed ask and Try again; the host's refusal with what was typed kept; the seconds of a lease; Ask again). Two older tests changed for the new header command (the Tab order and the controls the page draws).
- `pnpm test` (the whole root suite) ran on the first version of this PR (667 files, 15,512 tests pass, 3 skipped); on the rebased and fixed head the run was the page's folder, `ui-next/plugins/host` and the commands below, and CI runs the rest. `pnpm exec tsc -p tsconfig.app.json --noEmit` and `-p tsconfig.test.json`, `pnpm exec eslint ui-next/shell scripts/ci/probe-units --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. `node --test scripts/ci/probe-shards.test.mjs scripts/ci/changes.test.mjs scripts/react-compiler.test.mjs`: 133 pass.
- The whole probe, `node ui-next/shell/probes/credentials-probe.mjs` at this head (WebKit and Chromium at 1440x900 and 1280x800, the rail's section of #1016 and the fixed `bind` section included): 50 runs, all ok, with the section `issued` (about 5.5 s a run now: a setting with a no-break space is refused at its field with nothing sent, and one with spaces at its ends is sent as typed) and axe on the open sheet.
- The negative controls of this PR, each run alone with its assertion on and then off (rule 28), all three detected by `scene.issued` and printing NOT DETECTED with `ASSERTION_OFF='^scene\.issued'`: `unserved-open` (an issuer the host does not serve can be chosen), `candidates-hidden` (the list of candidates is not drawn) and `invalid-silent` (a setting the host would refuse is refused without a word at its field).

## Screenshots

In `CU5-assets/`, WebKit and Chromium, 1440x900 and 1280x800 (`<name>-<engine>-<viewport>.png`):

- `issued-sheet-*`: the sheet for the issuer that makes a bearer token, filled in: the plugin chosen, the three candidates in order with their tiers and claims, a setting and the credential it reads, the name and a lease.
- `issued-invalid-*`: a setting with a no-break space in it (it reads as a plain space) refused at its field: "Not valid. Use plain text and ordinary spaces.", and nothing sent.
- `issued-created-*`: the panel "Created", with the credential that was made in the detail behind it once Done is pressed.
- `issued-failed-*`: an issuer that did not answer: the host's sentence, Try again, no candidate, Create off.
- `issued-again-*`: the panel after Ask again on a credential the host stopped asking for.

## Not verified

Not run against the real host or in the native window: the twin answers as the host's Go does (read from it, with its codes and sentences), the issuers and candidates are the twin's, not a running plugin's (`e2e/fixtures/fakevault` would give the real ones), and the real ten-second deadline of an issuer that does not answer was not waited for. Playwright's WebKit and Chromium only.

## README

The page's `README.md` is brought up to date here, once, for the whole stack (the multiline entry, the bindings, the connections' side, the issued credentials, and the host's rules the page keeps), on top of the rail entry's text (#1016), which is kept.

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: section `issued` (`SECTIONS=issued`), assertion `scene.issued` (and `a11y.axe` on the sheet), controls `unserved-open`, `candidates-hidden` and `invalid-silent`. Units: `scripts/ci/probe-units/credentials.mjs` and `scripts/ci/probe-units.manifest.json`.
- `SHOTS=<dir> SECTIONS=issued node ui-next/shell/probes/credentials-probe.mjs` writes the screenshots above.

## Log

- 2026-12-08: the seam, the core and the twin first (tests first), the store, the sheet, Ask again, the page's tests; the probe section and its two controls.
- 2026-12-09: after the review (S3): rebased onto the fixed CU4B and `main` (`7da5123ab`; `settle` of the store now serves the bindings (with the check against the host), the issued credential and asking again); `printable` is the host's rule and a setting is sent as typed; the twin checks as the host does; tests for each; the probe's section `issued` follows it, with the control `invalid-silent`; the page's `README.md` brought up to date.
