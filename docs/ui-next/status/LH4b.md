# LH4b: the shell's right region

Goal: when a page registers an inspector, the shell draws a fixed-width region at the right of the page island, beside the page (the page narrows, nothing overlays it), holding the content the registration gives. LH4c passes a kit `InspectorPanel`; this slice passes it in a fixture only. It is the second of three host slices (LH4a the kit part, merged as #875; LH4c `inspector.show` on a custom page). No contract change, no plugin word.

- Worktree: `~/Repos/omniviewdev/worktrees/lh4b-shell-inspector`
- Branch: `landing/lh4b-shell-inspector`, cut from `origin/main` `9b47c3d18` (the LH4a merge) and rebased onto `069757424` (LH2, #876). Not pushed.
- Plan: `~/Notes/omniview/landing-held-plan.md`, sections 3 (LH4) and 4.4 (LH4b).
- Commits (after the rebase): `950e138f4` the red step (type, unit tests, fixture case, probe section), `48b2c480e` the product, `06d91575b` the follow-up the mutants asked for; the last commit holds this file.

## API as built

```ts
// ui-next/shell/registration.ts, exported from ui-next/shell/index.ts
ShellRegistration.inspector?: ShellInspector;
type ShellInspector = {
  readonly label: string;       // names the complementary landmark
  readonly content: ReactNode;  // the owner's: a kit InspectorPanel fills the box; a new element of the same kind replaces the old in place
  readonly onClose: () => void; // what the owner is asked: Escape pressed inside the region, or a window too narrow to draw it
};
```

Files: `Inspector.tsx` and `Inspector.module.css` (the region), `useInspectorRoom.ts` (the narrow-window rule), `useRegionKeys.ts` (a second, optional parameter: the owner's `onClose`), `Shell.tsx` (draws it, after `main`, and sets `data-inspector` on the frame), `Shell.module.css` (the track), `README.md` (a registration row, a regions row, decision 13 and a section "The right region"). Product: about 170 lines; tests, fixture and probe: the rest.

What the region does, each pinned by a test:

- **Landmark.** An `aside` (a `complementary` landmark) named by `label`, after `main` in the document, outside it (axe `landmark-complementary-is-top-level`). `tabindex` -1 and `data-shell-focus`, so it is an F6 stop after the page. No focus ring, as the page island has none (the mock: `.sheet[tabindex='-1']:focus { outline: 0 }`).
- **Opens with the focus, once, and only when it opens.** The layout effect of the region remembers who has the focus (`rememberFocus` of the palette) and, when the region OPENED, focuses the region's own element. It opened when its registration appeared by an action in the page: `useInspectorOpening` says so when the registration was absent and the page (`useInspectorPage`: the tab on screen and the page host's own key) and the window's room are the ones of the render before, and the focus is in the page or on nothing. It runs on mount only: replacing the content in place moves nothing, a person who went back to the page keeps the page, and a region drawn for another reason (another tab was shown, the window widened and drew a registration that was there, the registration appeared while the focus was on the strip) takes none. The opener is kept once (`useRef`), so React's second effect run in StrictMode does not remember the region itself.
- **Escape** from inside asks the owner to close (`onClose`) and takes the key (`preventDefault`); the focus does not go to the page, as it does from other regions. It is handled in the shell's one document listener (`useRegionKeys`), after the kit menu's own document listener, so a menu that took the key (`defaultPrevented`) or a control with a draft is left alone. A key pressed inside a `dialog` or a `[popover]` inside the region is theirs too. A React `onKeyDown` on the `aside` would run BEFORE the menu's document listener and close the region along with a menu opened by pointer; this is why it is not there.
- **Focus returns.** When the region goes away with the focus INSIDE it (the region's own element or a control in it: `aside.contains(document.activeElement)`, read in the effect's cleanup, which React runs before it removes the element; a read after the removal would find the focus already lost), `restoreFocus` of the palette gives it, in a microtask once the region is out of the document and only if it is still lost then, to the remembered element, or to the page (`focusPage`) when that is gone (a tab or a page changed, or the element was removed), as the kit `Sheet` does. A focus that the removal did not displace stays: one that was lost before (a page control that removed itself, the body focused, then the window narrowed) or that the person had moved elsewhere is not the region's to give back. The first version restored whenever the focus was lost at that moment (CodeRabbit, #877: the opener was given a focus the region never held).
- **Removed with the registration.** The registration has none: no element, no track, no listener, the page has its width again.

## The narrow-window rule

**The region is drawn only in a window at least 1,029 px wide (`INSPECTOR_MIN_WINDOW`). Narrower, it is not drawn and the owner is asked to close it (`onClose`): once when it is registered in a narrow window, once each time the window narrows below it. The shell never closes it itself; a window that widens again draws the region of a registration that is still there, as a new opening.**

Why 1,029: the page keeps the mock's 360 px (`--frame-page-min`) beside the 40 px rail and its 5 px gutter, the 244 px sidebar and its 5 px gutter, the region's 5 px gutter and its 360 px, and the window's two 5 px gutters: 360 + 40 + 5 + 244 + 5 + 5 + 360 + 10. At the native window's least size (1280 x 800) the page is 616 px; the rule only ever trips in a browser, where the window can be any width. There is no overlay mode (the mock turns the drawer into an overlay in a frame under 1,200 px; not built, as the plan says) and the region does not give way (a region of 136 px at 800 px would be a sliver, and a floor is needed anyway). The rule counts the window, not the frame, so a frame with no rail or sidebar is held to it too; that is the conservative side.

`useInspectorRoom` reads `window.innerWidth` and listens to `resize` only while a registration has a region (`innerWidth` can force a layout in Blink, and a window with no region should hold neither a listener nor a read: a test counts the listener). The snapshot is a boolean, so a resize that crosses nothing renders nothing.

Width: 360 px, the one the kit draws `InspectorPanel` in (its examples' box). The mock's default is 36% of the window, resizable (518 px at 1440); resize, saving of the width and a collapse are not built.

## The exit test as a person sees it

On the shell fixture (`ui-next/shell/probes/fixture.html?case=inspector`, the real `Shell` and the real kit `InspectorPanel`), pressing **Inspect** with the keyboard opens the quick view at the right of the page: at 1440 x 900 the region is at (1075, 40) and 360 x 823 and the page goes from 1141 to 776 px wide; at 1280 x 800 the region is at (915, 40), 360 x 723, and the page goes from 981 to 616 px. The focus is in the region. F6 from the page goes to it and the next F6 to the top row. Escape in a menu opened from "More actions" (with the keyboard or the pointer) closes the menu only. The next Escape asks the owner to close (the fixture's owner then stops registering it), the page is 1141 px wide again and the focus is back on **Inspect**. In a window 1,023 px wide the region is not drawn and the owner is asked once; at 1,024 px it is, and the page is 360 px. Screenshots, both engines and both viewports: `/tmp/lh4b/inspector-{webkit,chromium}-{1440x900,1280x800}.png`.

## Verification

Order: red first. The type, ten unit tests, the fixture case and the probe section were committed red (`950e138f4`: 10 of 10 unit tests fail with no `complementary` region; the probe section fails with "no region is drawn within 5 s"), then the product.

- **Unit** (`Inspector.test.tsx`, 19 cases, jsdom): the landmark, the track and the DOM order; the focus on open and not on a content swap; Escape asks once and takes the key; Escape taken by a control, a dialog or a popover inside; the Escape of an input method; F6; the focus returns (without and with StrictMode, and from a control in the region as from the region itself); the page when the opener is gone; a focus that moved, or that was lost before the region went, is left; the narrow window (1,023, once, again, 1,024 exactly, another tab's registration); no listener while no region; another tab is another region, and a tab switch or a widening window takes no focus.
- **Real engines** (`ui-next/shell/probes/inspector-checks.mjs`, run by `shell-probe.mjs`, section `inspector`, WebKit and Chromium at 1440 x 900 and 1280 x 800 whatever `VIEWPORTS` says): `landmark`, `fixed`, `fills`, `beside`, `fits`, `focus`, `swap`, `f6`, `menu`, `escape`, `gone`, `return`, `narrow`, `axe` and `errors`, with real key presses and the real kit menu. The readings are in the run's output and in `REPORT`: page 1141 / 776 / 360 (1440 x 900) and 981 / 616 / 360 (1280 x 800), region (1075, 40, 360, 823) and (915, 40, 360, 723), menu focus on an item (key) and on the menu (pointer), Escape asked once, 1,023 px asked once with a 724 px page. **Axe: 0 violations in the region in all four runs**; the window shows the two moderate findings every frame of this fixture already has (`page-has-heading-one`, and `region` on the rail's `div`).
- **Negative controls** (`NEGATIVE_CONTROL=`, in WebKit AND Chromium at 1440 x 900, clean and planted, one process for each control that runs both engines, says each engine's verdict and exits with the first that is not 0; `ENGINES=` narrows it; exit 0 detected, 1 NOT DETECTED, 2 another assertion trips, 3 the clean run trips it; `ASSERTION_OFF=says` takes the control's own assertion out). The first version ran them in Chromium only whatever `ENGINES` said (CodeRabbit, #877; AGENTS rule 25 asks every control in both engines): `runControl` now takes the engine, and `ENGINES=webkit` was seen to report `chromium` before the change and `webkit` after it.
  - `inspector-overlay` (a stylesheet takes the region out of the grid and over the page's right edge, the page keeps 1141 px): detected by `inspector.beside` and by it alone, in both engines; with `ASSERTION_OFF=says`: NOT DETECTED in both, exit 1.
  - `inspector-unfocused` (a `MutationObserver` blurs the focus as soon as the region is drawn): detected by `inspector.focus` and by it alone, in both engines; with `ASSERTION_OFF=says`: NOT DETECTED in both, exit 1.
  - With the assertion removed in ONE engine only (`ASSERTION_OFF='^inspector\.beside webkit '` and `'... chromium '`), that engine says NOT DETECTED, the other detected, and the process exits 1: the exit code is non-zero when any engine fails.
  - The faults are planted in the page, outside every assertion (the stylesheet and the init script), and the clean run is the same page unplanted. They are two units of the shard table (`shell-controls`, `plants: 'page'`) and two entries of the manifest; `seconds` is an estimate (about 5 s with the shared build on a laptop) to be set from the first nightly run.

### Mutants (one at a time in this worktree, restored from memory by a scratch harness; the file was checked clean after each run)

Unit tests, 29 of 29 killed:

| Mutant | Killed by |
|---|---|
| M01 no focus on open; M02 effect on every render; M03 opener read again on each effect run (StrictMode); M04 focus not given back; M05 given to nobody; M06 stolen back even when the person moved on | the open-focus, content-swap, focus-return (both StrictMode cases) and page/moved tests |
| M07 no `data-shell-focus`; M08 no `tabIndex`; M09 no `aria-label`; M10 `div` for `aside`; M18 no `data-inspector`; M20 the region before the page | the landmark, F6 and open-focus tests |
| M11 inspector Escape off; M15 wrong region id; M16 every region closes; M27 `onClose` not wired | the Escape test (and the focus-return tests that press it) |
| M12 a dialog inside not respected; M13 a popover inside not respected; M17 no layer check | the Escape-taken test (the first version of it let M13 survive: jsdom gives a control in a popover that is not shown no focus, so the key is now dispatched at each control) |
| M14 Escape not taken; M28 the shared guard ignores a prevented key | the Escape test (`defaultPrevented` of the event); the Escape-taken test |
| M19 drawn whatever the room; M21 `>` for `>=`; M22 least window 1000; M23 owner never asked; M24 asked every render; M25 asked only the first time; M26 `resize` not listened to; M29 listens with no region | the narrow-window tests (M24 by the second registration in a narrow window, which the first version did not make) |

Real engine (Chromium, the section alone), 10 of 11 killed by the section, the 11th by a unit test:

| Mutant | Seen by |
|---|---|
| P01 track 0 px | `landmark` (a region with no width is not drawn: not visible) |
| P02 width 400 px | `fixed`, `beside`, `narrow` |
| P03 no gutter | `beside` |
| P04 region not in its column | `fixed`, and a step that cannot be done (`steps`) |
| P06 least window 900 | `narrow` |
| P07 no focus on open | `focus` |
| P08 focus not given back | `return` |
| P09 Escape block off | `escape` |
| P11 no `tabIndex` | `landmark`, `focus`, `f6` |
| P12 no `data-shell-focus` | `f6` |
| P10 the shared guard ignores a prevented key | survives the probe (the menu is portaled out of the region and stops the key before the document listener): killed by M28 in the unit tests |

A first round showed `display: flex; flex-direction: column` on the region unneeded (the `fills` check held without it in both engines): removed. A first version of the section crashed on a step it could not do (P04 timed out on a click): a step that cannot be done is now a failure of its own.

Later rounds: 41 of 41 unit mutants killed in all (M30 to M37 for the first review items, M38 to M41 for the focus-return rule: always restore, held only when the focus is on the region itself, held read after the removal, never restore; each by the test named for it, M38 by "leaves a focus that was lost before it went away" and M39 by "with the focus on a control inside it"). In the real engines (`MUT_ENGINES=webkit,chromium`): P08 and P13 (never give the focus back) and P14 (held read after the removal) are all killed by `inspector.return`, and P09 (Escape off) by `inspector.escape`, in both engines.

## Gates (once, after the last edit of the code, on the rebased branch; machine load average 14 to 37)

| Gate | Result |
|---|---|
| root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`) | 0 errors, 8 warnings (the baseline, all in `ui/`; none in `ui-next/` or the kit) |
| `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` | exit 0 |
| `pnpm --filter @omniviewdev/kit run verify` | exit 0: 131 files, 3,178 tests (includes the plugin-vocabulary guard over `ui-next/`) |
| root `pnpm test`, `TMPDIR` a fresh directory (cold transform cache) | exit 0: 539 files passed, 1 skipped; 12,573 tests passed, 3 skipped |
| `node --test scripts/react-compiler.test.mjs` | 13 of 13 |
| `node scripts/ci/probe-shards.mjs check`, `seam-shards.mjs check`, the CI script tests, `check-tracked-outputs` | ok (119 units, 65 control units, 529 controls; 32 phases, 341 controls); 283 of 283; ok |
| shell probe, both engines, default viewports, `FONT_DELAY_MS=40`, clean environment (`env -i`) | exit 0, "shell probe: no failures" (48 s); the parity, load, keyboard and variant sections are unchanged |
| the two controls, with and without their assertion | detected, and NOT DETECTED without it (above) |
| `OMNIVIEW_UI=next task build:server`, then seam phase `extensions` in Chromium | build exit 0 (47 s; the linker's macOS-version warnings only); the phase passes (`SEAM-PHASE chromium extensions 21.0`, exit 0), LH2's step 9 included |

## The real host

Server mode, the Go host built from `OMNIVIEW_UI=next` on the rebased branch, Chromium of Playwright, `env -i PATH HOME ENGINES=chromium SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs` (the seam picks its own temporary state root and free ports): the phase passed in 23 s, so nothing else moved. The host registers no `inspector` yet (LH4c), so the real host does not draw the region: the exit of this slice is the shell fixture's, above. WebKit was not run for the seam (one engine, as asked).

## Review follow-up (the lead's verdict, four items; 2026-11-30)

1. **The region is keyed by the page.** `InspectorSlot` (`Inspector.tsx`, a leaf at the end of the frame) gives `<Inspector key={page}>` the identity `useInspectorPage` makes of the tab on screen and the page host's own key and generation: another tab, another page and a reload are another region, drawn from scratch (the content's state is not carried over and the opener is remembered again). Test: a field typed in the first tab is empty in the second tab's region.
2. **Focus only when it opens.** `useInspectorOpening` (state of the previous render, set in the render as React documents) is true only when the registration appeared with the same page and the window having room; `Inspector` reads it once as it mounts (`useState(opens)`) and takes the focus only then, and only when the focus was in the page or nowhere. Tests: a tab that already has a region, and one that gets its region with the switch (host in miniature: the tab and its registration arrive in one render), keep the focus on the strip or on the page's control; the window widening keeps the page control's focus; a registration that appears while the focus is on the tab strip keeps it.
3. **The owner is asked again for another registration.** The effect of `useInspectorRoom` depends on `[refused, inspector]`: in a narrow window, switching from tab A to tab B (both with a region) asks B's `onClose`, once, and not A's again. It follows the registration object, as asked: a host that rebuilds the object on every render is asked on every render while the window is narrow, and drops the region at the first, as it must. Test: two tabs, narrow window.
4. **An input method's Escape is not a close.** `useRegionKeys` leaves a key with `isComposing` or key code 229 (Safari and WKWebView send the Escape that confirms a composition with `isComposing` false; the kit's menu reads it the same way). Test: both forms.

Mutants: 37 of 37 unit mutants killed, the eight new ones (M30 to M37: no key, an opening that ignores the page, one that ignores that the registration was there, a focus taken from anywhere, an owner asked only when the refusal begins, no input-method check, always opening, one page for every tab) each by the test named for it.

The first version followed the tab model in `Shell` itself, through `useLocation`: `tabs/renderCounts.test.tsx` (it counts `useLocation` calls as the page slots' renders) failed with 3 renders for 1. The slot is now a leaf that the shell only hands the registration and the room, and `useInspectorPage` reads ONE string slice through `useTabsSelector`; a tab switch renders the slot and its region and no page. The slot is mounted while the registration has none because it must see a registration appear to tell an opening from a region drawn for another reason.

Gates after the follow-up (code at `0b13bb6fee`; `origin/main` had not moved, so the rebase changed nothing; load average 7 to 12): root `pnpm lint` exit 0 (0 errors, the 8 baseline warnings); both `tsc` projects exit 0; vitest `ui-next/shell` 259 files, 7,392 tests pass; kit `verify` exit 0 (131 files, 3,178 tests); shell probe, both engines, `FONT_DELAY_MS=40`: no failures, the readings unchanged; both controls detected, and NOT DETECTED with `ASSERTION_OFF=says`; `probe-shards check` ok; the CI script tests 283 of 283. The seam and `task build:server` were not run again: no Go, contract or seam file changed since the run above.

## Review follow-up 2 (CodeRabbit on #877, two comments, both read in full; 2026-11-30)

1. **Restore the focus only when the removal displaced focus that was inside the region** (`Inspector.tsx`). The cleanup always called `restoreFocus(kept)`, which checks that the focus is lost NOW and not that the region held it: with the region open, a page control that removed itself left the focus on the body, and narrowing the window then unmounted the region and gave that body focus to the opener. The cleanup now reads `aside.contains(document.activeElement)` (the `aside` captured in the effect body) before React removes the element, and queues `restoreFocus` only then; a read after the removal would find the focus already lost. Red first (`6a278c9b39`): "leaves a focus that was lost before it went away" failed with the focus on the opener (`Inspect`) where the body was expected; a second test pins the focus on a control inside the region as a held focus (it kills the mutant that tests the region's own element only). The existing focus-return tests (StrictMode both ways, opener gone) are unchanged and pass. Real engines: the section's `inspector.return` (the focus is inside when the owner drops the region, and when Escape is answered) passes in WebKit and Chromium. Not handled, on purpose: a focus inside a kit menu's popup that is portaled out of the region (the menu closes with its trigger and leaves the focus lost either way, as before).
2. **Run each negative control in both engines** (`inspector-checks.mjs`, `shell-probe.mjs`, `shell.mjs`). `runControl` launched Chromium and passed `engine: 'chromium'` whatever `ENGINES` said (`ENGINES=webkit` reported `chromium 1440x900` before the change). It now takes the engine; `shell-probe.mjs` calls it once for each engine of `ENGINES` (both by default), every engine says its verdict (the engine is in each line), and the process exits with the first code that is not 0. Both controls are detected in WebKit and in Chromium, each by its named assertion alone with no other failure that the clean run lacked, and print NOT DETECTED in both with `ASSERTION_OFF=says`; with the assertion removed for ONE engine only (`ASSERTION_OFF='^inspector\.beside webkit '`, then `chromium`) that engine says NOT DETECTED, the other detected, and the exit is 1. The unit `shell-controls` keeps `seconds: 15` (an estimate: both controls take about 5 s together on a laptop with the shared build; set it from the first nightly run, rule 25). The comments in `shell.mjs`, the probe header, the README and this file say both engines.

Gates after both fixes (code at `ed36473771`, the push is that plus this file; `origin/main` had not moved, so no rebase; load average 8 to 23): root `pnpm lint` exit 0 (0 errors, the 8 baseline warnings); both `tsc` projects exit 0; vitest `ui-next/shell` 259 files, 7,394 tests pass; kit `verify` exit 0 (131 files, 3,178 tests); `probe-shards check` ok (119 units, 65 control units, 529 controls); the CI script tests 283 of 283; the shell probe, both engines, `FONT_DELAY_MS=40`, clean environment: no failures, the readings unchanged; both controls in WebKit and Chromium: detected, and NOT DETECTED with `ASSERTION_OFF=says`. The seam and `task build:server` were not run again (no Go, contract or seam file changed).

## Decisions and known differences

- **Escape from the page does not close the region.** The mock's window-level handler closes the drawer from anywhere. Here Escape closes it only from inside (its Close control, or any key inside it): an Escape meant for a field of the page, a menu, or a person leaving a dialog should not cost the quick view, and the region is a landmark with its own stop (F6). A known difference from the mock, kept; the owner can change it by asking for a window-level close in a later slice.
- **Under translucent materials the kit panel is opaque.** `InspectorPanel` paints `--ov-bg-island`, the region paints `--ov-surface-content` (translucent in the glass appearance): the quick view is the one opaque island. A kit follow-up (the part is LH4a's), not changed here.

## Not verified

- The native window (WKWebView, Wails): the browser's engines only. The least size 1280 x 800 is the native window's; nothing was run in it.
- A plugin's page with a real quick view (LH4c passes the record; here the owner is a fixture). The host's `PluginHost` is untouched: it does not register an `inspector` yet.
- Translucent materials. The kit's `InspectorPanel` paints `--ov-bg-island` (opaque) over a region whose own fill is `--ov-surface-content` (the sidebar's and the page's fill, translucent under the glass appearance): with a translucent window the quick view is the one opaque island. Both are the same colour when opaque. A kit follow-up (TANGENTIAL, the part is LH4a's): paint `--ov-surface-content`, or nothing, in `InspectorPanel`.
- The keyboard-focused-trigger path of a menu (the menu open while the focus stays on its trigger inside the region): the menu moved the focus into itself on both openings in both engines (the readings say where), so the real engines did not exercise the document-order guarantee; the unit tests do, with a control that takes the key.
- Other themes and densities, the high-contrast themes and right-to-left: the region uses the sidebar's tokens and the kit panel's own, which the kit's probes cover.
- Every probe and seam phase that this change does not touch (panel, strip, rail, palette, notices, settings, terminal, logs, kit probes): not run.

## Dev tools

Committed: the fixture case `?case=inspector` (`fixture.tsx`), `inspector-checks.mjs` (the section, its two controls and the control runner) and its wiring in `shell-probe.mjs` (`ONLY=inspector` runs the section alone; `NEGATIVE_CONTROL=`, `ASSERTION_OFF=`, `ENGINES=`); the shard table (`scripts/ci/probe-units/shell.mjs`, the manifest). Scratch, not committed (`/tmp/lh4b/`): `mutate.mjs` (the unit mutants) and `probe-mutate.mjs` (the real-engine mutants; `MUT_ENGINES=webkit,chromium` runs them in both engines), the screenshots, `shell-probe-final*.json` (the reports).

## Log

- 2026-11-30: worktree made, `pnpm install --frozen-lockfile` and `task packages` run (load average 10 to 14).
- 2026-11-30: red step committed: the type, ten unit tests, the fixture case, the probe section and its two controls. All red for the right reason.
- 2026-11-30: product committed: the region, the narrow-window rule, Escape, the focus; unit tests 74 of 74 with `Shell.test.tsx`; the section green in both engines; the full shell probe green; both controls detected and NOT DETECTED without their assertion.
- 2026-11-30: mutants: 29 unit, 11 real-engine; one survivor in the unit tests (M13) fixed by dispatching the key at each control; the section made to report a step it cannot do; `useInspectorRoom` made idle while no region is registered; the flex column removed.
- 2026-11-30: `origin/main` moved (LH2, #876): rebased, `task packages` run again, gates run once on the result.
- 2026-11-30: the lead's four review items done (the key by page, the focus only when it opens, the owner asked again for another registration, the input-method Escape), 37 of 37 unit mutants killed; the two decisions written down above.
- 2026-11-30: the leaf slot and the one-slice page hook after `renderCounts.test.tsx` caught the shell following the tab model; the final gates above.
- 2026-11-30: CodeRabbit's two comments on #877: the focus is given back only when the region held it as it went (red test first, then the fix; 41 of 41 unit mutants, the real-engine focus mutants in both engines), and the controls run in each engine (WebKit and Chromium by default); the gates above.
