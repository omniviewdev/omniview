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

## Final results (head after the rebase onto `a977a6dfd`)

- Seam `terminal-core,terminal-find,terminal-integration,terminal-restart`: exit 0, PASS in webkit and chromium (load 15). The earlier failures were load flakes: chromium `terminal` paste (2 of 2 at load 20 to 30 with probes running); passes 3 of 3 at load 3 and 5 of 5 on the branch against 5 of 5 on main, alternating, at load 15 to 21 (the shell received both lines each time). No double bracket and no byte change: the real-emulator tests show one ESC[200~ ... ESC[201~. Webkit `terminal-integration` zsh marks failed once under load and passes alone and in the final run.
- `resize.messages`: passes on the branch and on main at load 3 to 6; it failed once at load 13 to 37. Not caused by the move. `close.focus` and `bundle.entry` fail identically on both trees at that load.
- `terminal-data`, branch then main, load 16 and 21: both fail `hidden.work` and `hidden.longtask` (branch also 17/2 MB webkit and chromium; main also `flood.frames`, `flood.longtask`). Load-bound on both.
- `panes` probe 96 assertions; all 20 `panes` controls seen on the branch.
- Controls scripts whole: renderer, filelinks, settings, accessible: every control seen. urls: `page leaves the target out of the tooltip` is WRONG (its sed expression matches nothing in `useTerminalLinks.tsx`, a file this branch does not touch: stale on main); `full reset keeps the links` was not detected because 6.1 disposes the markers on ESC c itself: the engine's disposal and the control are removed (a marker's `onDispose` already takes a link out of the list).
- Lint 0 errors. Kit verify: only 5000 ms timeouts at load 15 to 30; all kit tests pass with `--testTimeout=120000`. Stable build 0; ui-flavour and react-compiler tests 20 of 20.

## Update after the rebase onto `875f4da2a`

- `panes.cols` is fixed at its cause, in the probe: 6.1 has no `.xterm-char-measure-element`, so `panes.cell()` returned 0 and the probe fell back to a width with no padding in it (cell 7.433 and offset 0; on main with 6.0.0 the cell was 7.2 and the offset 43.56). The columns are the same on both (88 and 88 in two panes). The cell is now the emulator's `.xterm-screen` width over its columns; the assertion and its tolerance are unchanged. Probe `panes`: PASS 96 assertions in both engines at both viewports. The single-terminal `size` assertion of the `terminal` probe passes (carried [9,193], shell {9,193}).
- tsc app, test, kit: 0, 0, 0 (after `task packages`). Terminal vitest plus legacy terminal: 4487 of 4489 pass; the two failures, and two more when run alone with lint at load 20+, are `ui-next/shell/panel/logs` timeouts of 5000 ms (not terminal code). Kit tests: 3139 pass with `--testTimeout=120000`.
- **Seam `terminal-core` FAILS in chromium on this head, twice** (once inside the four-unit run, once alone): "timed out after 30000 ms waiting for both pasted lines to run, in order; the shell's output since the paste ends with the prompt" (`seam.check.mjs`, bracketed paste at a real bash prompt, `pasteText` then Enter). WebKit passes. The same unit passes in both engines on `origin/main` `875f4da2a` with xterm 6.0.0 (worktree `t698-xterm61-base`, same machine). The same unit passed in both engines on this branch before the rebase onto `875f4da2a`, so the cause is 6.1 with something of #832 or #836, or a load-dependent race; NOT diagnosed. This is a blocker for the PR. In the four-unit run the webkit `terminal-reattach` phase also failed once ("the page asked the host for the terminals of its capabilities and was told there are none (1 ListChannelTerminals)") and passed alone.
- Not re-run after this rebase: `pnpm lint` (the run timed out at 900 s under load), the kit verify as a whole, the stable build and ui-flavour, the controls scripts, the full probe run (job still running at the time of writing).

## Not verified

- The full run of all 55 terminal units (rebased onto `01e344952`, load 13 to 37, 11,341 s) FAILED in these places: **`panes.cols` in the `terminal-panes` probe, all four engine and viewport pairs ("the emulators never told the host a size that fits their pane"), is a new failure with 6.1 and is NOT fixed**: the probe expects columns = floor((screen width - offset) / cell) within 1, and the 6.1 fit addon reserves a scrollbar width of 14 px by default (`FitAddon`, `scrollbar.width`) where our CSS makes the track at most 10 px and hides it until there is scrollback; cause unproven. The control units that depend on a clean `terminal-probe` or `terminal-panes` run failed with them. Also seen: `close.focus` and `bundle.entry` fail in both engines on `origin/main` `01e344952` with xterm 6.0.0 too (not caused by this change); `hidden.work` and flood timing bounds fail under load 17 to 37; `reattach.takeback-guard` failed once in chromium under load and passes alone (16 assertions) here and on main.
- macOS WKWebView IME by a person; a real GPU; the native window.
- The probe controls scripts for filelinks, settings, urls and accessible after the rebase.
