# T8-busy: #698 item 5 (B-106), the busy fact says why and counts the shell's children

Worktree `~/omniview/wt/t698-busy`, branch `fix/terminal-busy-counts-children`, stacked on PR #834 (`origin/fix/terminal-close-ladder-sigterm`, head `ec0514253`); when #834 merges: `git rebase --onto origin/main origin/fix/terminal-close-ladder-sigterm`.

## Goal

A `:stop`ped vim, a stopped job and a background job read `idle`: closing the tab asked nothing and ended them. Owner decision (#698): the host adds a child and job count; any live child of the shell (stopped or in the background) makes the close ask, as in VS Code. The producer states the fact (HOW-WE-WORK 11): the host says why, the page words it, the page's inference goes.

## What changed

- `types.go`: `Foreground` gains `Cause` (`BusyCause`: `idle`, `foreground`, `command`, `children`), `Jobs`, `Stopped`; bound through `task bindings` (`BusyCause`, three fields).
- `busy.go` (new): `session.holding()` is the one reading of the fact (it replaces three copies in `Busy`, `ChannelBusy`, `attachLive`, `whereAndWhat`): the pulled fact (foreground group against the shell's; the shell replaced by `exec` named by `replacedBy`), then the shell's marks (`withMarks`: `command`), then `withChildren`. Children: `newLineage(...).scanWith(shellLives, false, true)` from #834 (no second scan; the shell's identity is the lineage's: pid and spawn start time, not reaped), `jobGroups` (live process groups below the shell that are not its own; a zombie is not alive; stopped when every live process of the group is), `childrenFact` (a table that could not be read whole is never `idle`).
- `proctable_darwin.go`: `stateOf` gives a stop the letter `T`; `exited` in `proctable_darwin.go`, `proctable_other.go` (the table leaves zombies out there).
- Page: `feed.ts` `TerminalBusy` (cause, jobs, stopped), `execFeed.ts` `busyOf` (reads the cause; no cause or a bad count is `unknown`) and the deleted inference (`running` and the branch of `busy` that turned a start mark into busy), `state.ts` `closeQuestionOf` (the words).
- Fixtures: `terminal-host.mjs` says the cause and has `?busy=stopped|jobs|mixed`; probe section `close.children` and control `children-idle` (`terminal-probe.mjs`, unit `terminal-controls-close`, manifest).
- Tests of other files that read the old answer: `manager_test.go` (a background job is now `children`), `channel_marks_test.go` (the cause), `create_session_id_terminal_test.go` (a shell that has just started forks in its startup: the answer is awaited to be idle, never `unknown`).
- `docs/ui-next/status/T1-go.md` 2.3.

## Decisions

- The count is of **jobs** (process groups below the shell that are not its own), not of processes: a pipeline is one, and a process in the shell's own group (a command substitution, a subshell, what the integration scripts' prompt hooks fork) is never one, so nothing the integration starts transiently is counted. A daemon handed to init is not the shell's descendant and is not counted.
- Order of the causes: `foreground`, `command`, `children`.
- `exec`: the producer names the process at the shell's pid (`/proc/<pid>/comm`, macOS `p_comm`) and compares it with the base name of the file it started. `exec bash` inside zsh therefore reads `foreground` named `bash` (a new program holds the terminal): the close asks, never less.
- A builtin loop without the shell integration is still `idle`: nothing in the system tells it (no child, shell holds the foreground). With the integration it is `command`.

## Log
- 2026-11-29 worktree from the head of #834.
- 2026-11-29 red tests (real processes) committed; fix; race run of `backend/pkg/terminal/...` and `backend/pkg/plugin/exec/...` green at load 21.
- 2026-11-29 page, probe, bindings, docs; controls script `T8-busy/mutations.sh.txt`.

## Dev tools
- `docs/ui-next/status/T8-busy/mutations.sh.txt`: the negative controls (`go test -overlay`, both halves).
- `TestBusyHelperProcess` (in `busy_children_linux_test.go`): the test binary as a program that leaves a zombie in a group of its own.

## Backend catalog
None.

## Checks run (load average 12 to 27 on a shared box, other agents running)
- `go test -race -short` of `backend/pkg/terminal/...` and `backend/pkg/plugin/exec/...`: green. `-short -count=3` without race: green.
- Controls: `bash docs/ui-next/status/T8-busy/mutations.sh.txt`: 9 of 9, each caught by its own tests and undetected with them skipped (run in two batches after two declarations were corrected).
- golangci-lint v2.15.0 `--new-from-patch` against #834: 0 issues. `task check:fmt-check`: ok. `task check:bindings-check`: ok (`BusyCause`, `cause`, `jobs`, `stopped`). `GOOS=darwin go vet`: ok.
- tsc x3 (app, test, kit): clean. `pnpm lint`: 0 errors, 8 warnings (the same 8 as main). Terminal vitest (`ui-next/shell/panel/terminal`): 2880 of 2881; the one that fails, `flow.test.ts` hidden 10 MiB, times out under this load and passes alone (15 of 15).
- Probe `SECTIONS=close` in WebKit and Chromium (FONT_DELAY_MS=40): `close.children` passes in both; control `children-idle` detected by `close.children` and NOT DETECTED with that assertion dropped. **`close.focus` fails here, on the base too** (axe `aria-required-children (1): ._sessionList`, run on #834's head in a scratch worktree: the same line, Chromium): not this change's; the 22 assertions pass with `ASSERTION_OFF=close.focus`.
- Seam unit `terminal-core` (terminal, terminal-programs, terminal-reattach): PASS in WebKit and Chromium.
- Not green here: the kit's `verify` and the root `pnpm test` fail on timeouts in files this change does not touch (vocabulary, table counts, centreList time zones, fuzz tests) at load 18 to 20; the vocabulary guard (`eslint/vocabulary.test.mjs`) timed out at 5 s and was not seen to pass: CI is its answer.

## Not verified
- macOS (`proctable_darwin.go` and the `exec` check compile under `GOOS=darwin go vet`; they never ran on a Mac) and Windows (Busy says unknown/unsupported as before).
