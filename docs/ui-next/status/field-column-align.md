# Field controls end in one column

Status: in review — https://github.com/omniviewdev/omniview/pull/1391 (open against `main`, not merged)

Started: 2026-12-19
Branch: fix/ui-next-field-control-align

## Goal

Make a field that carries buttons at its end (Show/Hide, Replace, Clear) end where the other controls on a row end, and stop the neighbouring kinds from drifting, so the page's right-hand column is one column at both edges. Owner's order 2026-12-19: "secret and number fields not aligning on some pages — fix the alignment and add lint/structural rules so it does not come back".

## Surface

`SecretInput` sizes itself by the width scale and its field by the width scale too, and puts the buttons outside the box (`packages/kit/src/components/SecretInput/SecretInput.module.css:35`, `:43`, `:60`): a `normal` secret is 280 px of field plus an 8 px gap plus a 24 px button — 312 px, against 280 px for `TextInput` in the same slot. `ui-next/shell/settings/view/SettingRow.tsx:202` gives every control on a settings row the same declared width, so the secret overshoots the column by its own buttons. The multiline variant already sized the box (`:71-79`) and let the textarea take the rest, so the part contradicts itself.

Measured on the built fixture (`case=window`, `plugins=installed`, a stored `telemetry.endpoint_header` so the secret shows Replace), WebKit at 1280x800, before:

| page | what sits in the column | box right edge | field left edge |
| --- | --- | --- | --- |
| Telemetry | `TextInput` normal, `SecretInput` normal | 1223 · 1231 | 943 · 988 |
| Appearance | three text fields inside a folded block, plus a stepper | 1223 · 1174.19 | 943 · 1023 |

The folded block's rows end 8 px short of the page's column: `[data-ov-part='body']` is inset by `--ov-spacing-8` on both sides (`packages/kit/src/components/Disclosure/Disclosure.module.css:70`), and the host's page column is right-aligned (`ui-next/shell/settings/view/Page.module.css:47`).

## Decisions

- **The declared width is the width of the box**: the buttons sit inside it and the field takes the rest. This is what `SettingRow` already implies (it hands every control the same declared width), what the row's column needs, and what the part's multiline variant already does. The consequence is that a declared width must be enough for the buttons the state draws, which is what the next bullet settles for the narrowest step.
- **A secret offers no width below `normal`.** `short` (112 px) cannot hold what a secret carries in every state: Show is 28 px, Replace at least 64 px, and two gaps of 4 px — 100 px of the 112 px, leaving 12 px of field, which its own padding and border exceed. Buttons under the field instead would make a state change the box's height, and a wider box is the defect this row removes. So `SecretInputWidth` is `normal | wide | fill` and the stylesheet has no `short` rule (design 16 S126: a state is a paint, never a size). Nothing asked for one: `SettingRow` gives `normal`, `EntrySheet` gives the place.
- **One scale for all three widths**: 112/280/320 were literals repeated in `TextInput`, `TextArea` and `SecretInput`, so they could drift apart and no lint could see it. They become `--ov-field-width-short|normal|wide` from `manifest.ts`; parts and host use the token, and stylelint rejects a bare literal of the scale. `inline-size` is left alone: `Slider`, `ScopePicker`, `FindBar` and `SettingRow` use it for their own reasons, and `FindBar.css.test.tsx:32` pins `flex-basis` against `inline-size` as strings.
- **The nested block keeps its label indent**, loses only its trailing inset: a block of settings rows whose body holds the rows list gets `padding-inline-end: 0` (`ui-next/shell/settings/view/Page.module.css`), so its rows join the page's column at the end while the label still sits in from the page's labels.

## Where it lands

