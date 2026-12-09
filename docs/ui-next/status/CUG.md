# CUG · The Credentials page's kind gallery, and the words a plugin declares on every surface

Worktree `~/Repos/omniviewdev/worktrees/p4-gallery`, cut from `origin/main` `93a7d02f2` (#1054). Stacked pull requests, one commit each, in this order (each is based on the one before it; the heads are in the pull requests' descriptions, since a commit cannot hold its own id):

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
| form probe (`packages/kit/probes/form-probe.mjs`), `scripts/ci/probe-units` | A `choicecards` section (real key presses in WebKit and Chromium: the Tab stop, Tab out and Shift+Tab back, the arrows across the groups and their wrap, Home and End, Space, Enter, a card that cannot be chosen reached and never chosen, the ring, the focus ring, choosing moves nothing, rows of equal height, the check inside its card, two columns in a wide box and one in 240 px) and eight negative controls; `ChoiceCards` is among the parts axe judges in the engine, in Void and Light. | Rule 28. |
| kit docs, API report | Guidance for `ChoiceCards` (the docs build fails without it); `kit.api.md` and `src/generated/examples.ts` regenerated. | The kit's conventions. |

## What ran (PR 1)

`uptime` before the runs: load average 5 to 12 on a shared machine.

- **Unit tests** (`packages/kit/src/components/ChoiceCards/ChoiceCards.test.tsx`, 30 tests, jsdom, plus axe-core over every example): ten one-line breakages of the part, one at a time, in a copy restored afterwards, each turn tests red and the file is green again: no wrap at the ends (1), arrows that do not choose (2), an Enter that does not go on (3), a card that cannot be chosen that is chosen (2), every card a Tab stop (4), an unavailable card that can be checked (1), no check mark (1), empty groups drawn (2), the reason not said as the line (1), a chord taken for the group's (1). (The tests were written with the code, as `CUV3` says of its own.)
- **Kit `verify`** (`pnpm --filter @omniviewdev/kit run refresh`, then `verify`: generate:check, tsc, stylelint, tests, build, API report): rc 0, 245 files and 6,033 tests. `eslint packages/kit` (React Compiler rules included), `lint:ui-policy`, `node scripts/ci/probe-shards.mjs check` and its tests (84): ok.
- **Form probe**, the `choicecards` section, WebKit and Chromium at 1440 x 900: 50 checks, 0 failures.
- **Negative controls** (rule 28), each in Chromium at 1440 x 900 with the clean page and the perturbed one, then with its own assertion removed (`ASSERTION_OFF=says`):

  | Control | Perturbation | Assertion | With it | Assertion removed |
  | --- | --- | --- | --- | --- |
  | `cards-tab-stop` | every card is a Tab stop | `choicecards/stop`, `choicecards/tab` | detected | NOT DETECTED |
  | `cards-arrows` | the arrows move nothing | `choicecards/arrows` | detected | NOT DETECTED |
  | `cards-enter` | Enter goes on with nothing | `choicecards/enter` | detected | NOT DETECTED |
  | `cards-ring` | the chosen card has no ring of its own | `choicecards/ring` | detected | NOT DETECTED |
  | `cards-focus` | a card the keys moved to has no focus ring | `choicecards/focus` | detected | NOT DETECTED |
  | `cards-stay` | the chosen card grows | `choicecards/stay` | detected | NOT DETECTED |
  | `cards-row` | cards are not as tall as the tallest of their row | `choicecards/row` | detected | NOT DETECTED |
  | `cards-unavailable` | a card that cannot be chosen is not `aria-disabled` | `choicecards/unavailable-exposed` | detected | NOT DETECTED |

  The first run of `cards-row` was NOT DETECTED with the fault planted: both cards of the row had two lines of text at the width of the page, so planting `align-self: start` changed nothing. The example's first card now has a short line, so a row has cards of different heights.

## Screenshots (PR 1)

WebKit, 1440 x 900, Void, the parts page: `CUG-assets/kit/ChoiceCards-<Example>-webkit-1440x900.png` for `NoneChosen`, `OneChosen`, `OneUnavailable` (and `OneUnavailable-focused`: the arrows moved onto the card that cannot be chosen, its reason as its line and its tip), `CallerMark`, `Searchable`, `NarrowContainer`, and `Icon-AllGlyphs-webkit-1440x900.png` (the registry with the two new glyphs).

## Not verified

- The root `pnpm test` and `pnpm lint` were not run whole (CI runs them). The kit probe (`kit-probe.mjs`) was not run: `main` is red in it already, in parts this change does not touch (`CUV3`), and the part has no case in it.
- Linux and Windows.

## Dev tools

- `/tmp/p4-shots-kit.mjs` (throwaway, not committed): Playwright through `packages/kit/probes/serve.mjs` and `probe-lib.mjs`; opens the parts page of a build in `DIST` and takes the screenshots above.
- `/tmp/p4-mutants.py` (throwaway, not committed): the ten one-line breakages of `ChoiceCards.tsx`, one at a time, with the file restored after each.

## Log

- 2026-12-09: worktree made from `origin/main`, packages built; the study, the owner's screenshots of the earlier app and `docs/ui-next/AGENTS.md` read. The host and the kit are plugin-agnostic and the vocabulary guard (`packages/kit/eslint/vocabulary.mjs`) refuses the Kubernetes words in `ui-next/` and the kit, so the study's Kubernetes group and kinds are named for what they are (a cluster's API) and a declared category the page has no word for is titled by its id read as words.
- 2026-12-09: PR 1 written (kit): `ChoiceCards`, two glyphs, examples, tests, the form probe's `choicecards` section and eight negative controls, docs guidance, API report.
- 2026-12-09: PR 2 written (page): the store reads what the plugins declare and the issuers, and the page says a type, a slot, an issuer, a setting and an input by the words its plugin declares.

## PR 2 (declared words): what changes

The page says a type, a slot, an issuer, an issuer's setting and an input by the words its plugin declares (the SDK's presentation: titles, descriptions, labels, help, examples, defaults, order, choices), then by its own words (`core/titles.ts`), then by the id or the name it is asked by.

- The store reads what each plugin that runs declares (`GetCredentialDeclarations`) and the issuers (`ListCredentialIssuers`) in `readAll` (the store usable, or a person asked) and for a plugin that is new in `readInventory`, keeps them across reads (a plugin that stops keeps its words) and puts them in the snapshot: `words`, `declared(plugin)`, `declaredAll`. A read that fails leaves what the page had and tells nobody: the words are not what a person came for.
- `core/presentation.ts`: `Presentation` (`typeTitle`, `slotTitle`, `issuerTitle`, `inputTitle`), `NO_WORDS`, `presentationOf`. A type is titled once for all plugins, by the first that declares it; a slot by its plugin; an issuer and its inputs by the issuer.
- `core/model.ts` and `core/slots.ts`: `typeWord` is the declared title; `UsedBy.slotTitle`, `InputUse.title`, `ReadBy.inputTitle`, `Row.issuerTitle`, `SlotRow.slotTitle`, `slotNote`, `takes`.
- Views: the Slot column, its filter and search; the slot's detail (what it is for, what it takes by type title); the detail's Lease, Inputs and Used by; the bind sheet's slot choice and fact; the issued sheet (the issuer by title with its line, each setting by label with its help, example, default, choices and order, each input by title).
- `hooks.ts` `useSlotDeclarations` goes: the connections' side and the issued sheet read the snapshot's. The read contract moved with it: the page reads the status, the plugins, what they declare, the issuers and the lists, and the tests that said nothing is read for declarations until a sheet or the connections' side is shown say what is read now. The sheets that enter a credential and bind a slot still read a plugin's declarations again when they open: what is entered is what the plugin declares now.

## What ran (PR 2)

- `pnpm exec tsc -p tsconfig.app.json --noEmit` and `-p tsconfig.test.json --noEmit`: rc 0.
- `pnpm exec vitest run ui-next/shell/credentials-page` (the VM pool): 20 files, 565 tests pass. New: `core/presentation.test.ts` (words before the page's own, the same slot name in two plugins and the same input name in two issuers kept apart, the first declaration of a type wins, a slot row's title, note and types), `core/entry.test.ts`, `core/issuers.test.ts`, `core/model.test.ts` (the words reach the row, the chain and the issuer), `store.test.ts` (the store reads both and says the words). The fourteen tests that pinned the old read sequence say the new one.
- `pnpm exec eslint ui-next/shell/credentials-page`: clean.

## Not verified (PR 2)

- The credentials probe's `presented` scene (`testing.ts`) was not extended with slot and issuer words: the twin's default fixtures declare none, so the probe's text is unchanged, and the words are covered by the unit, store and page tests above and by the gallery's scenes in the next pull request.
