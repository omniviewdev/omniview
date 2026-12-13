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

## Not verified

- The root `pnpm test` and `pnpm lint` were not run whole (CI runs them). The kit probe (`kit-probe.mjs`) was not run: `main` is red in it already, in parts this change does not touch (`CUV3`), and the part has no case in it. The form probe's other sections were run clean before the rebase (2,866 checks, 0 failures) and not again after it: the sections do not touch this change.
- Linux and Windows.

## Dev tools

- `/tmp/p4-shots-kit.mjs` (throwaway, not committed): Playwright through `packages/kit/probes/serve.mjs` and `probe-lib.mjs`; opens the parts page of a build in `DIST` and takes the screenshots above.
- `/tmp/p4-mutants.py` (throwaway, not committed): the ten one-line breakages of `ChoiceCards.tsx`, one at a time, with the file restored after each.

## Log

- 2026-12-09: worktree made from `origin/main`, packages built; the study, the owner's screenshots of the earlier app and `docs/ui-next/AGENTS.md` read. The host and the kit are plugin-agnostic and the vocabulary guard (`packages/kit/eslint/vocabulary.mjs`) refuses the Kubernetes words in `ui-next/` and the kit. First plan: neutral names for the Kubernetes group and kinds.
- 2026-12-09: PR 1 written (kit): `ChoiceCards`, two glyphs, examples, tests, the form probe's `choicecards` section and eight negative controls, docs guidance, API report.
- 2026-12-13: the owner's decision supersedes that plan: the catalog's files may name real products (`CATALOG_ALLOWANCE`, a scoped allowance in the guard, with a test that the words are still refused everywhere else), so the group and its kinds are named "Kubernetes", "Kubernetes bearer token", and so on; a declared category the page has no word for is still titled by its id read as words.
- 2026-12-13: PR 1 rebased onto `91006acd6`, and again onto `230a6fe3f` (#1059, the brand marks, which added its own allowance to the same guard: both stay); CodeRabbit's three findings fixed: the ids of the groups and of the cards are in separate namespaces (a group named `0-title` named the first card), the text of a card that cannot be chosen is no clipping trigger (the pointer on it shows the reason), the card controls run in WebKit as well (`engines`); the kit's type check, as `main` has it now, flagged one unchecked index in the test, which is fixed.
