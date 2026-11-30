# LH4a: kit `InspectorPanel`

Goal: the kit part the quick view of a plugin's page is drawn with: a right-hand panel with a header (title, icon, meta line, status, Close), a key-value body (rows of text or lists of short text), a notice, and footer actions (one primary, an optional menu trigger). Data-only props. It is the first of three host slices (LH4a the part, LH4b the shell's right region, LH4c `inspector.show` on a custom page); the shell and the contract are not touched here.

- Worktree: `~/Repos/omniviewdev/worktrees/lh4a-inspector-panel`
- Branch: `landing/lh4a-inspector-panel` (from `origin/main` `f20cab13c`)
- Plan: `~/Notes/omniview/landing-held-plan.md`, sections 3 (LH4) and 4.4 (LH4a). Mock: `core.js` `AWS.drawer('inspect')` and `overlayHeader`, `core.css` `.sheet` (1525 to 1620).

## The part

`packages/kit/src/components/InspectorPanel/` (`InspectorPanel.tsx`, `.module.css`, `.examples.tsx`, `.examples.module.css`, `.test.tsx`, `index.ts`). The public entry, the examples registry and `api/kit.api.md` were refreshed with `pnpm --filter @omniviewdev/kit run refresh`.

```tsx
<InspectorPanel
  title="orders-api"                                    // the h2
  onClose={…}                                           // Close asks; the part never closes itself and takes no Escape
  icon="server"                                         // 20 px tile before the title (decoration)
  meta="checkout · north-1"                             // muted line, after the status
  status={{ role: 'running', label: 'Running' }}        // the state of PageHeader: { label } and a role (`queued` for progress)
  rows={[{ label, value: 'text' | ['a', 'b'], mono? }]} // a list is chips; empty or absent is the dash named for the label
  notice={{ tone?, title?, message }}                   // under the facts
  primary={{ label, onSelect, icon?, disabledReason?, busy? }} // the FormAction of FormActions
  menu={{ id, key? }}                                   // the owner's useMenu id and this thing's key; the trigger is "More actions"
/>
```

Decisions, each with its reason:

- **Fills its box, draws nothing around it.** The region that presents it owns the width, the edge, the landmark and its name, Escape and the focus, as `SheetFrame` leaves them to the surface it is on (LH4b). The part has no `label` and no landmark of its own; a test pins that Escape on its controls neither closes it nor stops the event.
- **The menu trigger is a labelled secondary `Button`, "More actions" with the ellipsis, after the primary.** The mock's footer is `[Open] [More actions]` (`inspectRecord`, `k8s-connections.js:683`), not an icon. The popup is named "Actions for <title>" as a page header names its overflow. The part registers no menu: `menu` is what `ResourceCard.menu` is, the id `useMenu` returned and a key.
- **`status` reuses `PageHeaderState` and `primary` reuses `FormAction`**, so the panel adds no second shape for a state or a command.
- **The body is a Tab stop (a `region` named by the title) when it holds anything.** Found by the real-engine axe run, not by jsdom: the long-content example failed `scrollable-region-focusable` (serious) in 36 of 36 runs (WebKit and Chromium, both viewports, nine themes), because a scroller that holds no control cannot be scrolled from the keyboard. With the stop: no finding of any impact in the same 36 runs. Its focus ring is the tab panel's (2 px, inside).
- **A list of short texts is a `ul` of static `Chip`s** (the mock draws tags as `H.chip`), wrapping 8 px across and 4 px down; a chip clips with an ellipsis. `TagList` was not used: it draws key and value pairs in the code face and folds behind a button.
- **The parts page** lays its examples in cells of about 200 px, narrower than a panel. The examples stylesheet makes the figure of a panel span two cells (`[data-example^='InspectorPanel/']`); the page itself (`ui-next/parts`) is unchanged.
- **Named grid areas are not usable** under the kit's CSS Modules pattern (`lightningcss`: the pattern must end with `[local]`), so the header places its parts by grid line, counted from the end.

Not in the part, on purpose: resize, a splitter, a landmark, Escape, focus management, a width, layout persistence, an overlay mode (LH4b), `secondary` actions, any plugin word.

## Deviations from the mock (measured in both engines at 1440 x 900)

The mock's drawer (`H.inspect`, the mock served from its own directory) and the panel were measured on the same record. Equal: the header (56 px), the 20 px tile at (12, 10), the title at (40, 12), the meta line at (40, 32), Close (24 px, 12 px from the right edge), the body inset (12 px) and row gap (12 px), the footer (52 px) with its two buttons (79 x 28 and 125.72 x 28, 12 px apart), the island fill, and every font size, weight, line height and colour. Two differences, both of the kit's own parts:

- `KeyValue` rows are 24 px high with 4 px of padding (design 12 KV1); the mock's drawer `.kv` has 16 px rows and an 8 px gap. The pitch is the same and the first label sits 4 px lower.
- A chip is 8 px from the next; the mock separates inline chips with a space (3.7 px).

## Verification

