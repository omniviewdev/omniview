# T7: a file link reveals the file and copies its path (#696 steps 5 and 6)

**Status: for review.** Worktree `~/omniview/wt/t696-openfile`, branch `feat/terminal-open-file-reveal`, on `origin/main` `47ced9efc` (the provider #823, the host's reveal #824 and the page's opener #829 are in). Not pushed as a PR.

## 1. What this is

The owner's decision for step 5: a click with the modifier on a file link, and Enter on its `Open link` item, REVEALS the file in the OS file manager and COPIES `path:line:col`. Nothing runs the file.

| File | What it is |
|---|---|
| `terminal/openFile.ts` | the default `openFile`: asks the session's own feed to reveal (the feed holds the capability) and copies, together; the copy never waits for the reveal. A refusal is a notice with the typed reason in words; no path is ever in a notice or on the console. |
| `terminal/TerminalSessions.ts`, `terminals.ts` | `openFile(file, origin)` on the registry, given by the window like `openExternal`: a future editor passes its own `openFile` and the terminal needs nothing else. `terminals.ts` makes the default. |
| `terminal/links/*`, `menu/*`, `TerminalBody.tsx` | the click and the menu call `sessions.openFile(file, { session, rowDirectory })`, never the binding. The tooltip and the menu say `Reveal in <Finder, Explorer or file manager> and copy path`. |
| `feed.ts`, `channel.ts`, `terminalChannel.ts`, `execFeed.ts`, `testing.ts` | `revealFile(rowDirectory, path)` -> `{ revealed, reason? }` on the feed and the channels (capability-bound `ChannelTerminalRevealFile`, #824). A feed that has none (a plugin's terminal) copies only. |
| `packages/omniviewdev-runtime/src/exec.ts` | re-exports the generated `ChannelTerminalRevealFile`. |

## 2. Decisions, with reasons

1. **The seam is `TerminalsOptions.openFile`**, the same way the window gives `openExternal`. `shell/registration.ts` is page-registration data with no actions, and the panel's `terminalMenu` extension is a menu, so neither fits an action a window takes over. The terminal calls the registry only; a control proves the body does not call the binding.
2. **The reveal goes through the session's feed and repeats the row directory the provider used** (`ResolvedFile.rowDirectory`, empty for "where the shell is now"): the host vouches for it itself, as for the resolve.
3. **The copy happens whether or not the reveal worked** and does not wait for it. A refusal says so after: `server-mode` reads "Copied path / Revealing files is not available in the browser."; `file-manager-timeout` says the file may still appear. Typed reasons: `server-mode`, `file-manager-timeout`, `outside`, `mismatch`, `not-found`, `unvouched`, `invalid`, `failed`, `unsupported`, and the page's own `ended`, `gone`, `unanswered`, `unreadable`.
4. **No path in a notice, an error log or the console.** One `warn` with no path if an `openFile` throws.
5. **No notices store -> silent**; a copy that fails is its own notice ("Couldn't copy the path").

## 3. Tests, red then green

The tests were written first and seen red by assertion (61 failed by their assertions against stubs; `openFile.test.ts`, `terminalsOpenFile.test.ts`, the feed and channel tests, the hook, the menu and `hookup.test.tsx`). The step went in as one commit with its tests (the red run was not committed separately).

| | sha | what |
|---|---|---|
| step 5 | `644cae028` | the page: tests, `openFile`, the registry, the hook, the menu, the probe and its controls |
| step 6 | `12a3f1e0c` | the seam scenario |

**The emulator of each test.** `terminalsOpenFile.test.ts`, `openFile.test.ts`, the feed and channel tests: no emulator. `links/useTerminalLinks.test.tsx`, `menu/*`, `hookup.test.tsx`: a FAKE emulator (its provider handler is called by the test). The probe `terminal-filelinks.mjs` runs REAL xterm in WebKit and Chromium against the fixture host (`terminal-host.mjs`, which answers the reveal call, or refuses it with `?reveal`). The seam runs the real host, real bash and real disk with real xterm.

## 4. Controls, run whole

`ui-next/shell/probes/terminal-filelinks-controls.sh` (repository root; `FIXTURE_DIST=<dir>` reuses a fixture build). Last run: **40 of 40 seen**, exit 0 (13 probe, 27 source). New in this step:

| half | control | seen by |
|---|---|---|
| probe | `files-reveal-dropped` (the page never asks the host to reveal) | `files.click` |
| probe | `files-refused-leaks` (the refusal notice names the file) | `files.refused` |
| probe | `files-clipboard-dropped` (existing; now also on the reveal click) | `files.click` |
| source | the terminal calls the reveal binding itself instead of `openFile` | `hookup.test.tsx` |
| source | the default copies nothing / drops the reveal call / says nothing of a refusal | `openFile.test.ts` |
| source | the window ignores the host's registered `openFile` | `terminalsOpenFile.test.ts` |

The seam scenario has no named controls: it sits in r6 (`terminal-find`), whose assertions have none; each assertion carries its own words and the premises are asserted (the host was asked about each refused path before the tooltip is called absent).

## 5. The seam scenario (step 6)

In `checkTerminalFindMenu` of `ui-next/plugins/e2e/seam.check.mjs` ("(3b) File links"), real host, real bash, real disk (`mktemp -d`, `src/a.go`, a link to `/etc/hostname`):

- with the modifier a path of the directory says `Reveal in file manager and copy path (ctrl + click)`, the REAL path and `line 12, column 3`;
- a missing path, a link out of the directory and `/etc/hostname` (outside the roots) are asked of the host and are no link;
- a plain click reveals and copies nothing; the modifier click makes ONE reveal call carrying the real path and the row directory, copies `path:12:3`, and (the server host answering `server-mode`) a notice says "Copied path" and that revealing is not available in the browser, holding no path;
- after `cd other` a name printed there is that directory's (`other/long_name_b.go`) and `src/a.go` is not a link.

The megabyte-line case is the probe's (`files-big`); in the seam it made the page too slow for the next section's menu click.

## 6. Commands and results

| command | result |
|---|---|
| tsc app, test, kit | exit 0 |
| `pnpm lint` | one fix after the run (`terminal-fixture.tsx` brace style), eslint on that file 0 errors; warnings are pre-existing |
| `pnpm exec vitest run ui-next/shell` | all terminal tests green; 7 timeouts of unrelated files under load (palette perf, panel fuzz, centre list, placement oracle, logs fuzz): not touched here |
| `node --test scripts/ci/seam-shards.test.mjs` | 35 pass (its slow-unit test now derives the logged seconds from the unit) |
| `node scripts/ci/probe-shards.mjs check` | ok (112 units, 61 control units, 510 controls) |
| probe `terminal-filelinks-probe.mjs`, both engines, 1440x900 and 1280x800 | PASS (22 assertions per viewport shown for Chromium; the run covers both engines) |
| controls script, whole | 36 of 36 seen |
| seam `terminal-find`, both engines, `SEAM_SHELL=/bin/bash` | pass, 69 s a phase |
| seam `terminal-core,terminal-integration`, both engines | pass |
| `pnpm run build` + `node --test scripts/ui-flavour.test.mjs` | build exit 0; 7 pass |

## 7. Not verified

- A real file manager: the seam host is a server build and answers `server-mode`; the reveal itself is #824's.
- macOS and Windows names (`Finder`, `Explorer`) are tested as words, not on those systems.
- A future editor's `openFile`: the registered seam is proven with a stand-in.

## 8. Review round (ReviewFileLinks on `da61514c5`, FIX FIRST; CodeRabbit's three threads)

1. The seam moves the shell (`cd other`) before the click and compares the reveal's directory ARGUMENT to the row's (parsed arguments). Planted (`rowDirectory: ''` in `TerminalBody`): red in both engines ("the reveal call carries the real path and, apart, the directory of the row"); clean: green.
2. The probe's click and keys sections `cd` first; controls `files-reveal-current-directory` and `...-keys` rewrite the reveal's directory on its way and are seen.
3. `hookup.test.tsx`: a command the shell proved ran in `/srv`; the host is asked with `/srv`, `openFile` gets `rowDirectory: '/srv'`; planted `''` is red (a source control).
4. Words for `timeout`, `no-directory`, `gone`, `denied`, `remote`, `special`, `loop`, `ambiguous`, `too-long`, `url` (from `linkresolve`'s `Reason`) and the page's `ended`, `terminal-gone`, `unanswered`, `unreadable`. The page's reveal reason for a gone terminal is now `terminal-gone` (the host's `gone` means the file).
5. CodeRabbit: no capability in the seam's diagnostics; the reveal's directory and path compared apart; `files-keys` waits for the reveal.
Also found while doing 1: Control stayed held while the check typed, which turned the typing into control characters; released before typing.
