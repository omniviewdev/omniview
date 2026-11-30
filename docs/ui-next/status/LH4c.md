# LH4c: `inspector.show` on a custom page

Goal: a custom page shows a quick view of one thing in the window's right region. The page gives the host DATA (`InspectRecordV1`); the host admits it, draws it on the kit's `InspectorPanel` through the shell's `ShellRegistration.inspector` (LH4a the part, LH4b the region), replaces it in place, and drops it when the page, its connection or its tab changes. It is the third and last host slice of the quick view; the plugin's consumer is LK15. No plugin word in `ui-next/` or the kit, no sub-agents.

- Worktree: `~/Repos/omniviewdev/worktrees/lh4c-inspect-record`
- Branch: `landing/lh4c-inspect-record`, cut from `origin/main` `661beb5e2` (the LH4b merge). `origin/main` had not moved at the last fetch, so there was no rebase. Not pushed.
- Plan: `~/Notes/omniview/landing-held-plan.md`, sections 3 (LH4) and 4.4 (LH4c).
- Commits: `fcfea9fb34` the red step (the contract member, the lobby's controls, the seam step and its nine controls, the host tests); `989108927d` the product and the unit tests; `1c10cca35` the menu test, the panel test and the literal bounds; `98bd10a4ba` the admission refactor and the empty-key case; `3f2e696338` the README rule and the narrow-window test; the last commit holds this file.

## API as built

```ts
// ui-next/plugins/contract/v1.ts (paragraph at the head of the file; README rule 20)
CustomPageContextV1.inspector?: { show(record: InspectRecordV1 | null): void }

type InspectRecordV1 = {
  title: string;
  icon?: IconName;                                   // an unknown name draws the host's glyph ('box'), as a tab's does
  meta?: string;
  status?: PageHeaderState;                          // { label, role } of the page header, `queued` for `progress`
  rows?: { label: string; value: string | string[]; mono?: boolean; copy?: boolean }[];
  notice?: { tone?: NoticeTone; title?: string; message: string };
  primary?: { label: string; onSelect: () => void; disabled?: string /* the reason */; busy?: boolean };
  menu?: { id: string; key: string };                // the page's own useMenu id, and the key of the thing
  onClose?: () => void;
};
```

Files: `host/inspectRecord.ts` (admission), `host/inspectors.ts` (the store, one record for a tab), `host/QuickView.tsx` (the kit panel for a held record), `host/PluginHost.tsx` (the member in `CustomContribution`, the window's read of the tab on screen, `registrationOf`). Product: 357 insertions in five files, of which about 120 lines are comments and the paragraphs of the contract; about 260 are code.

### Bounds (stated in the contract, pinned as numbers in `inspectRecord.test.ts`)

Every text goes through the host's text gate (`line`: one line, escapes, control and format characters out) and is at most **120** characters (title, meta line, notice title), **40** (status label, row label, primary label), **512** (text value, notice message, the reason a primary is disabled) or **64** (an item of a list value, a menu id); at most **24 rows**, **16 items** in a list value, a menu key of at most **256**. A text over its bound is REFUSED, never cut (a Copy control that copied a cut text would copy the wrong thing; `openPage`'s parameters and `about` are refused the same way). A title, a label, a notice message and a reason must not be nothing once cleaned; a row's value, the meta line and an item of a list may be (a missing value draws the dash, an empty item is dropped). The id and key of the menu are identities: bounded and given back as they came, not cleaned. `copy` on a list or an empty value is ignored (the kit draws no Copy there).

A bad record is refused whole with one console line, `[plugins] <plugin> page <page>: inspector.show was refused: <why>` (the why names the member: `the title is empty`, `there are more than 24 rows`, `the label of row 2 is longer than 40 characters`), and nothing is drawn.

### The menu: decided

`menu: { id, key }` is the page's own `useMenu` id and the key of the thing, which is what the kit panel already takes (LH4a). The alternative the plan allowed, `{ outlet, scopeKey, own, about? }` with the host building the menu, was not taken:

- The page already has the menu. Its resolver runs when the menu opens, so what it offers follows the page's state (Connect or Disconnect, a busy item) with no new `show` for each change; items captured at `show` would be stale.
- Contributed items come the way they come into any menu of the page: its resolver calls `context.extensions.menu(outlet, scopeKey, own, about)` INSIDE the opening (EX7b). The host registers no menu, builds no `MenuItem`, and holds no `onSelect` of the page's items; the choice is checked again when made, as ever.
- The `MenuHost` is one for the window, so a trigger in the region opens a menu a page registered. A page that left has released its `useMenu` with its effects, and its quick view is dropped with it.

A test through the real host and the kit's real menu (`PluginHost.pageMenus.test.tsx`) has the page's own item first, a separator, the contributors' items after it, and a chosen one told as a notice, from "More actions" of a quick view.

### Semantics

- **Registered** as `ShellRegistration.inspector` of the tab on screen, `label` the record's title (the landmark's name), `onClose` the host's close. The content is the kit `InspectorPanel`.
- **Replaced in place.** A new record is a new element of the same kind: the region is not drawn again (the same DOM node) and the focus does not move. A record that is not admitted drops the one on screen with it (decision: the region never says more than the page's last call; a stale record under a new selection would be a wrong fact, silently).
- **Dropped, with no call of `onClose`:** `show(null)`; the page hidden (another tab), drawn again, or in another connection; the tab closed. The record is held for the PAGE INSTANCE (`owner`, a symbol made with it) and its cleanup drops it, the same release that makes `setParams` and `openPage` refuse a page that left (`standing()`). A change of the page's parameters alone keeps it, as it keeps the Body.
- **Closed by the person** (Close, Escape inside the region, a window under 1,024 px, which cannot draw it: LH4b asks the owner): the store drops it FIRST and then calls the page's `onClose`.
- **Held callbacks.** `show` does nothing from a page that left or is hidden; the primary's `onSelect` calls the page only while its quick view is the one on screen (`live()`); a quick view that was replaced or dropped has a `close` that does nothing.
- **Copy** goes through the host's one clipboard function (`copyToClipboard`) and says `Copied to the clipboard.` or `Couldn't copy. The clipboard isn't available here.` in the window's polite live region. The Copy control is named `Copy <row label>`.
- **A29 confirmed.** The page context is made in one place, `CustomContribution` (`PluginHost.tsx`, the one `useMemo<CustomPageContextV1>`); `grep CustomPageContextV1 ui-next` finds it only in the contract, that component, the menu helper's return type, the fixtures and tests. A contributor is given a view's `{ input, related? }` (pinned by `ExtensionView.test.tsx`), a card and an information item their input and a signal, and a command `{ signal, openPage, copyText }` (pinned by `extensionCommand.test.ts`). No contributor can reach `inspector`.
- **Not built, as asked:** a list row's quick view, a point for peers to add a section, a saved open state.

## The exit test as a person sees it

On the fixture's lobby (the owner's custom page read in no connection), server mode, 1440 x 900, WebKit and Chromium (`/tmp/lh4c/shots/extensions-quick-view-{chromium,webkit}.png` and `-replaced-`):

