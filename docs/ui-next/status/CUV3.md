# CUV3 · The Credentials page after the owner's second review: marks, titles, an action lane and a form that reads as one

Worktree `~/Repos/omniviewdev/worktrees/cred-polish-visual`, cut from `origin/main` `7909713d7`. Two pull requests, stacked, one commit each: **PR 1** (#1043, `feat/credentials-page-visual-polish`) is the kit's half and the page's list-filter validator; **PR 2** (`feat/credentials-page-visual-polish-host`, based on PR 1) is the page, its probe and its tests. The heads are in the pull requests' descriptions (a commit cannot hold its own id).

The owner's review named five things: the Plugin column and the Plugin filter are plain text (no plugin icons), the detail's action buttons touch each other, the New credential plugin picker is a bare select, the form draws raw ids (the type `core.aws-credentials/v1`, field labels `access_key_id`, the word "secret" under a label), and a plugin can have several kinds of credential for one service. The page has what the host sends today (no backend change); a richer type catalog is studied apart. Owner decision: plugin marks and kit glyphs now; brand logos for a short reviewed list come later, in a PR of their own (none are added here).

## PR 1: what changes

| Part | What | Why |
| --- | --- | --- |
| `FacetLabel`, `FacetVisual`, `ListFilterBar` summary | a facet's identity may carry `image` (a path on the window's own origin): drawn in place of the glyph, the glyph stands in when it cannot be drawn; `sameVisual` compares it | the Plugin filter's options and chips can show the plugin's own icon, the mark the rail draws |
| `ui-next/page/listFilters.ts` | no change to what the validator admits: a plugin's filter catalog carries no `image` (its tests and the contract's admission test say so: an image of the plugin's own icon route, of another plugin's or of any path of the window is refused) | the host draws a plugin's mark by the rail's own rule; an image that a plugin named would be drawn as a plugin's mark, its own or another's. The Credentials page is a host page: it never passes through the validator and carries its images itself |
| `InspectorPanel.lead` | the owner's own mark in the 20 px place of the icon, decoration, winning over `icon` and `visual` | the detail's header carries the plugin's mark (`PluginIcon`) |
| `Field.mark` | `{ icon, label, detail? }`: a glyph after the label (a `Badge`, not a Tab stop) that names what the field holds (a lock for a secret); the control is described by it | the secret marker is a glyph, not a word under the label |
| `RichSelect` (new part) | a single choice whose options carry a `visual`, a label and, if the owner says, a second line and a reason they cannot be chosen; the face of a `Select`, the keys of a select (typing the start of an option's label goes to it: closed it chooses, open it moves), one Tab stop in every engine (`tabindex` 0, as `Button` has it: WebKit leaves a button that names none out of the Tab order), the value picker's popup in one-choice mode (top layer, ticked chosen row) | the plugin picker and the type picker of the New credential form |
| `ValuePicker` popup, `OptionRow` | one-choice mode finished (it was declared and unused): the chosen value, the row the list opens on, the tick; an option's `visual` before its label | the popup `RichSelect` is made of |

Run red before the code (rule 5): `FacetLabel` image, `Field.mark` (4 of 5), and the summary chip that follows a changed image (green with the `sameVisual` comparison, red without it: `v=1` stayed on screen); after the review, the refusal of an image in a plugin's filter (red at the head that admitted it, green once the validator was as `main`'s), an option whose value is the empty string, the arrow of a locked select, the Tab stop attribute and the typeahead (red in the unit tests; in the form probe's `richselect` section red in WebKit and in Chromium on the kit built before: WebKit's Tab skipped the next select, both engines ignored typing), and, from the second round of CodeRabbit, the focus a lock takes with the list it closes and the words typed before an arrow, Home or End (red in the unit tests), and, in the page, a refusal that names a field (red: the sheet said `"access_key_id"`). Written with the code and never run red: `InspectorPanel.lead` and the first 12 tests of `RichSelect` (every example under axe).

## PR 2: what changes