- Failing test first: `cdc85836b9` is the red test (the part did not exist). 12 tests in `InspectorPanel.test.tsx`: header, Close, Escape left alone, the body as a Tab stop, rows, notice, footer, a primary that cannot run, closed props (types), every example under axe-core, the stylesheet.
- **Mutants** (a scratch copy of the part, `/tmp/lh4a/mutate.mjs`, on the final code): 41 of 41 killed, each by the test named for the behaviour. Header: h3, status and meta swapped, `queued` lost, an empty meta line. Close: does not ask, asks twice, renamed. Escape: closes, swallows, prevents. Body: no Tab stop, no name, an empty body, a notice-only body or `rows=[]` miscounted. Rows: a list joined into text, an empty list not a dash, the code face on a list or lost on text, no `li`. Notice: before the facts, outside the body, tone or title lost. Footer: trigger first, key lost, popup name lost, an empty footer, the click event leaking to `onSelect`, primary not filled, reason lost, `aria-haspopup` lost. Closed props: a `className`, an element as a value (`tsc` reports the unused `@ts-expect-error`). Stylesheet: no scroll, header or footer may shrink, no fill of the box, no `min-height: 0`, a rule outside the layer, no island fill. One more on the real part for the examples under axe: `li` replaced by `div` fails `renders every example` with `list: ul`; reverted.
- **Real surface** (the production build of `ui-next` served by the kit probes' static server, `/?screen=parts&part=InspectorPanel`; WebKit and Chromium at 1440 x 900 and 1280 x 800; Option+Tab for WebKit): Tab order Close, body, Open, More actions, and Shift+Tab back; Escape on a control leaves the panel and the focus where they are; the trigger opens the owner's menu on the window's `MenuHost` (Open in new tab, Copy name, Remove), the popup is named "Actions for orders-api", Escape closes it and the trigger has the focus; the unavailable primary takes the focus and its reason is its description; the long body overflows and scrolls with the header and the footer not moving a pixel, and scrolls from the keyboard (ArrowDown, End) when focused; a header with a title only is 41 px; the panel fills its region inside the 1 px edge; no page error. axe-core (colour contrast included) over the four examples in each of the nine themes at both viewports in both engines: no violation of any impact. The checks are scratch scripts (`/tmp/lh4a/keys.mjs`, `axe.mjs`), see Dev tools.
- Screenshots, both engines at both viewports, the parts page filtered to the part: `/tmp/lh4a/final/InspectorPanel-{webkit,chromium}-{1440x900,1280x800}.png`; a light-theme one and a 2x one of the long-content panel are beside them.

## Dev tools

Scratch only, not committed (`/tmp/lh4a/`): `shot.mjs` (screenshots of one part per engine and viewport), `keys.mjs` (Tab order, Escape, the menu, scrolling, geometry), `axe.mjs` (axe-core over the part in every theme), `mutate.mjs` (the mutation harness), `mock-drawer.mjs` with `mock-server.cjs` (the mock's drawer measured) and `panel-geom.mjs` (the same numbers for the panel), `gates.sh` (every gate once).

## Log

- 2026-11-30: worktree made, `pnpm install --frozen-lockfile` and `task packages` run (load average 31 at the start of the install, 80 at the first build; other agents share the machine).
- 2026-11-30: red test committed (`cdc85836b9`); the part, its stylesheet, examples and the generated entry committed (`6ae1ff1792`).
- 2026-11-30: kit-docs refuses a public component with no guidance entry: `InspectorPanel` has one in `packages/kit-docs/content/overlays.ts`. The `Sheet` comment that promised "a separate inspector part" now names it (`536e004e58`).
- 2026-11-30: examples cut to four states and the meta text lost its wrapper (`163239fd27`) to stay near the size limit; mutants and the real-engine checks re-run on that code.

## Gates

Once, on the final code (`163239fd27`), from `/tmp/lh4a/gates.sh`; machine load average 23 at the start (rule 27), 30 before the kit probe. `CI=true` is set in this shell, which makes the runtime package's `resourceErrorTransport.test.ts` throw (it wants `C02_ERROR_CORPUS` in CI); that test file was run with `env -u CI`.

| Gate | Result |
|---|---|
| `pnpm --filter @omniviewdev/kit run verify` (generate:check, tsc, stylelint, tests, build, API report) | pass: 131 files, 3,176 tests |
| `tsc -p tsconfig.app.json` and `tsconfig.test.json` | pass |
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`) | pass: 0 errors, 8 warnings (the baseline, all in `ui/` and the runtime) |
| root `pnpm test`, `TMPDIR` a fresh directory (cold transform cache) | pass: 537 files, 12,571 tests, 3 skipped. A first run on the code before the size trim failed once, `ui-next/shell/core/panel/fuzz.test.ts` "with 500 sessions" at its 5 s bound under a load average of 18 to 44; the file passes alone in 2.6 s and the next two full runs passed |
| runtime package tests and `api:check` | pass: 1,118 tests; API report unchanged (no runtime change) |
| `node --test scripts/react-compiler.test.mjs` | pass: 13 |
| `node scripts/ci/seam-shards.mjs check`, the CI script tests, `check-tracked-outputs` | pass: 32 phases, 335 controls, 293 tests |
| kit-docs `prepare:docs` | pass: 527 docs, 464 example bundles typechecked |
| kit probe, clean environment, `FONT_DELAY_MS=40`, WebKit and Chromium at 1440 x 900 and 1030 x 720 (its own viewports; it still runs axe over every example of the parts page) | pass: "no difference from the mock, no failure" |

Go, the server build and the seam were not run: no Go, shell, contract or seam file changed.

## Not verified

- The native window (the part is drawn in the browser's engines only), the shell's right region and `inspector.show` (LH4b, LH4c: no shell or contract change here), the kit-docs Storybook build (the docs generator ran: guidance present, every example bundle typechecked).
- The other kit probes (table, fonts, tooltip, sheet, row-menu, page, detail, form, settings): no file they cover changed; only the kit probe, which runs axe over every example of the parts page, was run.
