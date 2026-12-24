# T6-copy: copy on select and the multi-line paste warning (#697 step 5)

Worktree: `~/omniview/wt/t697-copy`. Branch: `feat/terminal-copy-select-paste-warning` (from `origin/main` `c2a0cd499`). Builds on the one paste path of #698 item 13 (#711) and the settings of #807 and #819 (`copyOnSelect`, `multiLinePasteWarning`, declared and read since step 1).

## What it does

### The paste warning

- ONE paste path still: `pasteText` in `xtermEngine.ts`. The browser's paste event (taken in `open`, in the capture phase), the context menu's Paste and a text the person confirmed all end in it. It now FIRST asks a guard (`Engine.setPasteGuard`): `guard(text, { bracketed })` answers true to send now and false when it holds the text. `bracketed` is the emulator's own mode at that moment (`terminal.modes.bracketedPasteMode`), so the question is never decided by a copy of the mode the page keeps.
- A held text is sent later through the same function with `ask: false` (`Engine.paste(text, { ask: false })`): sanitised exactly as before (ESC, ETX and C1 CSI removed inside a bracket, so a pasted `ESC [ 2 0 1 ~` cannot end it), and asked no second time. The page's own pastes (a command run again from the gutter, `screen.ts` `rerun`) are `ask: false`: that text is not the person's paste.
- The policy (`pastePolicy.ts`, pure): `never` never asks; `always` asks for a paste of more than one line; `auto` asks for one only when bracketed paste is OFF (a program that asked for brackets tells a paste from typing and holds the lines). One trailing line break (CRLF, CR, LF) does not make a paste of one line a paste of two (`echo hi` copied with its newline is one command). The text sent for Paste is the text as it was; "strips one trailing newline" of the issue is the decision above (it is not counted), not a change of the bytes: #698 decided to KEEP a trailing newline in bracketed mode, and the question changes nothing of what is sent.
- The question (`pasteGuard.ts`, `PastePrompt.tsx`): a modal dialog (the browser's `showModal`, as the close question and the palette) titled "Paste N lines?", the terminal it is for, the first three lines of the text, 30 characters each with an ellipsis (cut by code point: an emoji is not split), "and N more lines", and Cancel (the keyboard is on it: Enter is no), Paste as one line and Paste. Escape and a press outside say no. Lines are drawn as text (markup in a pasted line is not markup) and control characters as their pictures (an ESC is `␛`, a tab `␉`, a bell `␇`), so a line is never drawn as something it is not. One question is on screen at a time; the others wait in order; a closed terminal's questions are dropped (`TerminalBody` unmount). Paste as one line joins the lines with one space each, drops the one trailing break and leaves no run of spaces for an empty line.
- Bounded: `previewOf` reads one pass of the text to count its lines and keeps three short strings. A paste of 1 MB and 20,000 lines is a count and three lines in the dialog (probe: 12 nodes, 76 characters, the same as for three lines).

### Copy on select

- `Engine.onSelectionEnd(listener)`: the main button went down in the emulator, the pointer moved 2 px or more (the straight-line distance, not the larger side: zed#58970's click-versus-drag threshold) and the button was let go ANYWHERE (a drag may end past the edge) with a selection: told with the selected text. Never for a click, a double click (it selects a word and is not a drag), a keyboard selection, another button, or a drag with a program that has the mouse (no selection). The window's `mouseup` listener is removed at dispose.
- `screen.ts` copies the text through the existing clipboard seam (`deps.copy`) when `copyOnSelect` is on, READ WHEN THE DRAG ENDS, so a change while the terminal is open is what the next drag does; an empty text and a clipboard that refuses copy nothing and throw nothing. A failed copy says nothing (no notice): the clipboard may simply be unavailable here.

## Tests, first and seen red, and the emulator of each

- Red commit `834c8b5ed` (tests only): the new modules did not exist and the engine had no guard, so the suites failed to load or failed by assertion.
- **Real xterm (jsdom)**: `xtermEngine.test.ts` "the paste guard and the copy on select of a real emulator" (the guard's arguments and mode, nothing sent while it says no, `ask: false`, the ESC [ 2 0 1 ~ inside brackets; the threshold at 1 px across and 1 px down against 2 px down, a release past the edge, another button, a release with no press, disposal).
- **Fake engine**: `screen.test.ts` "the paste warning" (which paste is asked for each setting, the setting read at the paste, the menu's paste asked too, the page's own paste not asked, confirmed text sent once and never asked again) and "copy on select".
- No emulator: `pastePolicy.test.ts`, `pasteGuard.test.ts`, `PastePrompt.test.tsx` (the dialog, its focus, Escape, a press outside, markup and control characters, 20,000 lines), `terminals.test.ts` ("the paste question of a terminal": drawn once in the window, Paste sends through the emulator, closing the terminal drops the question).
- **Real xterm in WebKit and Chromium**, 1440x900 and 1280x800: the probe `terminal-copy.mjs` (below), against the probe's synthetic shell, with the host's byte log.

## The probe (`terminal-copy-probe.mjs`, sections in `terminal-copy.mjs`; 11 assertions in each engine and viewport, 44 in all)

- `copy.drag`, `copy.click`, `copy.off`, `copy.live`: a mouse drag over five characters copies exactly them, once; a click and a double click copy nothing; with the setting off a drag copies nothing; turned on while the terminal is open the next drag copies.
- `paste.asked`: three lines with bracketed paste off (auto): a modal dialog with the three lines and Cancel, Paste as one line, Paste, the keyboard on Cancel, and NOTHING reached the shell while it was on screen; `paste.answers`: Paste as one line sends one line with no carriage return, Cancel sends nothing, Paste sends the three lines; `paste.bracketed`: with the program's bracketed paste on (auto) nothing is asked and the text goes between the markers; `paste.sanitised`: `a ESC[201~rm -rf x` and a line, with always and brackets on: asked, and once confirmed the shell gets one bracket with no ESC inside; `paste.never`: never asks for three lines and always does not ask for one line with its newline; `axe.paste`: no violation in the dialog.
- `paste.bounded`: a paste of 800 KB and 20,000 lines: the dialog holds three lines, "Paste 20,000 lines?" and "and 19,997 more lines", 12 nodes and 76 characters.
- Looked at (`SHOTS=<dir>`): the dialog in both engines at both sizes (a frame of 400 px, the title, the terminal, the three lines in the code face, three buttons, Cancel focused).

## The controls, run whole

`ui-next/shell/probes/terminal-copy-controls.sh` (from the repository root; `FIXTURE_DIST=<a build>` reuses a build; it restores every file it plants in): each control clean first (must pass), then planted (must fail on the assertion, and a planted fault that does not compile is WRONG); the probe's also with the assertion dropped (NOT DETECTED), in both engines.

- probe: a click that copies, a drag that copies with the setting off, a question asked with bracketed paste on, a question that is not modal, a preview that draws every line.
- source: a warning shown with bracketed paste on (auto), `never` ignored, a trailing newline counted as a line, an unbounded preview, one line that keeps its breaks, control characters drawn raw, a second question that replaces the first, a closed terminal's question that stays (the guard's and the body's), a paste not asked of the guard, the mode of bracketed paste not told, a click that is a drag, another button that selects, the window's listener left after dispose, a copy that ignores the setting, a warning that ignores the setting, a confirmed text asked again, the keyboard not on Cancel.

CI: `terminal-copy` (probe) and `terminal-controls-copy` (its controls) are units in `scripts/ci/probe-units/terminal.mjs` with ESTIMATED seconds (120 each), and are in the manifest (kept sorted); `node scripts/ci/probe-shards.mjs check` is ok.

## Found on the way

The probe's own fixture (`terminal-fixture.tsx`) wraps the engine's `paste` for its fault injection and dropped the second argument: a confirmed paste asked again in the probe. Fixed there (it was never the product's). The terminal toolbar has its own button named Paste: the probe scopes the dialog's buttons to the dialog.

## Commands and results

On the final tree (commits `834c8b5ed` red tests, `fc6b9208a` implementation, then this file's commit):

| Check | Result |
|---|---|
| tsc app, test, kit | exit 0, 0, 0 (after `task packages`; the shim and `dist/.gitkeep` restored, never committed) |
| `pnpm lint` | exit 0 (0 errors, 8 warnings that were there before) |
| `vitest run ui-next/shell/panel ui-next/plugins/host/PluginHost.terminal.test.tsx` | 95 files, 3970 tests: 3969 passed; `LogStreams.fuzz` timed out at 5 s under load 12 to 33 and passes alone |
| probe `copy` (WebKit and Chromium, 1440x900 and 1280x800) | PASS, 44 assertions |
| probes that share files: `find-a`, `find-b`, `find-c`, `find-d`, `where`, `apply` | PASS (16, 16, 12, 12, 36, 40) |
| `terminal-copy-controls.sh` WHOLE | exit 0, every control seen: 5 probe controls in both engines and 18 source controls. Its first whole run found six weak controls (planted nodes that leaked into later checks; a threshold test that did not need the release's button; a test that did not look at the window listener), all fixed and rerun whole |
| `pnpm run build`, `node --test scripts/ui-flavour.test.mjs` | exit 0, 7 of 7 |
| `task local:seam -- terminal-core,terminal-find` (`SEAM_SHELL=/bin/bash`) | exit 0 on the second run; the first (load average 33) timed out in Chromium waiting for the prompt after `top`, which this change does not touch |
| `node scripts/ci/probe-shards.mjs check` | ok (110 units, 60 control units, 500 controls) |


## Not verified

- Selection by the keyboard (Shift and the arrows) does not copy on select: only a mouse drag does (the issue's 2 px rule is about the mouse).
- A double click or triple click that selects a word or a line copies nothing (the brief: "copies after a drag and not after a click"): VS Code copies on any selection made by the mouse. Say if the words should copy too.
- Real clipboards and a real Mac: the probe's clipboard is a stub that records `writeText`; the product's `copyToClipboard` falls back to the document's copy command where `navigator.clipboard` refuses, which is not exercised here.
- The terminal toolbar's own Paste button and the context menu's Paste read the clipboard and call `engine.paste`: they go through the guard (unit test: the screen's `paste` is asked), not probed in a real browser.
- The native window of the app: only the probe's fixture.
