# CUG · The Credentials page's kind gallery, and the words a plugin declares on every surface

Worktree `~/Repos/omniviewdev/worktrees/p4-gallery`, cut from `origin/main` `93a7d02f2` (#1054) and rebased onto `91006acd6` (#1104). Stacked pull requests, one commit each, in this order (each is based on the one before it; the heads are in the pull requests' descriptions, since a commit cannot hold its own id):

1. `feat/credentials-choice-cards`: the kit's half (study slice P2): `ChoiceCards`, a gallery of cards in titled groups with the keys of a radiogroup, and the glyphs `cloud` and `git-branch`.
2. `feat/credentials-declared-words`: the page reads what each plugin declares once for the window and says it on the list, the detail, the slots, the issuer sheet and the bind sheet (the item #1054 left: "the list, the detail, the slots, the issuers and the bind sheet still name types, slots and issuers as they did").
3. `feat/credentials-field-formats`: the entry form warns of a value that is not what its declared `format` says (url, host, port, PEM, JSON, the AWS key's shape, and the rest the SDK names), and never blocks.
4. `feat/credentials-type-gallery`: the kinds catalog (study slice P4): New credential opens a gallery of kinds (categories, search, a tile with an icon, a title and one line), then the form of the kind chosen; "Keep for" a plugin only where more than one running plugin takes the type; a kind no running plugin takes is shown unavailable with why; the issuers the plugins declare are listed and lead to the issued credential's sheet.

The design is the owner's study (private; its ids and section numbers are not copied here): a kind is what a person picks, a preset over one of the SDK's canonical types, and may only tighten it (relabel, hide an optional field, default, example, help, make an optional field required); the type, the schema and the host's check of the material stay the authority. Owner decisions in force: kinds are an entry-time choice (the record keeps only its type); a credential still belongs to the plugin that takes it until host ownership lands (#1055, #1056); marks are kit glyphs, tones and plugin marks, and real brand logos for a short reviewed list come from a pull request of their own (`CredentialBrandMarks`).

## PR 1: what changes

| Part | What | Why |
| --- | --- | --- |
| `ChoiceCards` (new part) | A choice of one thing among many as cards in titled groups: a tile (glyph on a tint of its hue, the identity's own image, or a mark the caller draws in `lead`), a title, one line (two lines at most, then cut, and the tip is the whole text), a check mark and a 2 px ring on the chosen one (so the choice is not a colour alone). A radiogroup of native buttons: ONE Tab stop (the chosen card, else the first that can be chosen; Tab leaves it); the arrows, Home and End move through every card in the order of the page, across the groups, wrap, and choose the card they reach; Space or a click chooses; Enter or a double click chooses and calls `onActivate` (the step that goes on with the choice). A card with `disabledReason` stays in its group, reachable by the arrows, `aria-disabled`, with the reason in place of its description and in its tip; it is never chosen and never checked. The cards of a group fill its rows (columns of 220 px at the least, `auto-fill`, so a lone card is not stretched); the cards of a row are as tall as the tallest; choosing changes no box. Search is the caller's (the groups it gives are the ones that match). | The kinds gallery (PR 4). Study slice P2. |
| `Icon` registry | `cloud` and `git-branch` (Lucide, ISC, 24 artboard, one ink stroke of 2: 317 bytes, so the registry's budget rises by 350, to 33,927). The SDK names `cloud` as the glyph of its AWS type. NOTICE already carries Lucide's and Feather's notices. | The category glyphs of the gallery (cloud, source control); a plugin that declares the icon `cloud` is drawn. |
| form probe (`packages/kit/probes/form-probe.mjs`), `scripts/ci/probe-units` | A `choicecards` section (real key presses in WebKit and Chromium: the Tab stop, Tab out and Shift+Tab back, the arrows across the groups and their wrap, Home and End, Space, Enter, a card that cannot be chosen reached and never chosen, its reason as the tip on the pointer over its title and its line, the ring, the focus ring, choosing moves nothing, rows of equal height, the check inside its card, two columns in a wide box and one in 240 px) and nine negative controls, which run in both engines (a control names the `engines` it runs in; the others of the file stay Chromium only); `ChoiceCards` is among the parts axe judges in the engine, in Void and Light. | Rule 28. |
| kit docs, API report | Guidance for `ChoiceCards` (the docs build fails without it); `kit.api.md` and `src/generated/examples.ts` regenerated. | The kit's conventions. |
| vocabulary guard (`packages/kit/eslint/vocabulary.mjs`, a file shared with the brand marks) | `CATALOG_ALLOWANCE`, one more entry of `ALLOWANCES` beside the brand marks': the two files of the Credentials page's catalog (`core/kinds.ts`, `core/kinds.test.ts`) may say `Kubernetes`, `k8s`, `kubectl` and `kubeconfig`, and no other plugin word. A test says the same words are still refused in a neighbouring file, in another extension, in another page and in the kit, and that a pod or a namespace is refused in the catalog itself. | The owner's decision: a built-in kind of credential names a real product ("Kubernetes bearer token"), and the catalog is the one place the page may say so. The files do not exist yet: the catalog is the last pull request of the stack. The brand marks' own allowance (`core/brands.ts`) is theirs. |

## What ran (PR 1)

`uptime` before the runs: load average 5 to 12 on a shared machine.

- **Unit tests** (`packages/kit/src/components/ChoiceCards/ChoiceCards.test.tsx`, 30 tests, jsdom, plus axe-core over every example): ten one-line breakages of the part, one at a time, in a copy restored afterwards, each turn tests red and the file is green again: no wrap at the ends (1), arrows that do not choose (2), an Enter that does not go on (3), a card that cannot be chosen that is chosen (2), every card a Tab stop (4), an unavailable card that can be checked (1), no check mark (1), empty groups drawn (2), the reason not said as the line (1), a chord taken for the group's (1). (The tests were written with the code, as `CUV3` says of its own.)
- **Kit `verify`** (`pnpm --filter @omniviewdev/kit run refresh`, then `verify`: generate:check, tsc, stylelint, tests, build, API report), on the rebased head: rc 0, 260 files and 6,413 tests. `eslint packages/kit/eslint packages/kit/probes/form-probe.mjs packages/kit/src/components/ChoiceCards scripts/ci/probe-units/form.mjs`, `lint:ui-policy`, `node scripts/ci/probe-shards.mjs check`: ok.
- **Form probe**, the `choicecards` section, WebKit and Chromium at 1440 x 900 and 1280 x 800: 104 checks, every one of the section passes. The probe also reports `ResizeObserver loop completed with undelivered notifications` as a page error in WebKit; it is on `main` as well (the parts page was built from `main`'s examples, without these, and logs the same at load), so it is not this change's.
- **Negative controls** (rule 28), each in Chromium and in WebKit at 1440 x 900 with the clean page and the perturbed one, then with its own assertion removed (`ASSERTION_OFF=says`):

  | Control | Perturbation | Assertion | With it | Assertion removed |
  | --- | --- | --- | --- | --- |
  | `cards-tab-stop` | every card is a Tab stop | `choicecards/stop`, `choicecards/tab` | detected, both engines | NOT DETECTED, both |
  | `cards-arrows` | the arrows move nothing | `choicecards/arrows` | detected, both | NOT DETECTED, both |
  | `cards-enter` | Enter goes on with nothing | `choicecards/enter` | detected, both | NOT DETECTED, both |
  | `cards-ring` | the chosen card has no ring of its own | `choicecards/ring` | detected, both | NOT DETECTED, both |
  | `cards-focus` | a card the keys moved to has no focus ring | `choicecards/focus` | detected, both | NOT DETECTED, both |
  | `cards-stay` | the chosen card grows | `choicecards/stay` | detected, both | NOT DETECTED, both |
  | `cards-row` | cards are not as tall as the tallest of their row | `choicecards/row` | detected, both | NOT DETECTED, both |
  | `cards-unavailable` | a card that cannot be chosen is not `aria-disabled` | `choicecards/unavailable-exposed` | detected, both | NOT DETECTED, both |
  | `cards-unavailable-tip` | the text of a card that cannot be chosen is a clipping trigger of its own | `choicecards/unavailable-tip` | detected, both | NOT DETECTED, both |

  The first run of `cards-row` was NOT DETECTED with the fault planted: both cards of the row had two lines of text at the width of the page, so planting `align-self: start` changed nothing. The example's first card now has a short line, so a row has cards of different heights.

## Screenshots (PR 1)

WebKit, 1440 x 900, Void, the parts page: `CUG-assets/kit/ChoiceCards-<Example>-webkit-1440x900.png` for `NoneChosen`, `OneChosen`, `OneUnavailable` (and `OneUnavailable-focused`: the arrows moved onto the card that cannot be chosen, its reason as its line and its tip), `CallerMark`, `Searchable`, `NarrowContainer`, and `Icon-AllGlyphs-webkit-1440x900.png` (the registry with the two new glyphs).

## Not verified (PR 1)

- The root `pnpm test` and `pnpm lint` were not run whole (CI runs them). The kit probe (`kit-probe.mjs`) was not run: `main` is red in it already, in parts this change does not touch (`CUV3`), and the part has no case in it. The form probe's other sections were run clean before the rebase (2,866 checks, 0 failures) and not again after it: the sections do not touch this change.
- Linux and Windows.

## PR 2: what changes

The page says a type, a slot, an issuer, an issuer's setting and an input by the words its plugin declares (the SDK's presentation: titles, descriptions, labels, help, examples, defaults, order, choices), then by its own words (`core/titles.ts`), then by the id or the name it is asked by. Before this, the entry form said the declared words (#1054); the list, the detail, the slots, the issuer sheet and the bind sheet still named types, slots and issuers as they did.

- **Store.** It reads what each plugin that runs declares (`GetCredentialDeclarations`) and the issuers (`ListCredentialIssuers`) with the status, before the lists, and for a plugin that starts; it keeps them across reads (a plugin that stops keeps its words) and puts them in the snapshot: `words`, `declared(plugin)`, `declaredAll`. A read that comes again (the window shown again, a reset) asks only for the plugins that have not answered, once for each read, and for the issuers only when one of those is asked or they were never read: what a plugin declares does not change while it runs. A read that fails leaves what the page had and tells nobody: the words are not what a person came for.
- **`core/presentation.ts`**: `Presentation` (`typeTitle`, `slotTitle`, `issuerTitle`, `inputTitle`), `NO_WORDS`, `presentationOf`. A type is titled once for all plugins, by the first that declares it; a slot by its plugin; an issuer and its inputs by the issuer. `core/entry.ts` reads a slot's title and description, `core/issuers.ts` an issuer's title and description, each setting's label, help, example, default, order and choices, and each input's title and description (all cleaned and bounded as every text of a plugin's is).
- **`core/model.ts`, `core/slots.ts`**: `typeWord` is the declared title; `UsedBy.slotTitle`, `InputUse.title`, `ReadBy.inputTitle`, `Row.issuerTitle`, `SlotRow.slotTitle`, `slotNote` and `takes`.
- **Views.** The Slot column, its filter and its search; the slot's detail (what it is for, what it takes by type title); the detail's Lease, Inputs and Used by; the bind sheet's slot choice and fact; the issued sheet (the issuer by its title with its line, each setting by its label with its help, example, default, choices and order, each input by its title).
- `hooks.ts` `useSlotDeclarations` goes: the connections' side and the issued sheet read the snapshot's. The page's read contract moved with it: it reads the status, the plugins, what they declare, the issuers and the lists, and the tests that said nothing is read for declarations until a sheet or the connections' side is shown say what is read now. The sheets that enter a credential and bind a slot still read a plugin's declarations again when they open: what is entered is what the plugin declares now.
- **A label of one long word.** A plugin's label is up to 64 characters and need not have a break; in the kit's aligned layout the label's track is 96 to 140 px, and a label that could not break ran under the control and past the sheet's edge, so the sheet that makes an issued credential scrolled sideways (812 px of content in 630). The kit's `Field` label now breaks a long word in its track and may shrink below it (`overflow-wrap: anywhere`, `min-width: 0`, in every layout): `label.css.test.ts` holds the rules, and the probe's `longwords` section holds the sheet in both engines, with a plugin that names an issuer's setting and input by 64 W's. The kit's `verify` passes with it (rc 0).

## What ran (PR 2)

`uptime` before the probe: load average 7 to 11.

- `pnpm exec tsc -p tsconfig.app.json --noEmit` and `-p tsconfig.test.json --noEmit`: rc 0 (after `task packages`, which the rebase onto `main` needed).
- `pnpm exec vitest run ui-next/shell/credentials-page` (the VM pool): 21 files, 580 tests pass. New: `core/presentation.test.ts` (words before the page's own, the same slot name in two plugins and the same input name in two issuers kept apart, the first declaration of a type wins, a slot row's title, note and types), `core/entry.test.ts`, `core/issuers.test.ts`, `core/model.test.ts` (the words reach the row, the chain and the issuer), `store.test.ts` (the store reads both and says the words; a read that comes again asks only for what has not answered, and a plugin that cannot say is asked again by the next read and as the sheet that makes an issued credential opens, and is not counted as one that declares nothing; a plugin that runs again after it was stopped is asked again; the wait on what the plugins declare says the page is waiting), `core/text.test.ts` and `core/entry.test.ts` and `core/issuers.test.ts` (the value of a choice and what a field starts with are kept as the plugin wrote them, and the words that name a choice are cleaned), and page tests (a required setting that has choices and no placeholder shows as not chosen; the sheet asks a plugin again that could not say). The tests that pinned the old read sequence say the new one.
- `pnpm exec eslint ui-next/shell/credentials-page`: clean.
- **Credentials probe**, every section, WebKit and Chromium at 1440 x 900 and 1280 x 800, `FONT_DELAY_MS=40`: ok. Its first run with the store reading declarations again on every read failed `idle.visible` (the window shown again after it was hidden must make one read, of the status and the lists), which is how the store came to ask only for what is missing. The `presented` scene now has the plugin say its slots (`API access`, `Deploy hook`, each with a line) and its issuer, the issuer's settings and its input in words of their own, and checks the Slot column, a slot's detail, the issuer's option, each setting's label, help and choices, and the input's title and line.
- **Negative controls** (the probe's own, 1440 x 900), each with the clean page and the perturbed one, then with its assertion removed (`ASSERTION_OFF`). The three that this change added ran in Chromium first, and in WebKit (`ENGINES=webkit`) after the review asked for it:

  | Control | Perturbation | Assertion | With it | Assertion removed |
  | --- | --- | --- | --- | --- |
  | `slot-raw` | the title of a slot is gone from the Slot column: the name shows | `presented.slots` | detected (Chromium, WebKit) | NOT DETECTED (Chromium, WebKit) |
  | `issuer-raw` | the title of an issuer is gone from the list of issuers: the id shows | `presented.issuer` | detected (Chromium, WebKit) | NOT DETECTED (Chromium, WebKit) |
  | `origin-hidden` (before this change) | the words of the SDK's types are gone from the Type list | `scene.presented` | detected (Chromium) | NOT DETECTED (Chromium) |
  | `label-nowrap` | the label's wrap is taken away (what it was before the kit's label broke a long word) | `longwords.issued` | detected (Chromium, WebKit) | NOT DETECTED (Chromium, WebKit) |

## Screenshots (PR 2)

WebKit, 1440 x 900, Void, the `presented` world: `CUG-assets/page/presented-slots-webkit-1440x900.png` (the connections' side: each slot by its title, the slot's detail with what it is for and what it takes) and `CUG-assets/page/presented-issuer-webkit-1440x900.png` (the sheet that makes an issued credential: the issuer by its title with its line, each setting by its label with its help, example and choices, the credential it reads by its title).

## Not verified (PR 2)

- The words on the credential list and the detail are covered by the unit tests (`model.test.ts`, `presentation.test.ts`) and by the page tests, and the probe's `presented` world declares no type title that differs from the page's own: the list's words did not change there, so the probe does not see them.
- The bind sheet's slot choice by title is covered by the page tests, not by a probe scene.

## Dev tools

- `/tmp/p4-shots-kit.mjs` (throwaway, not committed): Playwright through `packages/kit/probes/serve.mjs` and `probe-lib.mjs`; opens the parts page of a build in `DIST` and takes the screenshots above.
- `/tmp/p4-mutants.py` (throwaway, not committed): the ten one-line breakages of `ChoiceCards.tsx`, one at a time, with the file restored after each.

## Log

- 2026-12-09: worktree made from `origin/main`, packages built; the study, the owner's screenshots of the earlier app and `docs/ui-next/AGENTS.md` read. The host and the kit are plugin-agnostic and the vocabulary guard (`packages/kit/eslint/vocabulary.mjs`) refuses the Kubernetes words in `ui-next/` and the kit. First plan: neutral names for the Kubernetes group and kinds.
- 2026-12-09: PR 1 written (kit): `ChoiceCards`, two glyphs, examples, tests, the form probe's `choicecards` section and eight negative controls, docs guidance, API report.
- 2026-12-13: the owner's decision supersedes that plan: the catalog's files may name real products (`CATALOG_ALLOWANCE`, a scoped allowance in the guard, with a test that the words are still refused everywhere else), so the group and its kinds are named "Kubernetes", "Kubernetes bearer token", and so on; a declared category the page has no word for is still titled by its id read as words.
- 2026-12-13: PR 1 rebased onto `91006acd6`, and again onto `230a6fe3f` (#1059, the brand marks, which added its own allowance to the same guard: both stay); CodeRabbit's three findings fixed: the ids of the groups and of the cards are in separate namespaces (a group named `0-title` named the first card), the text of a card that cannot be chosen is no clipping trigger (the pointer on it shows the reason), the card controls run in WebKit as well (`engines`); the kit's type check, as `main` has it now, flagged one unchecked index in the test, which is fixed.
- 2026-12-13: PR 2 written (page): the words a plugin declares for its slots, issuers, settings and inputs, on every surface.
- 2026-12-13: review of PR 2 (S1): a label of one long word of 64 characters ran out of the kit's aligned label track and the issued sheet scrolled sideways; fixed in the kit's `Field` label, with a stylesheet test, a probe section (`longwords`) and a control (`label-nowrap`).
- 2026-12-13: CodeRabbit on PR 2 once its base was `main`: the controls of this change run in WebKit too (table above); the value of a choice and what a setting starts with are sent as the plugin declared them and not cleaned as text (two spaces stay two); a required setting with choices and no placeholder now shows as not chosen (it showed its first choice without having chosen it, and a single choice could not be chosen at all); a plugin that could not say what it declares is asked again (as the sheet that makes an issued credential opens, and by the next read) and is not counted as one that declares nothing; a plugin that runs again after it was stopped is asked again; the wait on what the plugins declare is one wait, with the way to stop it.