- With the keyboard on **Inspect**, Enter opens **Widget alpha** at the right of the page: the region beside it (not over it), 360 px wide; its header has the glyph, the title, `Ready · Lobby fixture` and Close; the rows are Kind `Widget`, ID `widget-alpha` in the code face with a **Copy ID** control, and Tags as the chips `alpha` and `lobby`; the footer has **Open widget** and **More actions**. The focus is in the region.
- **Open widget** runs the page's own callback (the lobby says `Opened alpha`). **More actions** lists the lobby's own `Archive widget`, a separator and the contributor's `Describe`, and Escape closes the menu alone.
- **Inspect another** replaces the record in place: the same region, now **Widget beta** with a warning notice, and the focus stays on the control that was pressed.
- Escape inside the region closes it, the lobby says `Closed` (the page's `onClose`), and the focus is back on **Inspect**.
- **Open page** takes the tab to another page and the quick view is gone; Back returns to a lobby with none.

## Verification

Order: red first. The contract member, the fixture's controls, the seam step with its nine controls and seven host tests were committed before any product code (`fcfea9fb34`).

- **Red.** On a host built from that commit (`OMNIVIEW_UI=next task build:server`, no product), `SEAM_PHASES=extensions` in Chromium passed every step before the new one and failed at the lobby's first Inspect: `waiting for getByRole('complementary', { name: 'Widget alpha' })`. The 7 new host tests and the extended held-call test failed with `Unable to find role="complementary"`; 30 of 38 in that file passed.
- **Unit and host tests.** `inspectRecord.test.ts` (the bounds at the stated numbers and one over, the text gate, every refusal named), `inspectors.test.ts` (one record a tab, replaced, dropped only by its page, closed in order, a stale close refused), `QuickView.test.tsx` (the primary held to the quick view on screen, Close, every part of the record reaches the panel with the reason and the busy state), `PluginHost.landing.test.tsx` (drawn beside the page and named by its title, replaced in place with the focus where it was, dropped by tab, page and connection and kept by a change of parameters, Close and Escape, a refused record, the held-call test extended with `show`, Copy through the clipboard function and its two sentences, the narrow window) and `PluginHost.pageMenus.test.tsx` (More actions with a contributed item).
- **Real engines** (server mode, Chromium and WebKit of Playwright): the step in phase `extensions` asserts, each in its own control (`SEAM_CONTROL=extensions`, both engines: all of them, nine new, detected, each with its own words): `inspect-shows` (landmark, heading, three rows, the four buttons by name), `inspect-beside` (at the right, 360 px, not over the page), `inspect-primary` (the page's callback ran), `inspect-menu` (`Archive widget`, a separator, `Describe`, and the quick view still there), `inspect-replaces` (the same element, new heading, rows and notice), `inspect-focus-stays`, `inspect-closes` (gone, `onClose` ran), `inspect-returns` (the focus on Inspect), `inspect-dropped` (another page drops it; Back does not bring it back). The faults are made by the controls, outside the assertion (an `aria-hidden` on the primary, a fixed position on the region, the attribute that marks the element taken away, the removed element put back, the focus moved, a decoy menu item), each undone from what it found.

### Mutants

Unit mutants, one at a time on the committed product, restored from memory by a scratch harness (the tree was clean after the run): **61 of 61 killed**. Admission: each of the seven bounds one more, a text bound off by one, the gate removed, an empty title or identity accepted, both count bounds off by one, empty list items kept, the copy label for every row, an unknown icon kept, any role or tone, `queued` lost, a primary with no function, the reason or the busy state or `mono` lost, a copy flag that is not one, an `onClose` that is not a function, rows that are not a list, a list for a record, the menu key cleaned, the notice title lost. Store: always live, `onClose` before the drop, a drop that ignores the owner, a show or a drop that tells nobody, a close with no live check, `onClose` never called. Panel: the primary not held, Close doing nothing, the two sentences swapped, the clipboard bypassed, and each of menu, status, icon, meta, notice, rows, reason, busy and title lost. Host: `show` not held to the page, no drop with the instance, a refusal that keeps the old record, the console line gone, the label not the title, the shell's close not the host's, no registration, no member in the context, a drop with the parameters, `show(null)` doing nothing, the record read for no tab. Two gaps showed before the run and were closed: the first admission test read the bounds from the module (a changed bound moved the test with it), so the numbers are literals now; and an empty menu key had no case.

## Gates (once, after the last edit of the code; machine load average in the log)

Load average 12.9 at the start (rule 27). `CI=true` is set in this shell, which makes the runtime package's `resourceErrorTransport.test.ts` want `C02_ERROR_CORPUS`, so the root tests ran under `env -u CI`.

| Gate | Result |
|---|---|
| `task packages` | exit 0 (16 s); the tracked shim and `dist/.gitkeep` restored |
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`) | exit 0: 0 errors, 8 warnings (the baseline, all in `ui/`; none in `ui-next/` or the kit, and no `Compilation Skipped` for the new files) |
| `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` | exit 0 (also with `--incremental false`; both projects list the new files) |
| `pnpm lint:ui-policy && pnpm lint:css` | exit 0 |
| `pnpm --filter @omniviewdev/kit run verify` | exit 0: 131 files, 3,178 tests (the plugin-vocabulary guard over `ui-next/` included; the kit did not change, so no report to refresh) |
| root `pnpm test`, `TMPDIR` a fresh directory (cold transform cache) | exit 0: 542 files passed, 1 skipped; 12,629 tests passed, 3 skipped |
| `node --test scripts/react-compiler.test.mjs` | 13 of 13 |
| `node scripts/ci/seam-shards.mjs check` | ok: 32 phases, 350 controls (341 and the nine new), 27 units |
| `node --test scripts/ci/*.test.mjs`, `check-tracked-outputs` | 283 of 283; ok |
| `OMNIVIEW_UI=next task build:server` after the last edit of the code (`3f2e696338`), then in Chromium AND WebKit: phase `extensions`; `SEAM_CONTROL=extensions`; each of the nine new controls with `SEAM_REMOVE` | build exit 0. Phase `extensions` passes in both engines (WebKit 22.4 s, Chromium 21.2 s; screenshots `/tmp/lh4c/final-shots/extensions-quick-view{,-replaced}-{chromium,webkit}.png`, the first round's in `/tmp/lh4c/shots/`). Every control of the phase (88 in each engine, 176 verdicts) detected with its own words, the nine new ones in both engines, exit 0. Each of the nine with its assertion removed prints `NOT DETECTED ... with its assertion removed, as it must be` in both engines (18 of 18). EXIT CODES of those removal runs: the first round ran three at a time on a machine at load 11 to 13, and 6 of 9 exited 1 on the INV1 watch (`activity.FrontendService.Attach` and `Heartbeat` answered 422 `activity session unavailable`, the events-socket reconnect that INV1 names, outside the allow-list for this phase) [INFERENCE: load, not the quick view: the same runs printed every verdict]; run alone, `inspect-shows` exited 0 in both engines with no 422. `inspect-menu` run alone in Chromium three times: twice exit 0, once an exit 1 from a 30 s wait of a LATER step, the EX8 command toast `getByRole('status', { name: /^Info: Purge cache/ })`, before the verdict was printed. That step passed in the four full runs I made on the product (the phase twice and every control twice, both engines each time); I did not trace why it times out now and then, and whether the baseline has the same flake was not measured. |

## Decisions and known differences

- **A refused record drops the quick view on screen.** `show` that is refused is the page's last call, and the region says no more than that.
- **An unknown icon draws `box`**, as a tab's glyph falls back to the host's; a non-text icon is refused.
- **`show` from a layout effect of the Body after the page was hidden and shown again is refused** (the host holds the instance only once its own layout effect has run, which is after the Body's): the contract says "a person's action or `useEffect`". At the first draw it works (the instance starts as held).
- **In a window under 1,024 px the page's `onClose` is called as soon as it shows** and nothing is drawn (LH4b's rule, said in the contract).
- **The record is not compared by content**: it holds the page's callbacks, so a record shown again is a new one and re-renders the panel; the store is not `Published`.

## Not verified

- The native window (WKWebView, Wails): the browser's two engines only.
- Copy on the real host: the unit test pins the clipboard function and the two sentences; no real engine pressed Copy (a clipboard needs a permission the check does not grant, and the Ports phase has its own).
- The tab switch drop in a real engine: the unit test draws it through React's `Activity`; the seam's drop is the page change.
- A real plugin's quick view (LK15): the fixture is the owner.
- Other themes, densities and right-to-left; the panel's translucent fill under the glass appearance (LH4b's note).
- Every probe and seam phase that this change does not touch.

## Dev tools

Committed: the lobby's Inspect and Inspect another and its `QUICK_ITEMS` menu in `ui-next/plugins/fixture/src/entry-extension-owner.tsx`; the seam step, `focusing` and the nine controls in `ui-next/plugins/e2e/seam.check.mjs`. Scratch, not committed (`/tmp/lh4c/`): `mutate.mjs` (the unit mutants), `gates.sh`, the logs and the screenshots.

## Log

- 2026-11-30: worktree made from `origin/main` `661beb5e2`; `pnpm install --frozen-lockfile` and `task packages` run.
- 2026-11-30: red step committed: the contract member, the lobby's controls, the seam step with its nine controls, seven host tests; the baseline host built and the phase failed at the first Inspect.
- 2026-11-30: the product (admission, store, panel, wiring) and its unit tests; the host tests and the phase `extensions` green in Chromium and WebKit; all 176 controls of the phase detected in both engines.
- 2026-11-30: the menu test, the panel test; the bounds pinned as literals; the admission read in one place; 61 of 61 unit mutants killed.
- 2026-11-30: README rule 20; the narrow-window test; the gates and the final host build.
- 2026-11-30: build:server after the last edit; the phase and every control in both engines; the nine removal runs (parallel round: the INV1 422 on a loaded host; serial re-runs above); this file.
