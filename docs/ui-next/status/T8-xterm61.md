# T8-xterm61: the terminal moves to the xterm.js 6.1 beta line (#698 item 16)

Worktree `~/omniview/wt/t698-xterm61`, branch `chore/terminal-xterm-6-1-beta`, from `origin/main` (rebased onto `01e344952`). Owner decision: the 6.1 beta line, the exact beta pinned, the kitty keyboard protocol OFF, every probe and seam unit re-run. The held branch `chore/xterm-6-1-beta` was used only as a reference.

## Versions (exact pins, root `package.json`; the kit and other packages declare none)

`@xterm/xterm` 6.1.0-beta.340; addon-webgl 0.20.0-beta.333; addon-fit 0.12.0-beta.336; addon-search 0.17.0-beta.334; addon-unicode11 0.10.0-beta.334; addon-web-links 0.13.0-beta.334. Every addon peers `^6.1.0-beta.340`. `pnpm-lock.yaml` changes only these packages.

## The three fixes, in the built bundle (`OMNIVIEW_UI=next` production build)

- Paste (#5716): `xtermEngine` chunk holds ``function ..(e,t){return t?`\x1B[200~${e.replace(/\x1b/g,"␛")}\x1B[201~`:e}``. Test: `xtermEngine.test.ts` "is sanitised by the emulator itself on the 6.1 line".
- IME (#6200): the chunk holds `_keyDown(e){...Cr(e)||(this._keyDownSeen=!0)...}` (6.0.0 armed it on every keydown). Tests: two in the "who sends" block (a Shift keydown then a composed insertion is sent; a key that was pressed still drops it).
- WebGL release (#6069): `addon-webgl` chunk holds `WEBGL_lose_context")?.loseContext()` (1 match; 0 in 0.19.0). Proof by count: probe `renderer` (see below).

## Kitty keyboard protocol stays OFF

6.1 has it behind `vtExtensions.kittyKeyboard` (default false). `xtermEngine.ts` writes `vtExtensions: { kittyKeyboard: false }`; three tests: the option reads false (seen red first: undefined), a premise that an emulator with it ON answers `CSI ? u`, and that with it off a program's `CSI > 1 u` and query give nothing and Escape and Ctrl+I send the legacy bytes.

## What our code worked around

- Paste path (#711): unchanged and kept; the ESC [ 2 0 1 ~ tests through the real emulator pass. The emulator's own replacement (ESC to U+241B) is never reached, because ours drops ESC first.
- WebGL create-once (#717) and the renderer setting (#833): unchanged; the addon is still made once. Comment updated.
- "dispose does not release the GL context" is gone: probe `renderer` counts the contexts the browser still holds (`isContextLost()` false) in WebKit and Chromium at both viewports: auto 1, after off 0, after off and on twice more 0 after each off and 1 after each on, one context made per turn on; 20 assertions pass. Control `renderer-no-release` added. `T6-renderer.md` updated; #697's note is not edited (a new comment only).

## What the upgrade changed in our code

- Scrollbar classes: `.scrollbar.vertical > .slider` is `.xterm-scrollbar.xterm-vertical > .xterm-slider` (CSS and probe).
- jsdom: the 6.1 DOM renderer asks for a 2D context; `canvasStandIn.ts` (imported by the five tests that open a real emulator).
- The X10 mouse test reaches the trigger at `_core._mouseService._triggerMouseEvent` (private).
- A focused cursor holds one 300 s timer (`CursorBlinkStateManager._resetIdleTimer`) whatever the blink setting; `apply.blink` now compares an unfocused terminal with an unfocused one.

## Checks run

- tsc app, test, kit: 0, 0, 0. `pnpm lint`: 0 errors, 8 warnings (as main). Terminal vitest (`ui-next/shell/panel/terminal`, rebased): 58 files, 2815 tests pass. `LogStreams.fuzz` and `terminalChannel.window` pass alone.
- Kit verify: every step passes except 8 tests that time out at 5000 ms at load 33; all 2966 kit tests pass with `--testTimeout=120000`.
- Stable `pnpm run build` 0; `node --test scripts/ui-flavour.test.mjs scripts/react-compiler.test.mjs`: 20 of 20.
- Seam `terminal-core,terminal-find,terminal-integration,terminal-restart` (`SEAM_SHELL=/bin/bash`), after the rebase: exit 0, PASS in webkit and chromium (fish not on the machine: its pass and control NOT RUN).
- Probe `renderer`: PASS 20. Controls scripts of renderer, apply, bfcache, copy ran whole before the rebase (every control seen); filelinks, settings, urls and the new accessible one were NOT re-run.

## Not verified

- The full run of all 55 terminal units (rebased onto `01e344952`, load 13 to 37, 11,341 s) FAILED in these places: **`panes.cols` in the `terminal-panes` probe, all four engine and viewport pairs ("the emulators never told the host a size that fits their pane"), is a new failure with 6.1 and is NOT fixed**: the probe expects columns = floor((screen width - offset) / cell) within 1, and the 6.1 fit addon reserves a scrollbar width of 14 px by default (`FitAddon`, `scrollbar.width`) where our CSS makes the track at most 10 px and hides it until there is scrollback; cause unproven. The control units that depend on a clean `terminal-probe` or `terminal-panes` run failed with them. Also seen: `close.focus` and `bundle.entry` fail in both engines on `origin/main` `01e344952` with xterm 6.0.0 too (not caused by this change); `hidden.work` and flood timing bounds fail under load 17 to 37; `reattach.takeback-guard` failed once in chromium under load and passes alone (16 assertions) here and on main.
- macOS WKWebView IME by a person; a real GPU; the native window.
- The probe controls scripts for filelinks, settings, urls and accessible after the rebase.