- `packages/kit/tokens/manifest.ts` — `FIELD_WIDTHS` scale (short 112, normal 280, wide 320).
- `packages/kit/tokens/render.ts` — emits `--ov-field-width-*` after `--ov-control-height` in `tokens.css` and in `TokenName`.
- `packages/kit/src/generated/{tokens.css,tokenNames.ts}`, `packages/kit/api/kit.api.md` — generated.
- `packages/kit-docs/scripts/foundations.ts` — the site's token index must know the value of every token and place every one in a group: `field-width-short|normal|wide` registered as constants and a `Field widths` group in `SCALE_GROUPS`; `scripts/{foundations,pages}.test.ts` hold the counts (185 tokens in 30 groups).
- `packages/kit/src/components/SecretInput/SecretInput.tsx` — `SecretInputWidth` is `normal | wide | fill`, with the arithmetic that rules out `short` written on it.
- `packages/kit/src/components/SecretInput/SecretInput.module.css` — the width scale on the root box; the field flexes inside it; the multiline rules lost their duplicated width block (they now take the same scale from the same place).
- `packages/kit/src/components/{TextInput/TextInput.module.css,TextArea/TextArea.module.css}` — literals replaced by the tokens; the comment states that the width is the box.
- `packages/kit/stylelint.config.mjs` — a `width` of 112/280/320 px anywhere in the kit is rejected; the same list applies to the host through the root config's kit import; `src/**/*.examples.module.css` is an override, so an example on its own stage may still size itself.
- `packages/kit/scripts/stylelint.test.ts` — the scale passes as a token, a literal is rejected (280 and 112), a host file is held to the same rule, an example is exempt, and `min-width`/`max-width` of 280 px stay allowed.
- `packages/kit/src/components/FormControl/fieldBox.test.ts` — structural: the part's box (`TextInput .input`, `TextArea .root`, `SecretInput .root`) carries the three width tokens, `fill` and a `max-width` cap; `SecretInput`'s field flexes with `min-width: 0` and declares no width of its own, its buttons do not flex and the reserve is one control square; the multiline box takes the width, not the textarea.
- `ui-next/shell/settings/view/Page.module.css` — a disclosure body that holds a page's rows list keeps no trailing inset.
- `ui-next/shell/settings/view/Page.css.test.ts` — the same rule read as text, so it is checked on every `pnpm test`, not only at night.
- `ui-next/shell/probes/settings-page.mjs` — `page.rows.column`: after the page's rows are read closed, every disclosure on the page is opened and the column is read again; one end is wanted.
- `packages/kit/probes/form-cases.mjs` — `secret-not-set` and `secret-saved` skip the box/field width and the button's `x` for `parity`, with the erratum written where the skip is.

## Verification

- `pnpm --filter @omniviewdev/kit run verify` — lint, `api:check` after `api:update`, build, and **7325 tests** in 52 files green; `stylelint.test.ts` (15 tests) and `fieldBox.test.ts` (4 tests) included.
- `pnpm test` at the root — **814 files, 17949 passed, 7 skipped** (`Page.css.test.ts` included); `pnpm test ui-next` — 663 files, 16008 passed.
- `tsc -p tsconfig.app.json --noEmit` and `-p tsconfig.test.json --noEmit` — clean.
- `eslint ui-next packages/kit --report-unused-disable-directives` — clean (8 `react-hooks/incompatible-library` warnings, all in `PodsSurface.tsx`/`FilesSurface.tsx`, pre-existing on `main`). The full `pnpm lint` aborts under this machine's load average (8) with a V8 crash; with `NODE_OPTIONS=--max-old-space-size=8192` it reports the same pre-existing warnings and no errors.
- `pnpm build` (`OMNIVIEW_UI=next`) green, so the host compiles against the new part geometry.
- Parts page (`/?screen=parts`), all 947 examples, WebKit at 1280x800, before and after the change: **identical** fault set (22 each, listed below). Measured per example: the box that carries `data-ov-width` equals its role's scale within 1 px, the content inside it ends before the box's end, and no box reaches past the document.
  - The 22 are the scan's own limitations, not defects: `NumberInput`/`PinInput` at `fill` are clamped by the stage's `max-width: 100%` (their stage is 212 px wide), `Readout` sizes by `ch` rather than the scale, and the `Field/Row*`, `FieldLabel/*`, `FormGroup/Row*` figures are the 731 px figures of a row inside an example that itself exceeds the viewport; the document did not overflow (`documentElement.scrollWidth` 1280) in either state.
- Settings window, telemetry page, WebKit 1280x800, stored secret, after the fix:

| row | control | box |
| --- | --- | --- |
| Endpoint | `input:normal` | 951..1231, w=280 |
| Endpoint header | `secret:normal` | 951..1231, w=280 |
| Deployment tag | `input:normal` | 951..1231, w=280 |

  and the page's column ends in one value, 1231 (before: 1223 and 1231, and the secret's field started at 988 against 943).
