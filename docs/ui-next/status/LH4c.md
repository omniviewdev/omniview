# LH4c: `inspector.show` on a custom page

Goal: a custom page shows a quick view of one thing in the window's right region. The page gives the host DATA (`InspectRecordV1`); the host admits it, draws it on the kit's `InspectorPanel` through the shell's `ShellRegistration.inspector` (LH4a the part, LH4b the region), replaces it in place, and drops it when the page, its connection or its tab changes. It is the third and last host slice of the quick view; the plugin's consumer is LK15. No plugin word in `ui-next/` or the kit, no sub-agents.

- Worktree: `~/Repos/omniviewdev/worktrees/lh4c-inspect-record`
- Branch: `landing/lh4c-inspect-record`, cut from `origin/main` `661beb5e2` (the LH4b merge). `origin/main` had not moved at the last fetch (after the review follow-up), so there was no rebase. Pushed to `origin/landing/lh4c-inspect-record`.
- Plan: `~/Notes/omniview/landing-held-plan.md`, sections 3 (LH4) and 4.4 (LH4c).
- Commits: `fcfea9fb34` the red step (the contract member, the lobby's controls, the seam step and its nine controls, the host tests); `989108927d` the product and the unit tests; `1c10cca35` the menu test, the panel test and the literal bounds; `98bd10a4ba` the admission refactor and the empty-key case; `3f2e696338` the README rule and the narrow-window test; `621ddf99c6` the first version of this file. The review follow-up (its own section below): `bd26b8c3f6` the red tests, `936f6816a1` the product; the last commit holds the results in this file.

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

Files: `host/inspectRecord.ts` (admission and containment), `host/inspectors.ts` (the store, one record for a tab), `host/QuickView.tsx` (the kit panel for a held record), `host/PluginHost.tsx` (the member in `CustomContribution`, the window's read of the tab on screen, `registrationOf`). Product after the review follow-up: 348 insertions and 9 deletions in six files (`contract/v1.ts` +43, `PluginHost.tsx` +56, `inspectRecord.ts` 156, `inspectors.ts` 60, `QuickView.tsx` 32, README +1); the three new files hold 114 + 43 + 26 = 183 lines of code besides comments and blank lines (before the review: 358 insertions and 115 + 43 + 37 = 195). The lead asked for a trim of about 35 lines: the cut, the containment and the unreadable-record items add about 25, so the net is 10 fewer insertions and 12 fewer code lines.

### Bounds (stated in `InspectRecordV1`, pinned as numbers in `inspectRecord.test.ts`)

Every text goes through the host's text gate (`line`: one line, escapes, control and format characters out). **Text that is only read is CUT at its bound with the gate's ellipsis and the record is kept** (the lead's decision at review: a long name must not cost the view): the title, the meta line and a notice's title at **120** characters; a label (the status's, a row's, the primary's) at **40**; a notice's message, the primary's disabled reason and a row's value without `copy` at **512**; an item of a list value at **64**. **What a cut would make a wrong fact is REFUSED over its bound, with the whole record:** a `copy` row's value (a Copy control that copied a cut text would copy the wrong thing; 512), the menu's id (64) and key (256), which are identities and are neither cleaned nor cut, more than **24 rows** and more than **16 items** in a list value. A title, a label, a notice message and a reason must not be nothing once cleaned; a row's value, the meta line and an item of a list may be (a missing value draws the dash, an empty item is dropped). `copy` on a list or an empty value is ignored (the kit draws no Copy there).

A bad record is refused whole with one console line, `[plugins] <plugin> page <page>: inspector.show was refused: <why>` (the why names the member: `the title is empty`, `there are more than 24 rows`, `the value of row 2 is longer than 512 characters`), and nothing is drawn. A record the host cannot read at all (a getter or a Proxy that throws) is refused the same way, `the record could not be read`, and a hole in `rows` or in a list value is refused as an item that is not an object or not text.

### The menu: decided

`menu: { id, key }` is the page's own `useMenu` id and the key of the thing, which is what the kit panel already takes (LH4a). The alternative the plan allowed, `{ outlet, scopeKey, own, about? }` with the host building the menu, was not taken:

- The page already has the menu. Its resolver runs when the menu opens, so what it offers follows the page's state (Connect or Disconnect, a busy item) with no new `show` for each change; items captured at `show` would be stale.
- Contributed items come the way they come into any menu of the page: its resolver calls `context.extensions.menu(outlet, scopeKey, own, about)` INSIDE the opening (EX7b). The host registers no menu, builds no `MenuItem`, and holds no `onSelect` of the page's items; the choice is checked again when made, as ever.
- The `MenuHost` is one for the window, so a trigger in the region opens a menu a page registered. A page that left has released its `useMenu` with its effects, and its quick view is dropped with it.

A test through the real host and the kit's real menu (`PluginHost.pageMenus.test.tsx`) has the page's own item first, a separator, the contributors' items after it, and a chosen one told as a notice, from "More actions" of a quick view. The page passes `about`, the thing's name, as the fourth argument of `context.extensions.menu` in its resolver (the contract says so; the fixture's lobby and that test do it), so the notice reads `Always item · alpha`, naming the thing and not the page.

### Semantics

- **Registered** as `ShellRegistration.inspector` of the tab on screen, `label` the record's title (the landmark's name), `onClose` the host's close. The content is the kit `InspectorPanel`.
- **Replaced in place.** A new record is a new element of the same kind: the region is not drawn again (the same DOM node) and the focus does not move. A record that is not admitted drops the one on screen with it (decision: the region never says more than the page's last call; a stale record under a new selection would be a wrong fact, silently).
- **Dropped, with no call of `onClose`:** `show(null)`; the page hidden (another tab), drawn again, or in another connection; the tab closed. The record is held for the PAGE INSTANCE (`owner`, a symbol made with it) and its cleanup drops it, the same release that makes `setParams` and `openPage` refuse a page that left (`standing()`). A change of the page's parameters alone keeps it, as it keeps the Body.
- **Closed by the person** (Close, Escape inside the region, a window under 1,024 px, which cannot draw it: LH4b asks the owner): the store drops it FIRST and then calls the page's `onClose`.
- **Held callbacks, contained.** `show` does nothing from a page that left or is hidden; the primary's `onSelect` calls the page only while its quick view is the one on screen (`live()`); a quick view that was replaced or dropped has a `close` that does nothing. The page's two functions are wrapped at admission (`contained` in `inspectRecord.ts`): one that throws is said in the console, `[plugins] <plugin> page <page>: onClose threw` (or `primary.onSelect threw`), with the error, and harms nothing. It matters most for `onClose`, which the shell's narrow-window effect (`useInspectorRoom`) calls inside a `useEffect`: a throw there would unmount the whole React root. The copy control has no page function in it (the host's `copyToClipboard` never rejects).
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

## Gates, first round (before the review follow-up; the follow-up's are in its section)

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

## Review follow-up (the lead's verdict, six items; 2026-11-30)

Red first: `bd26b8c3f6` committed the new and changed tests, 20 of them failing on the earlier product for the right reason (no containment on the Escape and narrow-window paths, no cut, no `the record could not be read`, `map` over holes, the admitted record not yet `{ panel, onClose }`); `936f6816a1` is the product. `origin/main` had not moved (`661beb5e2`), so there was no rebase.

1. **A throwing `onClose` no longer takes the root down.** The page's two functions are wrapped at admission (`contained`, `inspectRecord.ts`), so `close()` of the store drops FIRST and then calls a function that cannot throw; the narrow-window effect (`useInspectorRoom`, inside a `useEffect`), the Escape listener and the Close handler all reach the same wrapper. A throw is said once, `[plugins] <plugin> page <page>: onClose threw` (or `primary.onSelect threw`), with the error. Two host tests (Close and Escape; the narrow window) leave the shell standing and compare the console calls whole; removing the wrapper fails both (mutants R34, R35). The copy callback has no page function in it and `copyToClipboard` never rejects, so it has no containment of its own.
2. **The page's pattern is documented once and tested.** The head paragraph of `contract/v1.ts` keeps "a drop by page, connection or tab change, `show(null)` or a refused record does NOT call `onClose`", says that `onClose` means the person closed it, and tells a page to mirror its own open state in a `useEffect` that calls `show(record)` whenever it is on screen with something open; the member's doc shows the effect and README rule 20 says it in the plugin's words. A host test with a page written that way (`Mirror`, `PluginHost.landing.test.tsx`) goes to another tab and back: the view returns with no call of `onClose`, and the person's Close ends it for good.
3. **Display text is cut, not refused.** Title, meta line, notice title and message, every label, the disabled reason, a list item and a row value without `copy` are cut at their bound with the text gate's ellipsis and the record is kept. A `copy` row's value (512), the menu's id (64) and key (256) and the counts (24 rows, 16 items) still refuse it. The contract paragraph, `InspectRecordV1`, README and tests say so: ten cut cases and three refusals pin the numbers.
4. **A record that cannot be read is refused, and a hole is not admitted.** `askedRecord` catches everything: a `Refused` gives its sentence, anything else `the record could not be read` (a getter or a Proxy that throws). `Array.from(rows, rowOf)` and `Array.from(value, …)` visit holes as `undefined`, so a sparse list is refused as `row 1 is not an object` or `an item of row 1 is not text`.
5. **The contract states the menu id bound (64) and tells the page to pass `about`.** The head paragraph's pointer, `InspectRecordV1` and README say it; the fixture's lobby keys the menu by the widget and passes `Widget <name>`; the `pageMenus` test has the notice titled `Always item · alpha`.
6. **Trim and the missing tests.** `AdmittedRecord` is `{ panel: Pick<InspectorPanelProps, …>, onClose }` and the panel is spread into the kit part; `member()` is gone; `LIMITS` and `RecordAsked` are not exported; the lifecycle is written once (the head paragraph) and the member's doc, the `InspectRecordV1` doc, README rule 20 and `CustomContribution`'s comment point at it; the QuickView Close test is dropped (the host tests press Close). New: a quick view for each of two tabs (each page gets its own back, closing one leaves the other) and a plugin reload while one is shown (the view is gone, and the callback the page of before left behind shows nothing in the page that is drawn again).

Mutants (one at a time, a scratch harness, the tree clean after the run): **67 of 67 killed.** Admission, 40: each of the seven bounds one more, the whole-bound test off by one, the gate removed, display text refused (whole by default), a copied value cut, a value that is not copied refused, a list item refused, a hole stepped over in the rows and in a list value, an unreadable record rethrown, an empty title or identity accepted, both count bounds off by one, empty items kept, the copy label for every row, an unknown icon, any role or tone, `queued`, the reason, `busy` and `mono` lost, a primary with no function or an `onClose` that is not one accepted, the menu key cleaned, the notice title lost, the status label and menu id bounds, and the containment: `onClose` and the primary not contained, the wrong name, said without the error, not said. Store, 8: always live, `onClose` before the drop, a drop that ignores the owner, a show or a drop that tells nobody, a close with no live check, `onClose` never called, one slot for every tab. Panel, 6: the primary not held, Close doing nothing, the two sentences swapped, the clipboard bypassed, the record not given to the panel, the reason and busy lost. Host, 13: `show` not held to the page, no drop with the instance, a refusal that keeps the old record, the refusal line gone, the label not the title, the shell's close not the host's, no registration, no member in the context, a drop with the parameters, `show(null)` doing nothing, the record read for no tab, a contained throw not said or said without the error.

Gates, once, after the last edit of the product (`936f6816a1`; the commits after it hold a seam screenshot hook and this file; load average 13 to 27 during the runs, 8 to 10 at the rerun):

| Gate | Result |
|---|---|
| `task packages` | exit 0 (16 s); the tracked shim and `dist/.gitkeep` restored |
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`) | exit 0 (65 s): 0 errors, the 8 baseline warnings (all in `ui/` and the runtime); the seam file linted clean after the screenshot hook |
| `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` | exit 0, exit 0 |
| `pnpm lint:ui-policy && pnpm lint:css` | exit 0 |
| `pnpm --filter @omniviewdev/kit run verify` | exit 0: 131 files, 3,178 tests (the plugin-vocabulary guard over `ui-next/` included) |
| `vitest run ui-next/plugins ui-next/shell` (`env -u CI`, a fresh `TMPDIR`) | exit 0: 378 files, 10,575 tests |
| `node --test scripts/react-compiler.test.mjs` | 13 of 13 |
| `node scripts/ci/seam-shards.mjs check`, `node --test scripts/ci/*.test.mjs` | ok (32 phases, 350 controls, 27 units); 283 of 283 |
| `OMNIVIEW_UI=next task build:server` after the last edit of the product, then in Chromium AND WebKit, one run at a time: phase `extensions`, and each of the nine `inspect-*` controls | build exit 0. The phase passes in both engines. Eight controls exit 0 and are detected in both engines. `inspect-focus-stays` exited 1 in the first run: WebKit detected it, and the Chromium run died 30 s into a LATER step, the EX8 command toast `getByRole('status', { name: /^Info: Purge cache/ })` (load average 27 at the start); run again alone at load 8 to 10 it exited 0 and was detected in both engines. The same wait timed out once for `inspect-menu` in the first round; it is a step this change does not touch, and the lead's 25 serial runs passed it. |

Showcase shots (the owner's standing instruction; the real host, server mode, the fixture lobby, 1440 x 900, Chromium and WebKit, taken by the seam step when `SEAM_SHOTS` is set; the originals are in `/tmp/lh4c/final2-shots/`): `~/Notes/omniview/landing-shots/2026-11-30_LH4c_lobby-quick-view-open-{chromium,webkit}.png`, `..._quick-view-replaced-in-place-{chromium,webkit}.png`, `..._quick-view-more-actions-with-contributed-item-{chromium,webkit}.png`, `..._quick-view-closed-focus-back-on-inspect-{chromium,webkit}.png`.

## CodeRabbit follow-up (PR #879, one comment; 2026-11-30)

The finding: a record replaced in place whose old primary command had the focus, and whose new record has none (`{ title: 'Replacement' }`), drops the focus to the document while the region stays, and the person loses their place. Fixed where the region lives, the shell's `Inspector` (`useKeptFocus.ts`), and not in `PluginHost`: the region's own element takes the focus, as it does when the region opens.

- **How.** The control that has the focus inside the region is followed (`focusin`); a `MutationObserver` on the region says when it has left the document; if the focus is then on the document, the region's element takes it. A focus that was outside the region (the usual replacement, made from the page) is left alone, also when it moved in the same turn as the replacement (a commit that is not put off: `flushSync` in the test); so is one the person had already left (a `focusout` makes the region forget a control that is still on the page and no longer has the focus: a click on the blank page). No two engines tell a removal alike (one fires a blur before it, another none), so the removal is read from the document and not from an event. The shell README, the registration's doc and the region's comment say it.
- **Tests, both cases.** Shell (`Inspector.test.tsx`): the focus goes to the region when the control that had it is removed; a focus outside the region is left, also when it moved in the same turn; a focus already left on the document is left; the control that has the focus after it moved between two controls is the one followed; and the control is still followed across a replacement that keeps it. Host (`PluginHost.landing.test.tsx`): a record whose primary command replaces it with a record that has none, through the real shell: the region has the focus. Red first (`a2cde58fb9`: the two tests that must fail did; the "leave it" tests passed already), then the fix (`bb2cc8282a`).
- **Real engines.** The shell probe's inspector section has a new check, `inspector.kept`, on the fixture: the focus is on the primary `Open`, a record with no primary replaces the record, and the focus must be on the region. It passes in WebKit and Chromium at 1440 x 900 and 1280 x 800; with the hook removed it fails in all four runs (`the focus was on "button" ... it is on "body"`, and four steps that rest on the focus after it).
- **Mutants of the hook, 10 of 10 killed:** no observer, no move, the control never followed, the region taken for the control, a focus that was left not forgotten, the focus stolen after it moved, a control forgotten when another has the focus, any mutation taking the focus (it survived the first test, which changed a text and so fired no child-list mutation; the test adds a node now), the body given the focus, the hook not used.
- **Gates** (load average 6 to 10): root `pnpm lint` exit 0 (0 errors, the 8 baseline warnings); both `tsc` projects exit 0; kit `verify` exit 0 (131 files, 3,178 tests); `vitest run ui-next/plugins ui-next/shell` exit 0 (378 files, 10,581 tests); the shell probe's inspector section (`ONLY=inspector`, clean environment, `FONT_DELAY_MS=40`) in both engines: `shell probe: no failures`; the section's two negative controls (`inspector-overlay`, `inspector-unfocused`) still detected in both engines by their own assertions alone (exit 0). The seam and the server were not run again: no Go, contract or seam file changed.

## Decisions and known differences

- **A refused record drops the quick view on screen.** `show` that is refused is the page's last call, and the region says no more than that.
- **An unknown icon draws `box`**, as a tab's glyph falls back to the host's; a non-text icon is refused.
- **`show` from a layout effect of the Body after the page was hidden and shown again is refused** (the host holds the instance only once its own layout effect has run, which is after the Body's): the contract says "a person's action or `useEffect`". At the first draw it works (the instance starts as held).
- **In a window under 1,024 px the page's `onClose` is called as soon as it shows** and nothing is drawn (LH4b's rule, said in the contract).
- **The record is not compared by content**: it holds the page's callbacks, so a record shown again is a new one and re-renders the panel; the store is not `Published`.
- **A page that wants its view back mirrors its state in a `useEffect`.** The host drops a quick view with the page (a hidden page releases its effects) and never calls `onClose` for it; the effect gives it back when the page is on screen again, and the next call fixes a refused record. The contract says it once; the `Mirror` page of the host tests is the example.

## Not verified

- The native window (WKWebView, Wails): the browser's two engines only.
- Copy on the real host: the unit test pins the clipboard function and the two sentences; no real engine pressed Copy (a clipboard needs a permission the check does not grant, and the Ports phase has its own).
- The tab switch drop in a real engine: the unit test draws it through React's `Activity`; the seam's drop is the page change.
- A real plugin's quick view (LK15): the fixture is the owner.
- Other themes, densities and right-to-left; the panel's translucent fill under the glass appearance (LH4b's note).
- Every probe and seam phase that this change does not touch.

## Dev tools

Committed: the lobby's Inspect and Inspect another and its `QUICK_ITEMS` menu in `ui-next/plugins/fixture/src/entry-extension-owner.tsx`; the seam step, `focusing` and the nine controls in `ui-next/plugins/e2e/seam.check.mjs`. Scratch, not committed (`/tmp/lh4c/`): `mutate.mjs` and `mutate2.mjs` (the unit mutants, before and after the review), `gates.sh`, `gates2.sh`, `final2.sh`, the logs and the screenshots.

## Log

- 2026-11-30: worktree made from `origin/main` `661beb5e2`; `pnpm install --frozen-lockfile` and `task packages` run.
- 2026-11-30: red step committed: the contract member, the lobby's controls, the seam step with its nine controls, seven host tests; the baseline host built and the phase failed at the first Inspect.
- 2026-11-30: the product (admission, store, panel, wiring) and its unit tests; the host tests and the phase `extensions` green in Chromium and WebKit; all 176 controls of the phase detected in both engines.
- 2026-11-30: the menu test, the panel test; the bounds pinned as literals; the admission read in one place; 61 of 61 unit mutants killed.
- 2026-11-30: README rule 20; the narrow-window test; the gates and the final host build.
- 2026-11-30: build:server after the last edit; the phase and every control in both engines; the nine removal runs (parallel round: the INV1 422 on a loaded host; serial re-runs above); this file.
- 2026-11-30: the lead's review (six items): red tests first (`bd26b8c3f6`, 20 failing for the right reason), then the product (`936f6816a1`: containment, cut text, unreadable records and holes, the lifecycle written once with the page's pattern, `about`, the trim); 67 of 67 unit mutants killed; the gates; build:server after the last edit; the phase and the nine controls in both engines, one run at a time; the showcase shots (a menu and a closed-state shot added to the seam step); pushed.
- 2026-11-30: CodeRabbit's comment on PR #879 (the keyboard in the region when a replacement removes the focused control): red tests, `useKeptFocus` in the shell's region, a `kept` check in the shell probe, 10 of 10 mutants of the hook killed, the gates, the probe in both engines.
