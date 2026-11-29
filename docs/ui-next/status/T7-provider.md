# T7: the file-link provider in the page (#696 step 4)

**Status: for review.** Worktree `~/omniview/wt/t696-provider`, branch `feat/terminal-file-links` on `origin/main` `05f2785cd` (the URL links, the matcher #817 and `ChannelTerminalResolveLink` #815 are in). Page only: no Go, no new bound call (the runtime's hand-written `exec.ts` now re-exports the binding that #815 generated).

## 1. What this step is

Under the modifier (Command on a Mac, Control elsewhere) a path such as `src/a.go:12:3` in the output is a link if, and only if, the HOST says it names a file: the page finds the candidates, the host's `ChannelTerminalResolveLink` resolves them, and a link is made only for a resolved one. The hover shows the resolved absolute path first, then the line and column. What a click does is step 5 (`openFile`, which waits on the owner's decision): until then a file link's action is **Copy path** (decision 7).

| File | What it is |
|---|---|
| `links/cells.ts` | pure: the logical line of a buffer row (wrapped rows joined, walking up and down, bounded) with the cell of every UTF-16 offset; drops the padding cell a wide character leaves at a row end. |
| `links/fileProvider.ts` | the provider: lazy, under the modifier, bounded; imports no emulator (the terminal is a structure). `fileCandidatesInView` for the keyboard. |
| `xtermEngine.ts` | the only file that imports `@xterm/*`: `setFileLinks`, `fileCandidatesInView`; gives the provider the terminal. |
| `links/useTerminalLinks.tsx` | the hook: the handler (busy fact, row directory, cap, mapping of the host's answer), the tooltip (one for web and file links), `files.warm` / `files.inView` for the menu, Copy path. |
| `gutter/commandGutter.ts`, `screen.ts` | `directoryAt(row)`: the directory of the command that printed a row, as the shell proved it. |
| `execFeed.ts`, `terminalChannel.ts`, `channel.ts`, `feed.ts` | `resolveLink` on the feed and the channels (the capability never leaves the channel). |
| `menu/*`, `TerminalBody.tsx` | `Open link` lists the files in view; the body wires the feed and warms the list when the keyboard comes in. |

## 2. Decisions, with reasons

1. **Candidates are the matcher's (UTF-16 offsets), cells are the buffer's.** `cells.ts` reads the rows through the buffer (a width-0 cell gives no text, a blank padding cell at the end of a wrapped row gives none, a cluster maps all its code units to one cell), and a link's range is its first and last cell (the last as wide as it is). The matcher's own widths are never used.
2. **Lazy, on the hovered row only.** The emulator asks a provider for the row the pointer is on. The provider waits `FILE_LINK_SETTLE_MS` (100 ms) after the pointer arrives before it reads the line or asks the host: a pointer that crosses lines asks about none of them, and one that leaves the screen cancels. No question is made for any other line (a probe counts the host's log).
3. **Under the modifier, without a second move, and never holding back another provider.** While the key is up the provider answers the emulator at once with "no links" and reads and asks nothing. Pressing the key (a `keydown` on the window, capture) or moving the pointer with it held asks after the settle; releasing the key before the settle cancels it. The emulator keeps the answer it was given for a row until the pointer leaves the row, so once the host has answered the provider makes the emulator ask the row again, with two synthetic `mousemove` events on the screen (to the next row, told to nobody, and back), and answers that second ask from what the host said: a pointer resting on a path that then meets the key is on a link, with no move of the person's. **Found by the seam, not assumed:** a first version left its question open while the key was up; xterm gives the links of a provider only when every provider registered before it has answered with nothing, and its own provider of hyperlinks answers with an EMPTY LIST, which counts as a link, so the web links of the row were held back until every provider had answered, and an unanswered one held them back for good (the seam's "hovering a web address says Follow link" failed in both engines). Every answer is now immediate; a real-emulator test (`reports a web link on the row while the file question waits for the key`, both registration orders) holds it. A reply for a row the pointer left, a key let go, or a handler taken away is dropped.
4. **The emulator draws a row again after a hover** (a render, a cursor) and clears and asks again: the provider keeps the answer for the line the pointer is on (`memo`: line, text, answers) and gives it again with no second question and no gap in the underline; the memo ends when the pointer leaves the screen or reaches another line.
5. **Bounds.** A line over 2,000 characters has no file links and is read for at most the rows 2,001 narrow characters fill, up and down (a megabyte with no line break wraps over thousands of rows and a row in its middle is refused after a handful of reads). **The row budget is not a character budget** (review): a wide character takes two cells, so a line of 3,136 CJK characters fills 79 rows, and a walk that ran out of rows with the chain still wrapped was called short and its front was given as a whole line (`src/main` of `src/main.go`). The walk now says `tooLong` whenever it stops for want of rows; at most 10 candidates of a line (the matcher's cap, and the hook's own `MAX_ASKED`); the matcher gives no candidate inside a printed web address (the web link's), and the host is never asked about one (a real-emulator test and the probe hold it); nothing on the alternate screen.
6. **The row directory is the shell's proof, and a row without proof is not asked about** (review round). `gutter.directoryAt(row)` answers one of three, `RowDirectory`:
   - `known`: a command whose line is the last at or above the row owns it, and the shell proved its directory with the nonce (#694). The host is asked with that directory (it vouches for it itself: the shell's current one or one of the record's).
   - `shell`: **no mark has ever come** (no integration). Then the rows have no directory of their own and the host is asked with the empty directory, which it reads as where the shell is now: the documented fallback of the issue (`GetCwd`). A wrong directory is possible there (the shell moved), which is the cost of a shell that cannot say.
   - `unknown`: the integration is on and no proven command owns the row: a row before the first command, a row of a command whose directory the shell did not prove, **a row above the oldest command that is still kept** (the gutter keeps at most 200, and the scrollback drops lines), and rows whose commands were all dropped. **The host is asked nothing for an `unknown` row, and there is no link**: the empty directory would resolve against where the shell is NOW, and a same-named file there is a wrong link. The first version returned `undefined` for these and the hook asked with `''` (found by the independent review).
   **The rows a command owns are its output** (second review): a row is `known` only at or above the command's end mark (the row the mark stands on counts when the mark is not at its first cell), and a command that has not ended owns none. Rows below the end mark, up to the next prompt, are `unknown`: after `exec sh`, or after the hooks went away (`unset -f precmd`), a later `cd /b; make` prints there with no mark at all, and the last proven directory (`/a`) is not where it ran; while a command really runs the busy fact stops the question as well.
   **A row two commands share** (third review): output with no final line break (`printf 'src/a.go:1'; cd /b`) leaves the next prompt on the output row, so the row is the next command's by its line, and its directory is where the shell moved to. A row that holds an EARLIER command's end mark at a column above 0 is `unknown` when that command's directory differs from the owner's, and stays `known` when they are equal.
   `integrated` is set by the first mark and cleared when the screen starts afresh (a replay brings the marks again).
7. **No file link while a program other than the shell holds the foreground** (`ssh`, a container exec): the hook asks the host's own busy fact first, once for a line, and only `idle` allows a question; `busy`, `unknown` and a failed question give no links and the host is not asked about paths. Cost, stated plainly: **a command that runs in the shell's foreground (a compiler, `go test`) has no file links while it runs**, and its output is linked once it has ended; the page cannot tell `ssh` from `make` and a wrong link (a remote path resolved on the local disk, zed#28407) is worse than none. Rows an `ssh` printed that are hovered after it ended still resolve against the local directory of the command's record: the host cannot tell where a command ran (T7-resolve.md, not verified), and a page that guessed by the first word of the command line would be guessing.
8. **What a click does: Copy path.** `openFile` waits on the owner's decision (step 5). Until then a click with the modifier, and Enter on an item of `Open link`, copy the resolved path with the line and column (`/work/src/a.go:12:3`, or the path alone for a directory or a text with no line) through the existing clipboard call (`copyToClipboard`), once. The tooltip says so ("Copy path (cmd + click)") and so does the menu item ("Copy path /work/src/a.go:12:3"). A clipboard that refuses is one console warning. When the editor registers `openFile` the action and the words change in one place (`copiedText`, `copyWords`).
9. **The tooltip shape is the web link's:** the words that say what the click does, then the PATH on a line of its own and whole (it is what the person decides on), then where in it (`line 12, column 3`, clamped in the picture, whole in the document). One tooltip at a time for web and file links, with Escape's dismissal (WCAG 1.4.13) shared. A candidate the host did not resolve (`unknown` with any reason, `gone` included) is no link and nothing is underlined.
10. **Keyboard:** `Open link` lists the web addresses and then the resolved files of the lines in view, each file named by what it copies. The menu is a snapshot made when it opens, and the host is asked asynchronously, so the page keeps what it found: the lines in view are asked about (a) when the keyboard comes into the terminal body (a focus), and (b) every time the menu opens, for the next opening. At most 20 lines and 40 candidates (the engine's cap) are asked about, because a person asked for the list. The list is as of the last such moment; the first opening after output that nobody has focused since can be a step behind.
11. **Remote targets:** a feed that has no `resolveLink` (a terminal of a plugin) gets no handler at all: no link, no question, and `Open link` lists web addresses only.

## 3. Tests, red then green

| | sha | what |
|---|---|---|
| red | `0043130c7` | 51 tests fail by their assertions (the real-xterm provider tests, the hook, the menu, the gutter's `directoryAt`, the feed and the channel), with stubs |
| green | `3aa5935b7` | the code |
| probe | `0e5bad58d` | the probe, its host, the controls script, the units |
| fixes | `531638c17`, `06807bfaa`, `b6a89f6aa`, `51725d950`, then the review round (below) | the probe waits for the rows to settle; the redundant URL filter dropped (the matcher gives none); the provider answers the emulator at once and asks the row again (the seam found the blocked web links); the controls follow the new shape |

**The emulator of each test.** `xtermEngine.test.ts` ("the file links of a real emulator"): REAL xterm 6.0.0 in jsdom, with Unicode 11 as the engine loads it (the ranges, the cells, wrapped rows, wide characters, the modifier, the settle with fake `setTimeout`, the cap, the alternate screen, the URL overlap, the megabyte), the handler a recording fake. `links/fileLinksXterm.test.ts`: real xterm (the matcher's offsets over `cells.ts`). `gutter/commandGutter.test.ts`: real xterm (`directoryAt`). `menu/hookup.test.tsx`: the real screen and body over the FAKE engine (call order only). `useTerminalLinks.test.tsx`, `terminalMenu.test.ts`, `useTerminalMenu.test.tsx`, `execFeed.test.ts`, `terminalChannel.test.ts`: no emulator. The probe: REAL xterm in WebKit and Chromium (DOM renderer).

**Review round on `69559cd5e` (FIX FIRST).** Five findings, each with a test: (1) the row budget (wide text: `fileLinksXterm.test.ts`, red before the fix); (2) rows above the oldest kept command and rows with no proven directory (decision 6: gutter, screen and hook tests, red before the fix); (3) the answer for a rewritten row (a real-emulator test; green on the fix and red when the `text` check is removed: control `provider reuses an answer for a rewritten row`); (4) a link ending on a wide character and the listeners after dispose (real-emulator tests; red under their mutants, which are controls); (5) the count of controls.

## 4. Controls, run whole

`ui-next/shell/probes/terminal-filelinks-controls.sh` (from the repository root; exit 0 only when every control is seen; `FIXTURE_DIST=<dir>` reuses a build of the fixture).

Result of the last run on the review-round head: **30 of 30 seen** (9 probe, 21 source), exit 0.

| half | control | seen by |
|---|---|---|
| probe (Chromium; detected with its assertion, NOT DETECTED with `ASSERTION_OFF`) | `files-missing-link` (the host says a missing file is there) | `files.link` |
| | `files-tooltip-position-lost` (the tooltip loses where in the file) | `files.link` |
| | `files-all-lines`, `files-no-cap` (the page asks the host about every line printed, or about more than 10 candidates) | `files.counts` |
| | `files-foreign-link` (the host says idle while a program holds the foreground; the shell has no integration there) | `files.foreign` |
| | `files-wrong-directory` (the host ignores the directory the page names) | `files.directory` |
| | `files-no-modifier` (the modifier is always held) | `files.modifier` |
| | `files-clipboard-dropped` (a click copies nothing) | `files.click` |
| | `files-tooltip-axe` (an image with no alternative in the tooltip) | `axe.files` |
| source (the clean run passes, the planted source fails) | the hook makes a link for an answer with no path | hook tests |
| | the hook names a directory of its own | hook tests |
| | the hook asks while a program holds the foreground | hook tests |
| | the hook has no cap on the candidates asked | hook tests |
| | the hook follows without the modifier | hook tests |
| | the provider asks without the modifier | real-emulator tests |
| | the provider asks for every line in view | real-emulator tests |
| | the provider holds back the web links (a question left open) | real-emulator tests |
| | the provider does not settle | real-emulator tests |
| | the provider reads a line without a bound (a megabyte) | real-emulator tests |
| | the provider maps offsets as columns | real-emulator tests |
| | the gutter names the last command's directory for every row | gutter tests (real xterm) |
| | the gutter gives a directory to the rows of a command that has not ended or below its end mark | gutter tests (real xterm) |
| | the gutter gives the later directory to a row two commands share | gutter tests (real xterm) |
| | the gutter gives the shell's directory to a row no command owns | gutter tests (real xterm) |
| | the page asks about a row whose directory is unknown | hook tests |
| | the provider reuses an answer for a rewritten row (the text check removed) | real-emulator tests |
| | the provider narrows the last cell of a link (a wide last character) | real-emulator tests |
| | the provider keeps its listeners after dispose | real-emulator tests |
| | the walk counts rows as characters | real-xterm tests (`fileLinksXterm.test.ts`) |
| | the feed accepts a file with no path | feed tests |

## 5. Commands and results

Load 2 to 14 (`uptime`; a shared machine). Exit codes read, not last lines.

| Check | Result |
|---|---|
| red run, `0043130c7` (vitest on the terminal directory) | 51 failed, each by its assertion |
| `pnpm exec vitest run ui-next/shell/panel/terminal` on `51725d950` | 53 files, 2,683 tests, all pass |
| `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`, `pnpm --filter @omniviewdev/kit run typecheck` | 0, 0, 0 |
| `pnpm --filter @omniviewdev/runtime run api:check` | 0 (the runtime now exports `ChannelTerminalResolveLink`) |
| `pnpm lint` | exit 0 |
| `node scripts/ci/probe-shards.mjs check`; manifest keys sorted | ok (110 units, 60 control units, 497 controls); sorted |
| `node ui-next/shell/probes/terminal-filelinks-probe.mjs`, WebKit and Chromium at 1440x900 and 1280x800, `FONT_DELAY_MS=40` | PASS, 36 assertions (9 each): the tooltip says the resolved path and `line 12, column 3`; a missing path is no link; no question without the modifier, one when the key is pressed while the pointer rests; a click copies `/home/user/src/a.go:12:3` once; after `cd` the new row resolves against the new directory and the old row against its own; 10 questions for a line of 30 candidates, none for other lines; a megabyte of `a:1` makes no question and a key reaches the screen within 2 frames; no question while `ssh` holds the foreground; Open link lists the file and Enter copies it; axe clean |
| `ui-next/shell/probes/terminal-filelinks-controls.sh` | exit 0, 21 of 21 seen |
| `task local:seam -- terminal-core,terminal-find,terminal-integration`, `SEAM_SHELL=/bin/bash`, real host, WebKit and Chromium | exit 0 (the first run of this branch failed `hovering a web address says Follow link` in both engines: the blocked web links of decision 3; fixed and rerun) |
| `pnpm build` then `node --test scripts/ui-flavour.test.mjs` | build exit 0; 7 of 7 pass |

Not run: `node --test scripts/ci/*.test.mjs` (the aggregator tests need `jq`, which this machine lacks; no CI script other than the unit table and the manifest changed).

## 6. Not verified

- The native window (WKWebView) and Safari itself; Windows; the Linux CI image.
- The real host with real zsh and bash (`ResolveLink` against a real disk, the real marks): the probe's host is the far end of T1-go and T2-go over a fixture tree. The seam scenario for #696 (step 6) is not written here.
- A screen reader's reading of the tooltip and the submenu (axe is clean).
- A path across the top edge of the viewport: the provider reads the whole logical line from the buffer, so it works; only the tooltip's place was not measured there.
- A pointer that rests on a path while the key goes down uses the window's key events; a window that does not give them (a native menu bar's shortcut that swallows Command) was not tried.

## 7. Dev tools

- `ui-next/shell/probes/terminal-filelinks.mjs`, `terminal-filelinks-probe.mjs`: the sections and controls of the probe (`node ui-next/shell/probes/terminal-filelinks-probe.mjs`; `SECTIONS=files-link` runs one; `task local:probes -- terminal-filelinks,terminal-controls-filelinks`).
- `ui-next/shell/probes/terminal-filelinks-controls.sh`: the controls whole (section 4).
- `terminal-host.mjs`: `ChannelTerminalResolveLink` over `options.tree`, `cd`, `files`, `short`, `many`, `bigline`, `hold`, and the faults `resolveAny`, `rowDirectoryIgnored` and `busyIdle`.

## 8. Backend catalog

Nothing new for the SDK or the host. TANGENTIAL (T7-resolve.md already says it): the host cannot say where a command ran, so a path an `ssh` printed can be resolved on the local disk after the command ends; the page's gate (decision 7) covers only while it runs.
