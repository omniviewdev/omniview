# T8 (#698 item 24): the negative controls re-run, each with its named assertion removed

Branch `test/terminal-controls-rerun`, on `origin/main` `47ced9efc`. Part of #698, epic #692. AGENTS rule 28.

## What was asked

Run each control of `T2-go/mutations.sh.txt` (39) and of #690 (`B113/mutate.py.txt`, 11 in the file) in two halves and show that the fault goes undetected when the named assertion is removed: **(a)** the fault is in and the named test fails by its assertion; **(b)** the fault is in, the named test (and any declared co-guard) is skipped, and the package passes whole. Make both scripts run on Linux and on macOS. Refresh what went stale.

## Result

Both scripts run whole on Linux and exit 0 (`bash docs/ui-next/status/T2-go/mutations.sh.txt`: 39 controls, every one caught by its own tests and undetected without them; `python3 docs/ui-next/status/B113/mutate.py.txt`: 11 controls, same). `git status` after the runs shows only the three files this change edits (the faults live in scratch copies built with `go test -overlay`; nothing is put into the tree, so nothing has to be put back).

## What changed in the scripts

- **Portable.** `sed -i ''` (BSD only) became `sed -e ... < file > scratch` (the same on GNU and BSD sed); the faults are still scratch copies under `go test -overlay`. `mutate.py` was already portable (a string replace).
- **Both halves, on the whole package.** The old scripts ran only the named tests (`-run`), so a second test that caught the same fault was never seen. Now (a) runs the whole package: the named tests must fail, nothing else may fail unless the control **declares** it as a co-guard (the 6th member in `mutations.sh`, the 5th in `mutate.py`; the co-guard rule of #821, `T6-panes-focus/controls.sh.txt`), and the failure must be an assertion (a build failure, panic, data race or timeout is refused). (b) re-runs with `go test -skip` on the named tests and the declared co-guards; the package must pass.
- **`go test -short`, as CI runs it (AGENTS 40).** The flood tests skip; two controls whose named test is one of them (`detach-does-not-hold-the-flow`, `ring-smaller-than-the-credit-window`) run with `FULL=1` (no `-short`).
- **A run that something outside it killed is run again** (exit 128+signal, up to 4 times). On this box `go test ./backend/pkg/terminal/` was killed (exit 137 and 143, after 10 to 40 s) in a shell of the harness, with no fault in; compiled and run under `setsid` it passed. Cause not found (another agent on a box at load 11 to 30 is possible: `ps` showed another `go test -count=3 ./backend/pkg/terminal/` running); the retry is the guard.
- **A control that does not pass is run once more** (`mutations.sh`): a test that waits on a shell (`TestMarksThatEndedInsideAGapAreNotSentAfterIt`, "the shell wrote it all with the page asleep") failed once in a full run at load 20 and passed 300 of 300 alone, with and without the fault.
- **Two tests that fail by themselves on `main` are skipped in every run** (`FLAKY` in `mutations.sh`): `TestAStormOfStreamsKeepsTheProtocolCountsEveryByteOnceAndLeavesNothing` fails 1 run in 300 under `-short` with no fault (`channel_wire_test.go:533`, "page N: no more applied frames than inputs"; seen at `-count=300` on the clean worktree), and `TestTwoHundredStartsAndKillsLeaveNoDirectoryNoProcessAndNoDescriptor/bash` failed at load 30 with `the integration is "unconfirmed"` (`integration_lifecycle_test.go:298`). They are **not fixed here**: a flaky test of the host is its own item (the first may be a race in the page protocol or in the test; read nothing more into it).
- `-timeout 900s` (was 150 s): with `tombstone-never-kept` and `a-tombstone-lives-for-no-time` the tests that wait on a tombstone wait 30 s each, and the package takes more than 300 s.
- One test edit: `reattach_input_test.go:35` `assert.Equal` became `require.Equal`. With `release-ends-a-keyed-terminal` the assertion failed and the next line indexed an empty list (`panic: index out of range`), which hid every other test; a control must fail by an assertion, not a panic.

## What had gone stale

- `tombstone-never-kept` (the triage's "no longer matches"): the guard is now `if (s.pageKey == "" && s.channel == nil) || end.Reason == EndClosed {` (`reattach.go:610`, the channel terminals of #693 keep a tombstone too). The control's intent is kept; the text it changes is refreshed.
- `the-policy-allows-attach-terminal` (the triage's "needs a re-check"): still applies. The line `exec.ServiceWrapper.AttachTerminal ... "decision": "deny"` is in `internal/auditgate/policy.json:77`; flipping it to allow turns `TestDangerousMethodsStayDenied` (`main_audit_policy_test.go:207`) red, and with that test skipped the root package passes.
- `B113/mutate.py.txt`: `WRITE` is now `if held := c.sessionIndex[session.ID]; c.idHeldLocked(session.ID) {` (the id is also held by a channel terminal now); `GUARD_HEAD` is now `if heldByAnother(record, recorded, output.pluginID, channelHeld) {` (the one rule `sessionClosed` shares). The two frame-guard faults keep their intent in the new form (`channelHeld || (recorded && ...)`, so that `channelHeld` stays used and the file builds).
- The eleventh control of #690 (the close-state change without the owner re-check, `ended_session.go`) was only in the log of `B113.md`; it is now in `mutate.py.txt`.
- **No control was dropped**: the code of every one still exists.

## Co-guards (a control that failed (b) as first written)

Since the controls were written the code gained guards (the channel terminals of #693, and tests added after the controls). Every control that failed half (b) because other tests also catch the same fault got those tests **declared** as co-guards instead of a narrower fault: the fault is the one the control was written for, and a second test catching it is the better outcome. The ones with a long list are the faults at the centre of the host: `tombstone-never-kept` (16 co-guards), `a-tombstone-lives-for-no-time` (15), `release-ends-a-keyed-terminal` (19). A co-guard is allowed to fail, never required to.

In `B113`, `no-frame-guard`, `frame-guard-only-for-terminals` and `frame-guard-drops-the-sessions-own-frames` named two or three tests that no longer catch the fault: since the close-state change re-checks the owner (`sessionClosed`, the eleventh control), the CLOSE of a refused session no longer reaches the other record without the frame guard, so `TestCreateSessionRefusesAnIDThatAnotherPluginTookWhileThisOneAnswered` and `TestAPluginSessionThatAnswersTheIDOfATerminalMadeMeanwhileIsRefusedAndClosed` pass with the guard gone. The test of the guard itself, `TestAFrameOfAPluginThatNamesTheIDOfAnotherSessionIsNotDelivered`, is the named one.

## Table: T2-go (39 controls; Linux, go1.27.4, `-short` unless FULL)

(a) = the named tests fail by assertion and nothing undeclared fails. (b) = with the named tests and the co-guards skipped, the package passes. Every row passed both.

| Control | Named test(s) that went red | Co-guards that also went red | (a) | (b) |
|---|---|---|---|---|
| `lease-generation-ignored` | `TestTheExpiryOfALeaseThatWasEndedDoesNothingEvenWhenTheTerminalWasDetachedAgain` | - | red | pass |
| `attach-leaves-the-terminal-detached` | `TestAnAttachBeforeTheLeaseEndsKeepsTheTerminalAndTheNextDetachStartsANewLease` | 6 | red | pass |
| `detach-does-not-hold-the-flow` (FULL, no -short) | `TestADetachedTerminalHoldsItsFloodTheChildBlocksAndTheHostBuffersNothing` | 3 | red | pass |
| `attach-does-not-restart-the-flow` | `TestAnAttachHandsOverWhatTheTerminalWroteMeanwhileAndWhatItWritesNext` | 3 | red | pass |
| `offsets-off-by-one` | `TestTheOutputOfATerminalWithAPageKeyCarriesItsOffsetAndAnyOthersDoesNot` | 5 | red | pass |
| `replay-ignores-from-offset` | `TestTheRingReplaysFromTheOffsetThePageHasWhenTheHostStillHasIt` | 10 | red | pass |
| `ring-front-not-at-a-boundary` | `TestTheRingStartsAtABoundaryAlsoWhenATitleIsLongerThanAChunk` | - | red | pass |
| `size-never-logged` | `TestAnAttachSaysTheSizeTheTerminalHasNowAndTheSizeTheReplayStartedAt` | - | red | pass |
| `tombstone-never-kept` | `TestATerminalThatEndsWhileNoPageIsAttachedLeavesItsEndAndItsOutputForThePageThatComesBack` | 16 | red | pass |
| `key-not-checked` | `TestOnlyTheKeyOrTheOwningWindowAttachesAndNothingListsAnotherPagesTerminals` | 4 | red | pass |
| `empty-key-opens-a-terminal-without-one` | `TestATerminalWithoutAPageKeyCannotBeAttachedOrDetached` | - | red | pass |
| `lease-timer-outlives-the-terminal` | `TestAfterEverythingSettlesNoProcessNoSessionNoTimerNoGoroutineAndNoDescriptorIsLeft`, `TestTheHostQuittingEndsTheDetachedTerminalsToo` | - | red | pass |
| `release-ends-a-keyed-terminal` | `TestAWindowGoingAwayDetachesATerminalWithAPageKeyAndEndsAnyOther` | 19 | red | pass |
| `detach-keeps-the-owner` | `TestOnlyTheKeyOrTheOwningWindowAttachesAndNothingListsAnotherPagesTerminals` | 4 | red | pass |
| `credit-source-forgotten-at-attach` | `TestAHeldFlowStaysPausedWhateverCreditComesAndARestartOrAReleaseLetsItGo` | - | red | pass |
| `ring-smaller-than-the-credit-window` (FULL, no -short) | `TestAReloadUnderAFloodReattachesByteExactByOffset` | - | red | pass |
| `owner-checked-by-type-only` | `TestAnOwnerThatCannotBeComparedIsRefusedByEveryCallThatTakesOne` | - | red | pass |
| `keyed-output-on-the-old-event` | `TestTheOutputEventOfATerminalWithAPageKeyCarriesItsOffsetAndAnyOthersDoesNot` | 4 | red | pass |
| `a-failed-create-never-closes-its-terminal` | `TestAWindowRetiredBetweenTheStartAndTheAnswerOfACreateEndsItsKeyedTerminal` | - | red | pass |
| `a-failed-create-closes-what-another-window-took-over` | `TestAFailedCreateDoesNotEndATerminalAnotherWindowTookOver` | - | red | pass |
| `an-attach-to-a-retired-window-stays-attached` | `TestAWindowRetiredBetweenTheTakeOverAndTheAnswerOfAnAttachLeavesTheTerminalDetached` | - | red | pass |
| `detach-by-a-displaced-page-allowed` | `TestAPageThatWasDisplacedCannotDetachTheTerminalThePageThatTookOverOwns` | - | red | pass |
| `the-reader-does-not-hold-up-an-attach` | `TestAnAttachDoesNotAnswerWhileAReadItsReplayHoldsIsOnItsWayToTheSink` | - | red | pass |
| `a-takeover-does-not-tell-the-page-that-held-it` | `TestAPageIsToldWhenItsTerminalIsTakenOverOrDetachedAndWhichAttachmentItWas` | - | red | pass |
| `a-window-retirement-does-not-tell-the-page` | `TestAPageIsToldWhenItsTerminalIsTakenOverOrDetachedAndWhichAttachmentItWas` | - | red | pass |
| `a-detach-does-not-tell-the-page` | `TestAPageIsToldWhenItsTerminalIsTakenOverOrDetachedAndWhichAttachmentItWas` | - | red | pass |
| `the-attachment-is-not-counted` | `TestAPageIsToldWhenItsTerminalIsTakenOverOrDetachedAndWhichAttachmentItWas` | 1 | red | pass |
| `the-tombstone-timer-is-never-armed` | `TestTombstonesThatExpiredAreFreedByATimerAndTheTimerStopsWithTheManager` | 1 | red | pass |
| `the-shutdown-leaves-the-tombstone-timer` | `TestTombstonesThatExpiredAreFreedByATimerAndTheTimerStopsWithTheManager` | - | red | pass |
| `the-policy-allows-attach-terminal` | `TestDangerousMethodsStayDenied` | - | red | pass |
| `a-failed-create-ends-a-terminal-another-window-attached-and-released` | `TestTheCleanupOfAFailedCreateEndsATerminalNobodyAttachedAndLeavesOneAnotherWindowAttachedAndDetached` | - | red | pass |
| `the-input-sequence-is-always-one` | `TestAnAttachAndAListSayWhichInputSequenceNumberTheTerminalTakesNext` | 2 | red | pass |
| `an-attach-does-not-say-the-input-sequence` | `TestAnAttachAndAListSayWhichInputSequenceNumberTheTerminalTakesNext` | - | red | pass |
| `the-resize-is-never-applied` | `TestResizeAppliesInOrderAndRefusesWhatIsNotASize` | 2 | red | pass |
| `a-size-of-zero-is-a-size` | `TestResizeAppliesInOrderAndRefusesWhatIsNotASize` | 2 | red | pass |
| `the-tombstone-timer-waits-twice-as-long` | `TestTombstonesThatExpiredAreFreedByATimerAndTheTimerStopsWithTheManager` | 1 | red | pass |
| `a-tombstone-lives-for-no-time` | `TestTombstonesThatExpiredAreFreedByATimerAndTheTimerStopsWithTheManager`, `TestATombstoneIsKeptForTheLeaseTheTerminalWasDetachedWith` | 15 | red | pass |
| `a-tombstone-keeps-the-lease-it-was-opened-with` | `TestATombstoneIsKeptForTheLeaseTheTerminalWasDetachedWith` | - | red | pass |
| `a-lease-runs-on-the-wall-clock` | `TestAnAttachBeforeTheLeaseEndsKeepsTheTerminalAndTheNextDetachStartsANewLease` | 1 | red | pass |

## Table: B113 (11 controls)

| Control | Named test(s) | Co-guards (declared) | (a) | (b) |
|---|---|---|---|---|
| `no-early-check` | `TestAnIDThatAChannelTerminalIsBeingMadeWithIsHeldAgainstEveryLane`, `TestCreateSessionRefusesAnIDThatASessionOfAnotherPluginHasWithoutAskingThePlugin`, `TestCreateSessionRefusesAnIDThatASessionOfTheSamePluginHasWithoutAskingThePlugin`, `TestCreateSessionRefusesTheIDOfAChannelTerminalAndNoPluginIsAsked`, `TestCreateSessionRefusesTheIDOfATerminalOfAnotherWindow` | see `mutate.py.txt` | red | pass |
| `no-write-check` | `TestAPluginSessionThatAnswersTheIDOfAChannelTerminalMadeMeanwhileIsRefusedAndClosed`, `TestAPluginSessionThatAnswersTheIDOfATerminalMadeMeanwhileIsRefusedAndClosed`, `TestCreateSessionRefusesAnIDThatAnotherPluginTookWhileThisOneAnswered`, `TestTheRefusalOfADuplicateIDNeverClosesTheSessionThePluginHoldsUnderThatID`, `TestTwoCreatesOfOneIDAtOnceFromAChannelAndAPluginHaveOneWinner` | see `mutate.py.txt` | red | pass |
| `refusal-is-not-typed` | `TestAPluginSessionThatAnswersTheIDOfAChannelTerminalMadeMeanwhileIsRefusedAndClosed`, `TestAPluginSessionThatAnswersTheIDOfATerminalMadeMeanwhileIsRefusedAndClosed`, `TestCreateSessionRefusesAnIDThatAnotherPluginTookWhileThisOneAnswered`, `TestTheRefusalOfADuplicateIDNeverClosesTheSessionThePluginHoldsUnderThatID`, `TestTwoCreatesOfOneIDAtOnceFromAChannelAndAPluginHaveOneWinner` | see `mutate.py.txt` | red | pass |
| `early-refusal-is-not-typed` | `TestAnIDThatAChannelTerminalIsBeingMadeWithIsHeldAgainstEveryLane`, `TestCreateSessionRefusesAnIDThatASessionOfAnotherPluginHasWithoutAskingThePlugin`, `TestCreateSessionRefusesAnIDThatASessionOfTheSamePluginHasWithoutAskingThePlugin`, `TestCreateSessionRefusesTheIDOfAChannelTerminalAndNoPluginIsAsked`, `TestCreateSessionRefusesTheIDOfATerminalOfAnotherWindow` | see `mutate.py.txt` | red | pass |
| `refused-session-not-closed` | `TestAPluginSessionThatAnswersTheIDOfAChannelTerminalMadeMeanwhileIsRefusedAndClosed`, `TestAPluginSessionThatAnswersTheIDOfATerminalMadeMeanwhileIsRefusedAndClosed`, `TestCreateSessionRefusesAnIDThatAnotherPluginTookWhileThisOneAnswered`, `TestTwoCreatesOfOneIDAtOnceFromAChannelAndAPluginHaveOneWinner` | see `mutate.py.txt` | red | pass |
| `refused-session-closed-by-the-hosts-own-close` | `TestAPluginSessionThatAnswersTheIDOfAChannelTerminalMadeMeanwhileIsRefusedAndClosed`, `TestAPluginSessionThatAnswersTheIDOfATerminalMadeMeanwhileIsRefusedAndClosed`, `TestCreateSessionRefusesAnIDThatAnotherPluginTookWhileThisOneAnswered`, `TestTwoCreatesOfOneIDAtOnceFromAChannelAndAPluginHaveOneWinner` | see `mutate.py.txt` | red | pass |
| `same-plugin-duplicate-is-closed` | `TestTheRefusalOfADuplicateIDNeverClosesTheSessionThePluginHoldsUnderThatID` | see `mutate.py.txt` | red | pass |
| `no-frame-guard` | `TestAFrameOfAPluginThatNamesTheIDOfAnotherSessionIsNotDelivered`, `TestAPluginFrameUnderTheIDOfAChannelTerminalIsDropped` | see `mutate.py.txt` | red | pass |
| `frame-guard-only-for-terminals` | `TestAFrameOfAPluginThatNamesTheIDOfAnotherSessionIsNotDelivered` | see `mutate.py.txt` | red | pass |
| `frame-guard-drops-the-sessions-own-frames` | `TestACommandWhoseWindowIsAttachedEndsWithoutARecord`, `TestAFrameOfAPluginThatNamesTheIDOfAnotherSessionIsNotDelivered`, `TestCreateSessionRefusesAnIDThatAnotherPluginTookWhileThisOneAnswered`, `TestNativeExecRetirementDropsQueuedOutput`, `TestTheOutputOfAShortCommandReachesALateAttach` | see `mutate.py.txt` | red | pass |
| `the-close-state-change-does-not-recheck-the-owner` | `TestACloseThatWasLetThroughDoesNotEndTheSessionAnotherPluginRecordedMeanwhile`, `TestAPluginsCloseUnderTheIDOfAChannelTerminalNeitherEndsItNorReachesAWindow` | see `mutate.py.txt` | red | pass |

## Not verified

- macOS: the scripts are written for it (no GNU-only sed flag, no `setsid`, no `timeout`), but only run on Linux here. `sed` expressions use `\t` and `\&`, which GNU sed reads and recent BSD sed reads too; not seen on a Mac.
- Run on a loaded box (load 11 to 30, other agents running `go test` in the same package). The runs were repeated until a fault's verdict stopped changing; the two flaky tests above are the only ones that changed it.
- The controls of the page (probes, seam) are not part of this item.

## Cost

`mutations.sh` takes about 30 to 60 minutes on a loaded 2-digit-load Linux box (`JOBS=3` default; `JOBS=5` took 32 minutes); `mutate.py` about 8 minutes. Not a CI job: run it by hand when the guarded code changes (`ONLY=<regexp>` for one control).