- `SECTIONS=page node ui-next/shell/probes/settings-probe.mjs` — **2544 checks, 0 failures** (webkit + chromium, 1440x900 + 1280x800), including the new opened-block column check.
- Negative control for that check: with `padding-inline-end` put back on the disclosure body, the page section reports exactly one failure — `page.rows.column webkit@1440x900 void telemetry: with the blocks opened the controls' columns end at 1342, 1334`. Nothing else catches that fault, because the rows a folded block holds are not in the page until it is opened.
- Negative control for `fieldBox.test.ts`: `width: var(--ov-field-width-normal)` written on `SecretInput`'s `.input` (a token, so `stylelint` accepts the file: exit 0) fails the guard with `expected 'var(--ov-field-width-normal)' to be undefined` at `:50`. That is the fault the value rule cannot see: the width on the wrong node is what makes the box wider than it was told.
- `ENGINES=webkit VIEWPORTS=1440x900 ONLY='^secret' node packages/kit/probes/form-probe.mjs` — the same single pre-existing failure (the parts page's `ResizeObserver loop` page error) before and after the change.
- Full form probe, both engines and viewports: `main` **2870 checks / 394 failures**, this branch **2870 / 394**, same lines (pre-existing nightly red: the mock's control border and lane colours against the kit's tokens, and the two `ResizeObserver` page errors). The deliberate mock deviation is covered by the recorded skips, so the width change costs nothing in parity.

## Errata

- `packages/kit/probes/form-cases.mjs` — `secret-not-set` skips `w` on the box and the field and `x` on the Show button and its icon; `secret-saved` skips `w` on the field, plus the background, border and colour the kit gives a read-only field the mock has no equivalent of. Reason recorded there: the box is now the declared width with the buttons inside it, where the mock's `.settings-secret` is an `inline-flex` of field plus button. The host's own number (`ui-next/shell/probes/settings-page.mjs`, `page.rows.column`) is what the alignment is measured against, and the page check passes with the blocks opened.
- The page's column steps by the scrollbar's 15 px between pages that scroll and pages that do not (1223/1231 without the secret row, 1208/1216 with it). That is the page's own gutter, not the field's: `scrollbar-gutter: stable` would move every page's numbers against the mock reference the settings probe holds. For the lead.

## Dev tools

```bash
# a token is not finished until the documentation site builds: kit verify does not cover kit-docs
pnpm --filter @omniviewdev/kit-docs build

# the settings pages, with each page's folded blocks opened before the column is read
SECTIONS=page SHOTS=/tmp/align-shots node ui-next/shell/probes/settings-probe.mjs

# the secret examples against the mock
ONLY='^secret' ENGINES=webkit VIEWPORTS=1440x900 node packages/kit/probes/form-probe.mjs

# the parts page, every example, and what exceeds it — the check this row's guards are derived from
node --input-type=module -e "import { buildUiNext, serve } from './packages/kit/probes/serve.mjs'; const { partsUrl } = await serve(await buildUiNext()); console.log(partsUrl);"
#   then for each [data-example]: box = example.querySelector('[data-ov-width]'),
#   want |box.width − scale[role]| <= 1 unless the stage clamps it (max-width: 100%),
#   box.right >= widest child inside the box, box.right <= documentElement.clientWidth
# (`serve.mjs` exports `serve` and `buildUiNext` and starts nothing on its own: the printed address is the parts page)
open 'http://127.0.0.1:<port>/?screen=parts&part=SecretInput'
```

## Log

- 2026-12-19 — Worktree `~/Repos/omniviewdev/worktrees/ui-next-field-align`, branch off `origin/main`.
- 2026-12-19 — Measured every settings page and the parts page in the built channel (WebKit 1280x800): the secret box overshoots the page column by its buttons (312 px where the column is 280), and a folded block's rows end 8 px short of it. `SearchField`, `NumberInput`, `Select`, `Combobox`, `ListControl` and `TextArea` already size the box and flex what is inside it; `SecretInput` was the only part that measured its field by the scale, and its multiline variant disagreed with its single-line one.
- 2026-12-19 — Width scale into `manifest.ts` and `render.ts`, regenerated; `SecretInput`'s single-line box rewritten to be the box; host rule so a disclosure body that holds rows keeps no trailing inset; stylelint rejects a bare width of the scale in both trees; `fieldBox.test.ts` pins which node takes the width.
- 2026-12-19 — CI caught a step the kit's own `verify` does not cover: the documentation site refuses a token it does not know (`packages/kit-docs/scripts/foundations.ts`) and pins the totals (`scripts/{foundations,pages}.test.ts`), so the scale needed registering there and the counts repinning to 185 tokens in 30 groups. `pnpm --filter @omniviewdev/kit-docs build` green: generate, its own tests, `tsc`, vite, routes, thumbnails, storybook.
- 2026-12-19 — #1391 open against `main`; CI green on the tip (`Changed paths`, `Repo guard`, `UI build, lint and contracts`, `UI component tests`, `UI checks`, `C02 error transport`, `Go checks`/`Go lint` skipped for no Go, `Kit documentation` → `publish`). CodeRabbit's two findings answered and fixed; no further comments.
- 2026-12-19 — Review (CodeRabbit, #1391): the documented parts-page command named `serve.mjs` as a server, which it is not — it exports `serve`/`buildUiNext`; the recipe above is the one that prints a working address. The second finding, that a `short` saved secret leaves 12 px of field, is right about the arithmetic: the row answers it by taking `short` out of `SecretInputWidth` rather than by widening a box or moving buttons under the field, neither of which keeps the invariants (one declared width, a state that changes no size).
- 2026-12-19 — Verification as above: kit verify 7325 tests, root suite 17949 tests, tsc clean, eslint clean, parts scan identical to before the change (22 known scan faults, no new), settings page probe 2544 checks 0 failures, its negative control trips only the new assertion, form probe 394 failures identical to `main`. Both guards planted and restored: the disclosure inset, and a token width on the field inside `SecretInput`.
