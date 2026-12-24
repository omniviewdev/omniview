# T8-ladder: the close ladder (#698 item 3, epic #692)

Worktree `~/omniview/wt/t698-ladder`, branch `fix/terminal-close-ladder-sigterm`, from `origin/main` `520c64673`.

## Goal

Closing a terminal today is SIGHUP to the shell and the foreground group, SIGKILL at 1.5 s. Owner decision (#698): SIGHUP, SIGTERM at about 0.5 s, SIGKILL at 1.5 s, to the whole terminal, including a process that left the group (setsid, setpgid), and a 1,000-cycle leak test counting ptys.

## What changed

- `backend/pkg/terminal/ladder.go` (new): `ladder` runs the three steps on the manager's clock (`clock.go`), so a test decides where a step falls; `lineage` finds every process of a terminal from the system's process table (`proctable_linux.go` /proc; `proctable_darwin.go` sysctl `kern.proc.all`; `proctable_other.go` none, then the old shell-and-foreground signalling).
  A process of the terminal is: a member of the shell's session (the shell, its foreground program, its jobs, each in its own group, and a job handed to init), or a descendant of one (found through the parent pid: this is how a `setsid` child is found), or one seen at an earlier step that is still the same process (pid and start time). Each is signalled by pid and by its group, never the host's own group or pid. SIGHUP and SIGTERM are followed by SIGCONT so a stopped job receives them.
- The ladder does not end when the shell does: a job or a setsid child may outlive its shell and the kill still comes for it. It ends when nothing of the terminal is left (timers stopped) or after the kill.
- `manager.go` `hangup(term, grace)` builds the ladder; `HangupTerm = 500 ms` (`types.go`); `HangupGrace` stays 1.5 s.
- Tests that put the manager on the fake clock and have a shell that ignores the hangup now move the clock past the kill (`reattach_test.go` lease test, `channel_holder_test.go` lease test), and `clock.go` says the ladder is on the clock.

## Review round (ReviewLadder: FIX FIRST), all fixed

1. The real-process test compared the raw signal log and failed 5 of 5 without `-race` (the kernel hangs up the foreground group when the shell exits, so HUP came twice): it now compares the log with a HUP that came twice in a row as one, and a Cleanup moves the clock past the kill and kills the recorded `sleep` pid. Three `sleep 60020` leftovers of earlier runs were checked (their environment `PWD` was this test's temp directory) and killed by exact pid.
2. Every process got each signal twice (group and pid): a process is now signalled by its group, and by its pid only when its group is not signalled (unit test `TestALineageSignalsTheSessionAndTheTree...`, control `signalled-twice`). Not visible in the real-process test: bash coalesces two pending TERMs into one trap run.
3. macOS session: XNU leaves `e_sess` empty. `proctable_darwin.go` now keys the session by the controlling terminal's device (`e_tdev`), which every process of a session has and one that called `setsid` has not. Compiles for darwin only; see Not verified.
4. The ladder's closures captured the session (its ring stayed in memory): they capture `cmd`, `master`, `exited`, `cancel` only; `signalForeground` and `owns` are now functions of those.
5. `Shutdown` waits for the ladders (`awaitLadders`, bounded by `closeWait`): `TestShutdownWaitsForTheLadderAndEndsWhatOutlivesItsShell`, control `shutdown-does-not-wait`.
6. A daemon that left every group still holds the terminal's pts: on Linux every process of the user (not the host) that has the slave (`/dev/pts/N`, from `TIOCGPTN` on the master) as a descriptor is the terminal's (`ptyHolders`, `/proc/*/fd`). `TestTheCloseLadderKillsADaemonThatLeftEveryGroupButStillHoldsTheTerminal`, control `no-holder-scan`. macOS: not done, see below.
7. Pid reuse: the session is forgotten when a refresh finds no member; the shell's start time is taken at the spawn (`session.shellStart`) and the shell is the shell only with it; before each signal a listed process is looked at again (`startOf`) and signalled only if its start time is still the listed one. Controls `session-trusted-when-empty`, `shell-start-ignored`, `no-identity-recheck`. The old control `tree-walked-from-a-reaped-shell` is gone: the start time now protects a reaped shell's pid even without the liveness flag.
- Noted: the reviewer's planted "remove SIGCONT" survived, because the kernel sends HUP and CONT to an orphaned stopped group itself; the SIGCONT after HUP/TERM is for a stopped job in a group that is not orphaned, and no test here proves it.

## Review round 2 (ReviewLadder: FIX FIRST again), all fixed

1. Holders are named by the device their descriptor leads to (`st_dev` and `st_rdev` of a stat of `/proc/<pid>/fd/<n>`, against the slave's own, from `TIOCGPTPEER` or the path in this namespace), never by the link text: a same-user process in another devpts instance (rootless podman, toolbox, flatpak) can hold a `/dev/pts/17` of its own. Real repro as a test (`unshare -rm` with a new devpts, python3; skipped where the machine cannot do it) and a fake-`/proc` unit test that runs everywhere.
2. A holder counts only if it has no controlling terminal or this terminal's (`tty_nr` of its stat, compared with the slave's number): another terminal's shell, or a watcher in its group, that holds this pts is left alone. Test with two real terminals, B holding A's pts by a descriptor and by a `cat` in its group: B's shell lives.
3. The session key is matched only while the shell lives; after that the ladder relies on what it found while the shell lived, with the identity checks. A fake-table test (a terminal B that takes the key after A's shell is gone) sends nothing to B. On macOS a double-forked job without `setsid` keeps its controlling terminal and is found by `e_tdev` at the HUP step.
4. The owner's numbers are pinned as literals: right after the close begins the two armed fake-clock timers are due at 500 ms and 1,500 ms (`TestTheCloseLadderIsDueAt...`); the planted `HangupTerm` 1.4 s, `HangupGrace` 1 s and `hangup(HangupTerm, HangupTerm)` are each detected.
- The controls count is 27 (it said 16, 14, 21, then 20 before CodeRabbit round added seven: the script is the truth), with controls for 1 to 4.

## Limits (stated, not hidden)

- macOS holds-the-pts scan is not written: it needs `proc_pidinfo(PROC_PIDLISTFDS)`, which the host's pure-Go build (`CGO_ENABLED=0`) cannot call. On macOS a daemon that left its session and its tree before the close is not found.
- A process that holds the terminal's pts and is another user's is not signalled (it could not be); nor is one in another devpts instance, nor another terminal's own process.
- The 1.5 s kill now also reaches a job the user started with `nohup` or `disown` and left in the terminal's session, or that holds the pts: by the owner's decision.

## Exit test (Linux, this machine)

Pull request: https://github.com/omniviewdev/omniview/pull/834 (its body has the red and green shas, the commands and the results of every round).

- `go test -race -count=1 -timeout 40m ./backend/pkg/terminal/... ./backend/pkg/plugin/exec/...`: ok (terminal 815 s, exec 70 s) at round 2; re-run at the head of the pull request, see its body.
- `go test -count=3 -timeout 60m ./backend/pkg/terminal/` (no race): ok.
- `bash docs/ui-next/status/T8-ladder/mutations.sh.txt`: every control detected by a test it names; the script's status is nonzero otherwise.
- `golangci-lint` v2.15.0 on the diff against `origin/main` (built with Go 1.27): 0 issues. `GOOS=darwin go vet ./backend/pkg/terminal`: clean.
- `env -i HOME=$HOME PATH=<go1.27.4>:... LD_LIBRARY_PATH=/tmp/c-libs/ex/usr/lib/x86_64-linux-gnu SEAM_SHELL=/bin/bash task local:seam -- terminal-core`: exit 0, PASS in webkit and chromium.

## Controls, both halves (AGENTS rule 28; the method of #838)

`bash docs/ui-next/status/T8-ladder/mutations.sh.txt` (51 controls; Linux, go1.27.4, `go test -short` on the whole package, as CI runs it). (a) = the named tests fail by their assertion and nothing undeclared fails (a co-guard is declared as the 6th member of a control). (b) = with the named tests and the co-guards skipped (`go test -skip`) the package passes: the fault goes undetected. A build failure, panic, race or timeout is refused, a run killed by a signal is inconclusive, a control whose named tests do not fail is vacuous, and the script's status is nonzero otherwise. Each invocation has its own scratch directory. Run in several parts with `ONLY=` (the tool's time limit; load average 5 to 25); every one of the 46 ended `OK`; the last parts re-ran the controls whose declarations or faults were corrected, and one test hook (`ladder.queued`) was added after the first part, which the controls it touches re-ran on.

Six tests of the package fail by themselves on main with no fault in and are skipped in every run: the two of #838, the two of `channel_marks_test.go` (`TestAReplayGivesTheSameMarksAtTheSameOffsets` 6 of 400 runs, `TestTheRecordIsReadByItsCapabilityWithOffsetsExitStatusDirectoryAndTimes` 3 of 400, `-short -count=400`, clean worktree of `origin/main` `875f4da2a`) `TestAnEmptyLineAndACtrlCAtThePromptMakeNoCommand` (1 of 30 on origin/main and 1 of 30 here, 20 s, "no prompt after Ctrl-C") and `TestAnAttachDoesNotAnswerWhileAReadItsReplayHoldsIsOnItsWayToTheSink` (2 of 1,200 on origin/main, 0 of 1,200 here; the replay is "A" and not "A\r\n"). They are not fixed here.

Co-guards are counted in the fourth column (a co-guard is allowed to fail, never required to).

| Control | Named test(s) that went red | Co-guards that also went red | (a) | (b) |
|---|---|---|---|---|
| `no-terminate-step` | `TestTheCloseLadderHangsUpAtOnceTerminatesAtHalfASecondAndKillsAtTheGrace`, `TestTheLadderSendsHangupAtOnceTerminateAtItsInstantAndKillAtTheGraceAndNotBefore` | 4 | red | pass |
| `kill-at-the-term-instant` | `TestTheLadderSendsHangupAtOnceTerminateAtItsInstantAndKillAtTheGraceAndNotBefore` | 5 | red | pass |
| `ladder-stops-with-the-shell` | `TestTheCloseLadderKillsAChildThatLeftTheSessionWithSetsidAfterItsShellIsGone`, `TestALadderWhoseShellEndedWithNothingLeftStopsItsTimersAndSendsNothingMore`, `TestALadderWhoseShellEndedWithAProcessLeftStillTerminatesAndKillsIt` | 6 | red | pass |
| `no-session-scan` | `TestALineageSignalsTheSessionAndTheTreeAndByGroupAndNothingElse`, `TestALineageAfterItsShellIsReapedKeepsWhatItSawAndNeverATakenPid`, `TestALineageNeverSignalsATerminalThatTookTheSessionKeyAfterItsShellWasGone`, `TestALineageOnAStableSessionKeyFindsAProcessThatForkedIntoTheSessionAfterItsShellWasGone` | 3 | red | pass |
| `reused-pid-trusted` | `TestALineageAfterItsShellIsReapedKeepsWhatItSawAndNeverATakenPid` | - | red | pass |
| `shell-start-ignored` | `TestALineageDoesNotTakeAProcessThatHasTheShellsPidButNotItsStartTime` | 1 | red | pass |
| `signalled-twice` | `TestALineageSignalsTheSessionAndTheTreeAndByGroupAndNothingElse` | 12 | red | pass |
| `no-identity-recheck` | `TestALineageDoesNotSignalAProcessThatWasReplacedAfterTheTableWasRead` | 1 | red | pass |
| `session-trusted-when-empty` | `TestALineageForgetsItsSessionWhenNothingOfItIsLeft` | 1 | red | pass |
| `no-holder-scan` | `TestTheCloseLadderKillsADaemonThatLeftEveryGroupButStillHoldsTheTerminal`, `TestALineageTakesAProcessThatHoldsTheTerminalForItsOwn` | 5 | red | pass |
| `shutdown-does-not-wait` | `TestShutdownWaitsForTheLadderAndEndsWhatOutlivesItsShell` | 1 | red | pass |
| `no-descendants` | `TestTheCloseLadderKillsAChildThatLeftTheSessionWithSetsidAfterItsShellIsGone` | 3 | red | pass |
| `no-group-kill` | `TestALineageSignalsTheSessionAndTheTreeAndByGroupAndNothingElse`, `TestALineageAfterItsShellIsReapedKeepsWhatItSawAndNeverATakenPid`, `TestALineageDoesNotSignalAProcessThatWasReplacedAfterTheTableWasRead`, `TestALineageTakesAProcessThatHoldsTheTerminalForItsOwn`, `TestALineageNeverSignalsATerminalThatTookTheSessionKeyAfterItsShellWasGone`, `TestALineageTakesAHolderThatHasNoTerminalOrThisOnesAndNotAnotherTerminalsShell`, `TestALineageOnAStableSessionKeyFindsAProcessThatForkedIntoTheSessionAfterItsShellWasGone`, `TestALineageLooksAtEachProcessRightBeforeItsOwnSignal`, `TestALineageDoesNotSignalTheGroupOfAHolderThatIsNotInTheTerminalsSession`, `TestALineageLeavesOutTheGroupThatWasSignalledAlready` | 3 | red | pass |
| `master-never-closed` | `TestAThousandOpenAndCloseCyclesLeaveNoPtyNoGoroutineNoTimerAndNoProcess` | 2 | red | pass |
| `holders-by-device-number-only` | `TestScanHoldersComparesTheDeviceAndNotTheTextOfTheLink` | - | red | pass |
| `holder-of-another-terminal-taken` | `TestTheCloseLadderNeverEndsAnotherTerminalsShellThatHoldsThisTerminalsPts`, `TestALineageTakesAHolderThatHasNoTerminalOrThisOnesAndNotAnotherTerminalsShell` | - | red | pass |
| `session-key-kept-after-the-shell` | `TestALineageNeverSignalsATerminalThatTookTheSessionKeyAfterItsShellWasGone` | - | red | pass |
| `term-at-1400ms` | `TestTheCloseLadderIsDueAtHalfASecondAndAtOneAndAHalfAndNotAtAnythingElse` | - | red | pass |
| `grace-at-1s` | `TestTheCloseLadderIsDueAtHalfASecondAndAtOneAndAHalfAndNotAtAnythingElse` | - | red | pass |
| `kill-at-the-term-instant-in-hangup` | `TestTheCloseLadderIsDueAtHalfASecondAndAtOneAndAHalfAndNotAtAnythingElse` | 3 | red | pass |
| `rungs-not-ordered` | `TestALadderDeliversTheTerminateOnlyAfterTheHangupIsDelivered` | 1 | red | pass |
| `unreadable-table-is-empty` | `TestALineageThatCannotReadTheTableIsNotEmpty` | 1 | red | pass |
| `group-of-a-holder-signalled` | `TestALineageSignalsTheSessionAndTheTreeAndByGroupAndNothingElse`, `TestALineageTakesAProcessThatHoldsTheTerminalForItsOwn`, `TestALineageDoesNotSignalTheGroupOfAHolderThatIsNotInTheTerminalsSession` | 3 | red | pass |
| `identity-looked-at-once` | `TestALineageLooksAtEachProcessRightBeforeItsOwnSignal` | - | red | pass |
| `session-id-reused-trusted` | `TestALineageForgetsASessionWhoseLeaderPidHasComeBackAsAStrangersLeader` | 1 | red | pass |
| `partial-table-forgets-what-it-saw` | `TestAPartialTableDoesNotMakeTheLineageForgetWhatItSaw` | 1 | red | pass |
| `failed-session-listing-is-complete` | `TestAFailedSessionListingIsNotAnEmptySession` | 1 | red | pass |
| `stable-session-ignored` | `TestALineageOnAStableSessionKeyFindsAProcessThatForkedIntoTheSessionAfterItsShellWasGone` | 2 | red | pass |
| `ladder-book-not-read` | `TestShutdownWaitsForALadderWhoseSessionHasLeftTheTable` | 1 | red | pass |
| `negative-tty-row-dropped` | `TestAStatRowWhoseTtyNumberIsNegativeIsStillRead` | - | red | pass |
| `kill-overtakes-the-terminate` | `TestALadderDeliversTheTerminateBeforeTheKillWhenBothWaitForALateHangup` | - | red | pass |
| `observer-stops-without-the-delivery-lock` | `TestALadderThatIsDoneWaitsForTheStepThatIsBeingDelivered` | - | red | pass |
| `unsupported-listing-keeps-the-ladder` | `TestALineageWhereProcessesCannotBeListedIsEmptyWhenTheShellHasEnded` | - | red | pass |
| `snapshot-forgets-its-session` | `TestASnapshotKeepsTheSessionItWasJudgedBy` | 12 | red | pass |
| `zombie-in-the-table` | `TestTheProcessTableLeavesOutAProcessThatHasExitedAndIsNotReaped` | - | red | pass |
| `stale-scan-commits` | `TestAScanThatReadTheTableFirstAndCommitsLastDoesNotTakeBackWhatANewerScanFound` | - | red | pass |
| `partial-table-is-empty` | `TestAPartialTableIsSignalledForWhatItShowsAndNeverSaysTheTerminalIsEmpty` | - | red | pass |
| `partial-table-without-the-shell-needs-no-fallback` | `TestAPartialTableIsSignalledForWhatItShowsAndNeverSaysTheTerminalIsEmpty` | - | red | pass |
| `fallback-does-not-continue` | `TestTheFallbackContinuesAfterHangupAndTerminateAndNotAfterTheKill` | - | red | pass |
| `foreign-unreadable-row-makes-the-table-partial` | `TestTheProcessTableIsIncompleteWhenARowCannotBeRead` | - | red | pass |
| `own-unreadable-row-leaves-the-table-whole` | `TestTheProcessTableIsIncompleteWhenARowCannotBeRead` | - | red | pass |
| `hangup-after-the-table` | `TestTheHangupIsDeliveredBeforeTheTableIsRead` | - | red | pass |
| `hung-up-group-signalled-again` | `TestALineageLeavesOutTheGroupThatWasSignalledAlready` | - | red | pass |
| `holders-looked-at-always` | `TestALineageDoesNotLookAtTheHoldersWhenItIsNotAskedTo` | - | red | pass |
| `slave-closed-never-reported` | `TestThePtyMasterSaysWhenNoProcessHoldsTheSlave` | - | red | pass |
| `denied-row-makes-the-table-partial` | `TestTheProcessTableSkipsARowThatIsDeniedAndStaysWhole` | - | red | pass |
| `quick-scan-reads-the-table` | `TestAQuickScanReadsTheShellsTreeAndWhatWasSeenAndNotTheWholeTable` | 1 | red | pass |
| `tree-misses-the-children` | `TestTheTreeOfAShellIsTheShellItsJobsAndTheirChildren` | - | red | pass |
| `quick-look-skips-the-session` | `TestTheCloseLadderKillsAJobThatWasOrphanedBeforeTheCloseAndHoldsNoDescriptorOfTheTerminal`, `TestAnEmptyQuickLookIsNotTheEndWhileAProcessOfTheSessionLives` | - | red | pass |

## Package time and close latency (round 6)

- Time from the start of a close to the hangup reaching a program that traps it (a bash script in a real terminal, 7 closes): before this round (`60ee284b2`) median 65 ms (55 to 78 ms), after median 3.7 ms (max 6.3 ms): the hangup is sent to the shell and its foreground group at once, after a look at the shell's own tree (a few rows), and not after a read of the whole table (one read of it: 16 to 21 ms here, with load).
- CPU of `TestALateCreditOfAClosedSession...` (2,000 shell closes), `user + sys`, same machine, bash `time`: main 4.2 s (wall 2.7 to 3.0 s); `60ee284b2` 80 to 98 s (wall 19 s); `ec0514253` 8.7 to 9.3 s (wall 4.4 to 4.8 s); this head 13 to 15 s (wall 7 to 8 s). The difference between the last two is the end-of-close look at the session (a `getsid` for each pid `/proc` names: about 2 to 3 ms a close), which is what finds a job orphaned before the close; a whole-table read there instead cost 52 s of CPU (wall 17 to 19 s) and was not kept.
- Package (no `-short`, `-count=1`), load average 15: no race 204 s; with `-race` 310 s (package and `plugin/exec` together 323 s). Before this round: about 1,200 to 2,000 s without race for `-count=3` (400 to 700 s per run) and 800 s with race.
- How: the hangup goes first; the steps that need the process table read, for the first hangup and for the end-of-close check, only the shell's descendants through the kernel's list of children (`/proc/<pid>/task/<tid>/children`), what was seen before and what holds the pts; the terminate and the kill read the whole table; the look at who holds the pts begins with one system call (`poll` on the master: a hangup says nothing holds the slave) and reads the descriptors only when something does; and it is left out of the first hangup while the shell lives. Limit, stated (corrected in round 7): a process that left the session (`setsid`) and is no descendant of the shell, holds no descriptor of the terminal and was not seen before is not found by any step; that was true of every version. A job orphaned before the close (`( (cmd &) )`) is in the shell's session and is found: on Linux the session is matched after the shell is gone (its id is not reused while a member lives) and the end-of-close look lists the session by `getsid` (one system call per pid, no row read) before the ladder may stop.

## hidepid=1

A real proc mount was exercised by hand: `unshare -rmpf sh -c 'mount -t proc -o hidepid=1 proc /proc && /tmp/new.test -test.run "TestTheCloseLadder|TestShutdown|TestTheProcessTable|TestTheTree|TestAThousand|TestTheHangup"'`: all passed, including the background job, the `setsid` child and the daemon holding the pts (the 1,000-cycle test took 1.6 s there). Not proven: that the kernel applied hidepid (it does not show the option in `/proc/mounts` in that namespace), and the denial of another user's rows, because the namespace has one user (`newuidmap` is not installed, so no second uid can be mapped). That part is tested with a parameter (`readTable(root, uid)`) and with a directory the test user cannot enter (EACCES; skipped as root).

## Not verified

- macOS: nothing of this ran there (the reviewer's macOS list: `go test -race -count=3` of the package; the real-process and leak tests need a macOS twin; HOW-WE-WORK section 18 with a `yes` child holding unread output; that `kern.proc.all` gives the same `e_tdev` (the session key used here; `e_sess` is empty on XNU) to every member of a session, and no controlling terminal (-1) to a process after `setsid`, and that it stays on the processes that did not call `setsid` (a double-forked job); that start times differ for a reused pid; the seam `terminal-core` with zsh). `proctable_darwin.go` compiles (`GOOS=darwin go vet`), no more. What must be run on macOS: (1) `go test -race -count=3 ./backend/pkg/terminal/` for `TestTheLadder*`, `TestALineage*`, `TestALadder*` (platform-free) and a macOS twin of the three real-process tests in `close_ladder_linux_test.go` and the leak test (they are `//go:build linux`; the /dev/ptmx count is `lsof`/`/dev/fd`-based there); (2) the claim of HOW-WE-WORK section 18: a process cannot finish exiting while its tty holds unread output: close a terminal with a SIGHUP-ignoring `yes` child under flow control and check it is gone within the grace plus `closeWait`; (3) that `sysctl kern.proc.all` reports the same session record (`e_sess`) for every member of a session, and a start time that does not repeat for a reused pid; (4) the seam `terminal-core` with zsh.
- Windows: the file is `!windows`.
- Controls removed assertion by assertion (the second half of HOW-WE-WORK section 5): each control trips its named tests (the script checks it); the same fault was not run with each assertion removed, one by one.

## Dev tools

- `docs/ui-next/status/T8-ladder/mutations.sh.txt`: the negative controls (`go test -overlay`, scratch copy, worktree untouched); `bash ... [name ...]`.
- `golangci-lint` v2.15.0 built with the repo's Go 1.27 toolchain into `~/go/bin-go127` (the one on PATH is built with Go 1.26 and refuses the repo's config).
- `/tmp/c-libs/ex`: libbacktrace0 and libgstreamer-plugins-bad1.0-0 extracted with `dpkg -x` for the WebKit of the seam.

## Backend catalog

Item 3 of #698; `prior-art.md` mechanism 1 (Gemini `kern.tty.ptmx_max`). A process that left its tree before the close (a real daemon) is not found: that needs a subreaper or a cgroup (Linux) and has no macOS equivalent.