| Part | What | Why |
| --- | --- | --- |
| `marks.tsx` | the plugins' marks by the rail's own rule (`railOf`, `failedOf` of `plugins/host/rail.ts`: the image the host serves, else the glyph and hue the rail entry names, the host's glyph for a plugin the window does not list), read from the window's plugin store once for the page (`MarksProvider`, `useMarks`); `PluginMarkIcon` is the kit's `PluginIcon` with the hue as a tint | one mark per plugin everywhere, the one the rail draws (owner 1) |
| `catalog.ts`, `CredentialsList.tsx`, `ConnectionsList.tsx` | the Plugin column draws the mark (20 px) beside the name; the Plugin filter is a `choice` of the plugins the rows are of, each with its mark (its value is the plugin's name, so a saved filter stays valid), and a text filter stands until a plugin is known; the connections' side the same | owner 1 |
| `Detail.tsx`, `SlotDetail.tsx`, `CredentialsPage.module.css` | the header's `lead` is the plugin's mark; the actions are one group named Actions, its buttons 8 px apart in two equal columns (four do not fit one line of the 336 px body, so they fill two lines and none is left alone on a line of its own), Delete last, at the end; the facts are a titled Details section with Plugin (its mark) and Type (the type's tile and title; the raw id is its tip) | owner 1, 2 |
| `core/entry.ts` (`inLabels`), `EntrySheet.tsx` | a refusal of the host that names a field in quotes (`The field "access_key_id" is required.`) is shown with the field's label (`"Access key ID"`), as the form draws it: the name is in no text and no attribute of the sheet | owner 4 (review) |
| `core/titles.ts`, `core/words.ts`, `core/entry.ts`, `core/model.ts`, `IssuedSheet.tsx`, `look.ts` | `typeTitle` (the host's own types by `TYPE_WORDS`, now with `core.aws-credentials/v1` as AWS credentials and its own tile; any other id read as words: `delta.login/v1` is Login), `fieldLabel` (`access_key_id` is Access key ID; acronyms kept; two fields whose labels would read alike keep their names), `inSentence` (the reasons Create gives: `Enter access key ID.`) | owner 4 |
| `EntrySheet.tsx` | Plugin and Type are `RichSelect`s with marks; every field is stacked (a label over its control, so a long label never wraps) with a message lane under it; the groups are Credential, Values and Optional; a secret has a lock (`Field.mark`) beside its label in place of the word under it | owner 3, 4 |
| the probe (`credentials-probe.mjs`, `credentials-fixture.tsx`, `testing.ts`, `scripts/ci/probe-units/credentials.mjs`, `scripts/ci/probe-units.manifest.json`) | the fixture's plugins each have a glyph and a hue and one an image the host serves; AWS credentials are among the types the fixture declares; the entry and multiline sections choose from the new selects; a `polish` section (`scene.marks`, `scene.titles`, `layout.actions`, `layout.form`, and axe with the Plugin filter, the plugin picker and the form of AWS credentials open) and its seven negative controls (unit `credentials-controls-polish`) | what the five items are held to |

Item 5 (AWS can be several kinds of credential: static keys, a session, an SSO profile, an assumed role) is handled here as far as the page can with what the host declares: each declared type is its own entry in the picker, by a title. A catalog that says which types belong to one service is for the SDK (below).

## What ran

`uptime` before the runs: load average 7 to 14 on a shared machine. Probes ran from a clean environment (`env -i HOME PATH`) with `FONT_DELAY_MS=40`.

- **PR 1.** `pnpm --filter @omniviewdev/kit run refresh`, then `verify` (generate:check, tsc, stylelint, tests, build, API report), after the rebase on `main`: rc 0, 244 files and 5,993 tests. `api/kit.api.md`, `src/index.ts` and `src/generated/examples.ts` are regenerated and committed. `pnpm --filter @omniviewdev/kit-docs build`, `tsc -p tsconfig.app.json` and `tsconfig.test.json`, `eslint` on `ui-next/page` and `ui-next/plugins/contract`, `lint:ui-policy`: ok. `vitest` on `ui-next/page`, `ui-next/plugins/contract` and `ui-next/shell/credentials-page`: 45 files and 1,336 tests pass. The kit probe (`node packages/kit/probes/kit-probe.mjs`, `VIEWPORTS=1440x900,1280x800`, both engines) is red on `main` as well, in parts this PR does not touch: 44 failures, and in WebKit at 1440 x 900 exactly the set of a run on `main` itself (`a10374ad9`); the comparison is in PR 1's description.
- **The form probe** (`node packages/kit/probes/form-probe.mjs`): every section, WebKit and Chromium at 1440 x 900 and 1280 x 800, at PR 1's head: 2,762 checks, 0 failures, with the new `richselect` section (a plain Tab reaches the next select; typing the start of an option's label chooses it closed and moves to it open). Its three controls (`rich-tab-stop`, `rich-closed-typing`, `rich-open-typing`, unit `form-controls`) print `detected`, and `NOT DETECTED` with `ASSERTION_OFF=says`.
- **PR 2.** `vitest run ui-next/shell/credentials-page ui-next/page` (the repository's vm pool): 38 files and 1,002 tests pass. `tsc` (both projects), `eslint ui-next/shell ui-next/page` and `lint:ui-policy`: ok. `node --test scripts/ci/probe-shards.test.mjs` (the units agree with the manifest): 84 pass.
- **The kit's vocabulary guard** (`packages/kit/eslint/vocabulary.test.mjs`, in the kit's `test`) scans the host as well as the kit. It was not run on this tree before the first push, and CI's "Kit contracts" step failed on the word `namespace` in a comment of `core/titles.ts`; renamed, and the guard passes here (28 tests).
- **The page probe**, the whole of it (`node ui-next/shell/probes/credentials-probe.mjs`: every section, WebKit and Chromium, 1440 x 900 and 1280 x 800): rc 0 at the first head (3 min 52 s, load average 13 to 14), at the head after the review's fixes (3 min 54 s, 15 to 16) at the head after the rebase on `main` (4 min 27 s, 15 to 49) and at the final head, after PR 1's last fixes (3 min 54 s, 9 to 17). The `polish` section and the entry and multiline sections ran green in the four combinations.
- **Negative controls** (rule 28), each run in WebKit at 1440 x 900 with the clean page and the perturbed one side by side, then with its own assertion removed (`ASSERTION_OFF='^<assertion> '`):

  | Control | Perturbation | Assertion | With it | Assertion removed |
  | --- | --- | --- | --- | --- |
  | `marks-hidden` | the plugin marks are not drawn | `scene.marks` | detected | NOT DETECTED |
  | `actions-touch` | the action buttons have no gap | `layout.actions` | detected | NOT DETECTED |
  | `actions-lonely` | Delete is left alone on a line of its own (one action to a line) | `layout.actions` | detected | NOT DETECTED |
  | `raw-type` | the page says `core.bearer/v1` where it says Bearer token | `scene.titles` | detected | NOT DETECTED |
  | `raw-label` | a field is labelled `access_key_id` | `scene.titles` | detected | NOT DETECTED |
  | `secret-word` | the word secret beside a secret's lock | `scene.titles` | detected | NOT DETECTED |
  | `rows-uneven` | the plugin and type fields are a row taller than the fields under them | `layout.form` | detected | NOT DETECTED |

- **The tests have teeth** (after the fact; they were written with the code, not before it): five one-line breakages, one at a time, in a copy of the source restored afterwards, each turn the named page tests red and nothing else: no mark in the Plugin column (2 tests), Plugin filter options without visuals (1), labels that are field names (25 tests, every form test that names a field), no lock on a secret (1), actions that are no group (1).

## Screenshots

WebKit, 1440 x 900, from the page's own probe (`SHOTS=<dir>`), beside each other: `CUV3-assets/before/<scene>-webkit-1440x900.png` is the unchanged tree, `CUV3-assets/after/<scene>-webkit-1440x900.png` this branch.

| Scene | What it shows now |
| --- | --- |
| `filled` | the list: each plugin by its mark in the Plugin column (Atlas Deploy by the image the fixture's host serves, the others by their rail glyph and hue), the types by title (Login for `delta.login/v1`); the detail: the plugin's mark in the header, the actions apart, a Details section |
| `entry-plugin` | New credential with nothing chosen: the plugin picker is a `RichSelect` that says Choose a plugin; a label over the field |
| `entry-form` | Username and password: the Plugin and Type selects carry marks, the groups are Credential and Values, the password has a lock beside its label |
| `entry-replace` | Replace values: the same labels and groups |

Only after: `entry-type` (the type list), `polish-detail` (the detail of `ci-token`: four actions in two columns, 8 px apart, Delete at the end of the second line beside Rename credential), `polish-filter` (the Plugin filter's options with their marks and counts), `polish-plugin-picker` (the plugins with marks), `polish-type-picker` (the types with a glyph each, AWS credentials among them), `polish-form-aws` (the form of AWS credentials: Access key ID, Secret access key, Session token; Credential, Values and Optional; a lock on the two secrets), `entry-ssh-key` and `entry-certificate` (the 640 px sheets of fields of several lines, stacked).

`CUV3-assets/after-kit/` are PR 1's: the new kit examples on the parts page, WebKit and Chromium, 1440 x 900 (`RichSelect-*`, `Field-WithMark`, `InspectorPanel-WithLead`).

The screenshots of `after/` were taken again at the rebased head; six of the twelve changed, and the only change in the detail is `main`'s own: the count beside Used by is drawn as a chip since `main`'s #1044, which is not this pull request's.

## Not verified

- The root `pnpm test` and `pnpm lint` were not run whole (CI runs them).
- The real window: the probe draws the page over the in-memory service and a plugin store of four fake plugins, one with an image served from a file beside the build. The host's own `iconUrl` route, and a plugin's real icon, were not seen.
- The kit probe's own failures on `origin/main` (see PR 1) are not fixed here.
- The AWS kinds (static keys, a session, SSO, an assumed role) are not drawn as a group: the host declares none.

## Backend catalog: what the host sends, and what the page derives

The declaration the page reads (`GetCredentialDeclarations`) carries, for a type, its id and its fields (name, secret, required, format, multiline, maxBytes). It carries no title, no label, no description, no placeholder, no icon and no grouping of types by service. So the page derives: a title from the id and a label from the field's name (`core/titles.ts`), with `TYPE_WORDS` as the one table of the host's own types, and a tile by type (`look.ts`). `format` (`aws-access-key-id`, `pem-private-key`, ...) is sent and not read yet: it could give a hint, a placeholder or a check. For the page to stop deriving, the SDK's declaration would carry a `title` and an `icon` for a type, a `label`, a `description` and a `placeholder` for a field, and a service or group for a type, so that several kinds of credential for one service sit together in the picker. That study is separate; the page's derived titles are the fallback for any plugin that declares none.

## Dev tools

- A throwaway Playwright script (not committed) rendered the new examples on the parts page (`/?screen=parts&part=<Part>`) through `packages/kit/probes/serve.mjs` and `probe-lib.mjs` and took the `after-kit` screenshots.
- Two throwaway shell loops (not committed): one ran each control with and without its assertion, one broke the five things above one at a time.

## Log

- 2026-12-09: worktree made, packages built, the page's probe run on the unchanged tree for the "before" shots.
- 2026-12-09: the kit half written and green locally; committed and saved on `wip/credentials-page-visual-polish`.
- 2026-12-09: kit probe run, screenshots taken, PR 1 opened.
- 2026-12-09: the page written on `feat/credentials-page-visual-polish-host` and saved on `wip/credentials-page-visual-polish-host`; the form's fields stacked after the first screenshots showed `Secret access key` wrapping in the aligned layout; the probe's `polish` section, its six controls, the "after" screenshots; PR 2 opened.
- 2026-12-09: CI on the first pushes: PR 1's `preview` (the kit docs build) failed for want of guidance for `RichSelect`, and PR 2's "Kit contracts" for a plugin word in a comment (above); CodeRabbit's three comments on PR 1 (an option whose value is the empty string in the select's list, the arrow of a locked select, an example that promised masking with a plain text field) were all valid and fixed, the first two red before green.
- 2026-12-09: the review of both pull requests asked for four things: a plugin's filter catalog may not carry an image (the validator reverted, with tests), `RichSelect` a Tab stop in WebKit and typeahead closed and open (unit tests and the form probe's `richselect` section in both engines, with three controls), a refusal that names a field to say its label (red first), and Delete not to wrap onto a line of its own (the actions are two equal columns; the probe's `layout.actions` holds it, with the control `actions-lonely`). The kit probe and the form probe were run at PR 1's head, the page probe at PR 2's.
- 2026-12-09: `main` moved six commits under the first push of the review's fixes; PR 1 conflicted with it in `InspectorPanel` (`main` added `stateMark`, PR 1 adds `lead`: both kept) and in the kit docs' guidance for it. Both PRs were rebased, the kit regenerated, and the kit's `verify`, the docs build, the form probe, the kit probe (against a run on `main`) and, on the page, the tests and the whole probe run again.
- 2026-12-09: CodeRabbit's second round on PR 1 had two valid findings on the select's new code, both fixed red before green: a lock that closes the list the focus is in leaves the focus on the document (the select takes it back, a focus the person had put elsewhere stays), and the words typed before an arrow, Home or End were still taken for words by a Space, which then chose nothing. PR 1 was amended and PR 2 restacked on it; the kit's `verify`, the docs build, the form probe and the kit probe ran again at PR 1's head.
