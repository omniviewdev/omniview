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

## PR 2 (declared words): work in progress, saved on `wip/credentials-declared-words`

Not finished and not a pull request: the branch does not type-check yet (the tests that build a `SlotDeclaration` by hand need its two new members, and the store tests' call sequences gain the declarations reads). Done: `core/types.ts` (`WireDeclarations.slots` and `WireIssuer` carry the declared title, description, and each parameter's label, help, example, default, order and choices; `UsedBy.slotTitle`, `InputUse.title`, `ReadBy.inputTitle`, `Row.issuerTitle`), `core/entry.ts` (`SlotDeclaration` has `title` (its name where none is declared) and `description`; `choicesOf`, `SAY` and `MAX_CHOICES` are exported), `core/issuers.ts` (`IssuerFacts` has `title`, `description`, `IssuerParameter[]` in the order a form shows them, `IssuerInput[]`), `core/presentation.ts` (`Presentation`, `NO_WORDS`, `presentationOf(declared, issuers)`: the declared words first, the page's own after, the id or name last).

Left, in this order:

1. `core/model.ts`: thread a `Presentation` (default `NO_WORDS`) through `rowsOfAll`, `rowsOf`, `credentialRow`, `bindingUse`, `usesOf`, `chainOf` and `inputsOf`: `typeWord` from `typeTitle`, `UsedBy.slotTitle`, `InputUse.title`, `ReadBy.inputTitle`, `Row.issuerTitle`.
2. `store.ts`: keep `declared` (by plugin) and the issuer list; read them for every running plugin in `readAll` before the lists (store usable, or a person asked) and in `readInventory` (store usable), so a plugin that starts is read; `presentationOf` them; pass it to `rowsOfAll`; the snapshot gets `declared(plugin)` and `declaredAll`. `hooks.ts` `useSlotDeclarations` goes (ConnectionsView and IssuedSheet read the snapshot's).
3. `core/slots.ts`, `SlotDetail.tsx`, `ConnectionsList.tsx`, `catalog.ts`: the slot by its title (column, filter, search), what it takes by type titles, its description.
4. `Detail.tsx` (the issuer's title in Lease, input and slot titles in Inputs and Used by), `BindSheet.tsx` (slot options and fact by title), `IssuedSheet.tsx` (issuer by title with its line, each setting by label with its help, example, default, choices and order, each input by title).
5. `testing.ts`: slot and issuer presentation in the `presented` world, and the probe's `presented` scene reads the list, the detail, the slots, the issuer sheet and the bind sheet; tests for each.
