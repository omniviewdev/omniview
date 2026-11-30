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
  rows={[{ label, value: 'text' | ['a', 'b'], mono?, copyLabel? }]} // a list is chips; empty or absent is the dash named for the label
  onCopy={(value) => …}                                 // the caller copies: a text row with a copyLabel gets "Copy <copyLabel>"
  notice={{ tone?, title?, message }}                   // under the facts; not a live region
  primary={{ label, onSelect, icon?, disabledReason?, busy? }} // the FormAction of FormActions
  menu={{ id, key }}                                    // the owner's useMenu id and this thing's key; the trigger is "More actions"
/>
```

Decisions, each with its reason:

- **Fills its box, draws nothing around it, and says what the region must do.** The region that presents it names itself (the landmark; the part has none), takes the focus on an element of its own (`tabIndex={-1}`) when the panel opens, closes on Escape pressed from inside it, and gives the focus back to the opener. The part takes no key and handles no focus, as `SheetFrame` leaves them to the surface it is on (LH4b); a test pins that Escape on its controls neither closes it nor stops the event. The notice is not a live region (a record swapped in later is not announced; a test pins it). All of this is in the part's doc comment and the kit-docs guidance.
- **The body is a Tab stop only while its content overflows it, and then a `group` named by the title** (the shell region carries the landmark). A `ResizeObserver` on the body and on each of its children, made again with the record, and a read before the first paint (the same shape as `useMeasure`; without a `ResizeObserver` the read is the only one). The first version made every body with content a `region` and a stop; the real-engine axe run had found `scrollable-region-focusable` (serious) in 36 of 36 runs on the long example, and the review asked for the stop to exist only when there is something to scroll. Now: a short body has no stop (Tab goes Close, Copy, Open, More actions), the long example's body is one, and axe finds nothing in the same 36 runs. Its focus ring is the tab panel's (2 px, inside).
- **A Copy button on a text row**, the control and the naming of a `PageHeader` fact's: a ghost `IconButton` with the copy glyph, named "Copy <copyLabel>" ("Copy connection ID" in the mock). One `onCopy(value)` on the panel, because the host owns the clipboard (the kit reaches none); without it, or for a list or a missing value, there is no button. It is the row size (24 px) and takes back the row's padding with a negative margin (`--ov-row-pad`), so a row with a Copy button is as high as one without (measured: 24 px in both engines; a test pins the rule).
- **`menu.key` is required**, as in `ResourceCard.menu`. The trigger is a labelled secondary `Button`, "More actions" with the ellipsis, after the primary: the mock's footer is `[Open] [More actions]` (`inspectRecord`, `k8s-connections.js:683`), not an icon. The popup is named "Actions for <title>" as a page header names its overflow. The part registers no menu.
- **A list of short texts is a `ul role="list"` of static `Chip`s** (`list-style: none` takes the list away from VoiceOver without the role, as in `CardGrid` and `ListRows`), wrapping 8 px across and 4 px down; a chip carries `data-ov-clip`, so a cut text shows whole in a tip. `TagList` was not used: it draws key and value pairs in the code face and folds behind a button.
- **`status` still imports `PageHeaderState` from `PageHeader`** (review item 6, left on purpose): the type is public API under that name (`kit.api.md`), so moving its definition to `Status` either renames it (a report diff and a break for a plugin that names it) or leaves an alias (a second name for one shape). It is a type-only import, erased at build.
- **The footer lane is not shared with `FormActions`** (review item 8, left on purpose): `FormActions` has no slot for a menu trigger (its commands are `FormAction`s, with no menu attributes) and puts the primary last, while the mock's footer is `[Open] [More actions]`; sharing it would add code to `FormActions` or change the order, so it is not a net deletion.
- **`status` reuses `PageHeaderState` and `primary` reuses `FormAction`**, so the panel adds no second shape for a state or a command.
- **The parts page** lays its examples in cells of about 200 px, narrower than a panel. The examples stylesheet makes the figure of a panel span two cells (`[data-example^='InspectorPanel/']`); the page itself (`ui-next/parts`) is unchanged.
- **Named grid areas are not usable** under the kit's CSS Modules pattern (`lightningcss`: the pattern must end with `[local]`), so the header places its parts by grid line, counted from the end.

Not in the part, on purpose: resize, a splitter, a landmark, Escape, focus management, a width, layout persistence, an overlay mode (LH4b), `secondary` actions, any plugin word.

## Deviations from the mock (measured in both engines at 1440 x 900)

The mock's drawer (`H.inspect`, the mock served from its own directory) and the panel were measured on the same record. Equal: the header (56 px), the 20 px tile at (12, 10), the title at (40, 12), the meta line at (40, 32), Close (24 px, 12 px from the right edge), the body inset (12 px) and row gap (12 px), the footer (52 px) with its two buttons (79 x 28 and 125.72 x 28, 12 px apart), the island fill, and every font size, weight, line height and colour. Two differences, both of the kit's own parts:

- `KeyValue` rows are 24 px high with 4 px of padding (design 12 KV1); the mock's drawer `.kv` has 16 px rows and an 8 px gap. The pitch is the same and the first label sits 4 px lower.
- A chip is 8 px from the next; the mock separates inline chips with a space (3.7 px).

## Verification

- Failing test first: `cdc85836b9` is the red test (the part did not exist). 14 tests in `InspectorPanel.test.tsx`: header, Close, Escape left alone, the body stop (with a stubbed `ResizeObserver` and `scrollHeight`: short, tall, short again, a new record, unmount, and tall at the first paint), rows, Copy, notice, footer, a primary that cannot run, a primary that is busy, closed props (types), every example under axe-core, the stylesheet.
- **Mutants** (a scratch copy of the part, `/tmp/lh4a/mutate2.mjs`, on the final code): 59 of 59 killed, each by the test named for the behaviour. Header: h3, status and meta swapped, `queued` lost, an empty meta line. Close: does not ask, asks twice, renamed. Escape: closes, swallows, prevents. Body stop: no `tabIndex`, no name, always a group, always a stop, not read before the first paint, an inverted test, children or the body not watched, the observer not released, the observer kept for a new record. Rows: joined text, an empty list not a dash, the code face on a list or lost on text, no `li`, no `role="list"`, no `data-ov-clip`. Copy: no button, a button without `onCopy`, for a missing value, for a list, wrong name, wrong variant, the label handed over instead of the value. Notice: before the facts, outside the body, tone or title lost, a live region. Footer: trigger first, key lost, popup name lost, an empty footer, the click event leaking to `onSelect`, primary not filled, reason lost, `busy` lost, `aria-haspopup` lost. Closed props (`tsc` reports the unused `@ts-expect-error`): a `className`, an element as a value, an optional menu key. Stylesheet: no scroll, header or footer may shrink, no fill of the box, no `min-height: 0`, a rule outside the layer, no island fill, the Copy button without its margin. The first round (41 mutants, before the review) is in the log below.
- **Real surface** (the production build of `ui-next` served by the kit probes' static server, `/?screen=parts&part=InspectorPanel`; WebKit and Chromium at 1440 x 900 and 1280 x 800; Option+Tab for WebKit): Tab order Close, Copy identifier, Open, More actions, and Shift+Tab back; a short body has no `tabindex` and no role, the long example's body has `tabindex="0"`, `role="group"` and is named by its title; Escape on a control leaves the panel and the focus where they are; the trigger opens the owner's menu on the window's `MenuHost`, the popup is named "Actions for orders-api", Escape closes it and the trigger has the focus; the unavailable primary takes the focus and its reason is its description; the busy primary has `aria-busy` and shows the loader after a second; every row, the one with the Copy button too, is 24 px high; the long body overflows and scrolls with the header and the footer not moving a pixel, and scrolls from the keyboard (ArrowDown, End) when focused; a header with a title only is 41 px; the panel fills its region inside the 1 px edge; no page error. axe-core (colour contrast included) over the five examples in each of the nine themes at both viewports in both engines: no violation of any impact. The checks are scratch scripts (`/tmp/lh4a/keys.mjs`, `axe.mjs`), see Dev tools.
- Screenshots, both engines at 1440 x 900, the parts page filtered to the part: `/tmp/lh4a/final2/InspectorPanel-{webkit,chromium}-1440x900.png` (the first round, both viewports, is in `/tmp/lh4a/final/`).

## Dev tools

Scratch only, not committed (`/tmp/lh4a/`): `shot.mjs` (screenshots of one part per engine and viewport), `keys.mjs` (Tab order, Escape, the menu, scrolling, geometry, the body stop, the busy loader), `axe.mjs` (axe-core over the part in every theme), `mutate.mjs` and `mutate2.mjs` (the mutation harness, before and after the review), `mock-drawer.mjs` with `mock-server.cjs` (the mock's drawer measured) and `panel-geom.mjs` (the same numbers for the panel), `gates.sh` and `final.sh` (every gate once).

## Log

- 2026-11-30: worktree made, `pnpm install --frozen-lockfile` and `task packages` run (load average 31 at the start of the install, 80 at the first build; other agents share the machine).
- 2026-11-30: red test committed (`cdc85836b9`); the part, its stylesheet, examples and the generated entry committed (`6ae1ff1792`). First round of mutants: 41 of 41 killed.
- 2026-11-30: kit-docs refuses a public component with no guidance entry: `InspectorPanel` has one in `packages/kit-docs/content/overlays.ts`. The `Sheet` comment that promised "a separate inspector part" now names it (`536e004e58`).
- 2026-11-30: examples cut to four states and the meta text lost its wrapper (`163239fd27`) to stay near the size limit.
- 2026-11-30: review by the lead (`f9bc145ede`): the body is a stop and a `group` only while it overflows; a Copy button on a text row (`copyLabel`, one `onCopy`); `menu.key` required; `role="list"` on the chips; the busy primary and the chip tip tested, with a busy example; the region's duties and the missing live region written down. Items 6 and 8 left, with the reasons above.

## Gates

Once, on the code of the review (`f9bc145ede`; `origin/main` had not moved, so the rebase was a no-op), from `/tmp/lh4a/final.sh`; machine load average 17 at the start (rule 27), 21 before the kit probe. `CI=true` is set in this shell, which makes the runtime package's `resourceErrorTransport.test.ts` throw (it wants `C02_ERROR_CORPUS` in CI); that test file was run with `env -u CI`.

| Gate | Result |
|---|---|
| `pnpm --filter @omniviewdev/kit run refresh` (API report) and `verify` (generate:check, tsc, stylelint, tests, build, API report) | pass: 131 files, 3,178 tests; the report gained `onCopy`, `copyLabel` and the required `menu.key` |
| `tsc -p tsconfig.app.json` and `tsconfig.test.json` | pass |
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`) | pass: 0 errors, 8 warnings (the baseline, all in `ui/` and the runtime) |
| root `pnpm test`, `TMPDIR` a fresh directory (cold transform cache) | pass: 537 files, 12,571 tests, 3 skipped |
| runtime package tests and `api:check` | pass: 1,118 tests; API report unchanged (no runtime change) |
| `node --test scripts/react-compiler.test.mjs` | pass: 13 |
| `node scripts/ci/seam-shards.mjs check`, the CI script tests, `check-tracked-outputs` | pass: 32 phases, 335 controls, 293 tests |
| kit-docs `prepare:docs` | pass: 528 docs, 465 example bundles typechecked |
| kit probe, clean environment, `FONT_DELAY_MS=40`, WebKit and Chromium at 1440 x 900 and 1030 x 720 (its own viewports; it still runs axe over every example of the parts page) | pass: "no difference from the mock, no failure" |

On the final production build, in both engines at both viewports: the keyboard, scroll, geometry, body-stop and busy checks all held, and axe found no violation of any impact in nine themes.

Go, the server build and the seam were not run: no Go, shell, contract or seam file changed. An earlier full root `pnpm test` (before the size trim) failed once in `ui-next/shell/core/panel/fuzz.test.ts` at its 5 s bound under a load average of 18 to 44; that file passes alone in 2.6 s and every later full run passed.

## Not verified

- The native window (the part is drawn in the browser's engines only), the shell's right region and `inspector.show` (LH4b, LH4c: no shell or contract change here), the kit-docs Storybook build (the docs generator ran: guidance present, every example bundle typechecked).
- The other kit probes (table, fonts, tooltip, sheet, row-menu, page, detail, form, settings): no file they cover changed; only the kit probe, which runs axe over every example of the parts page, was run.
