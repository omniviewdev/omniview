# SEL1: text is not selectable by default; content opts in; a resize drag never selects text

## Goal

The new UI (`ui-next/` shell and `packages/kit`, `@omniviewdev/kit`) must behave like a desktop app: text is not selectable by default, content opts in through one kit mechanism, and dragging a resize handle never selects text.

Proven cause (measured in Playwright WebKit 27.2): WebKit starts a selection on the first mouse move at the nearest selectable text even when the pressed element computes `user-select: none`, so CSS on a drag handle cannot stop it while any selectable text (an input, a `[data-ov-selectable]` element) is on screen. A pointer drag that starts on the bottom panel's splitter (`ui-next/shell/panel/Panel.module.css` `.handle`, controller `ui-next/shell/panel/splitter.ts`) or on a pane sash (`ui-next/shell/panel/panes/sash.ts`) selected the text it crossed. Cancelling the press stops it completely: `preventDefault()` on the handle's `pointerdown`. Pointer capture, `data-resizing`, the resize and the double-click reset keep working. The press then gives the handle no focus, so the controller focuses it itself (`focus({ preventScroll: true })`); without that the arrow keys after a click would stop working.

## Contract

- `packages/kit/src/styles/base.css`, layer `ov.base`, is the only stylesheet in `packages/kit/src` and `ui-next` that declares `user-select` or `-webkit-user-select`. It holds:
  - at the theme scope (`:root, [data-ov-theme]`): `-webkit-user-select: none; user-select: none; cursor: default;`
  - form text stays selectable: `:where(:root, [data-ov-theme]) :where(input, textarea, [contenteditable]:not([contenteditable='false']))` gets `-webkit-user-select: text; user-select: text;`
  - the opt-in: `[data-ov-selectable]` gets `-webkit-user-select: text; user-select: text; cursor: text;`
- Content opts in by carrying `data-ov-selectable`: kit parts through a typed `selectable` boolean prop, host-owned elements by writing the attribute in JSX.
- Policy: table rows, list rows, the sidebar tree, tabs, buttons, labels, headers and all chrome are not selectable. Selectable: log message text, detail values a person copies (key/value values, ids, versions, paths, error text), inputs, the terminal and editors (third-party, they manage their own).

## Where

- Worktree: `/Users/joshuapare/Repos/omniviewdev/worktrees/fix-ui-next-text-selection`
- Branch: `fix/ui-next-text-selection`

## Log

- 2026-12-01: `ui-next` side (shell). Deleted every `user-select` / `-webkit-user-select` declaration from the shell's CSS Modules (`ScopePicker`, `Tree`, `panel/Header`, `panel/Panel`, `panel/panes/PaneSash`, `panel/terminal/links/LinkTip`, `plugins-page/DetailsCard`, `plugins-page/ExtensionsCard`, `settings/view/Nav`, `stripDrag`, `tabs/TabStrip`); `rg -n 'user-select' ui-next -g '*.css'` prints nothing. The drag-time window rules (`[data-resizing]`, `[data-tab-dragging]`) keep their `cursor`, and their comments now say that selection is off through the kit's base rule. The two `user-select: text` sites became `data-ov-selectable` in JSX (`DetailsCard` values, `ExtensionsCard` details). Added the attribute to the notification centre's expanded reason text (`notices/CentreRow.tsx`), the one other host-owned element that carries error text a person copies. The terminal's accessible view is a read-only `textarea` (selectable through the form-text rule), xterm keeps its own selection (see below), and no code editor is mounted in `ui-next`.
- Third-party surfaces: xterm (`@xterm/xterm` 6.1.0-beta.340) draws and manages its own selection through its selection service and sets `user-select: none` on `.xterm` itself (its accessibility tree sets `user-select: text`), so an inherited `none` from the theme scope changes nothing for it; no opt-in needed. No `monaco-editor` or `@monaco-editor/react` import exists under `ui-next/`.
- No test or spec under `ui-next/` asserts `user-select` or `userSelect`. One probe script reads it: `ui-next/shell/probes/mock-terminal-measure.mjs` (line 285, the prompt's `userSelect`), which measures the design mock's own page, not the product, and writes `mock-terminal.measured.json`; `terminal-probe.mjs` reads the pinned `mock-terminal.json` and never `userSelect`, so the removed declarations change neither. Not edited.
- 2026-12-01: drag handles cancel their press. `splitter.ts` and `panes/sash.ts` call `event.preventDefault()` on an accepted `pointerdown` (primary button, no drag already running) and then `event.currentTarget.focus({ preventScroll: true })`; a rejected press does neither. A unit test for each (`splitter.test.ts`, `panes/Panes.test.tsx`). `stripDrag.ts` (tab drag) does not cancel its press; a real drag of the top row's tab and of the panel's session tabs, with seven `data-ov-selectable` elements on screen, selected nothing in WebKit or Chromium, so it is left as it was. Wording in `base.css` corrected: text is not selectable by default, both spellings are written there once, a drag handle cancels its press.

## Dev tools

- `ui-next/shell/probes/selection-probe.mjs`: the selection probe (a splitter drag, a sash drag, a drag across chrome, a word in an input, an opted-in element), WebKit and Chromium at 1440 x 900 and 1280 x 800; builds its own fixtures. `node ui-next/shell/probes/selection-probe.mjs`; `FONT_DELAY_MS=40` in front holds the fonts back as a runner does.
- `node scripts/ci/local-checks.mjs probes selection --no-build`: the same probe as CI's unit `selection` (`scripts/ci/probe-units/selection.mjs`).

## Not verified

The white scrollbars seen during the drag are unexplained. Hypothesis: macOS overlay scrollbars flashing from selection autoscroll and from the scroller resizing. To be checked on the native build after this fix. Headless WebKit paints no overlay scrollbar, so the probe cannot show it.
