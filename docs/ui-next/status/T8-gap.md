# Status: T8-gap (#698 item 9, the input queue's gap timer)

- Branch: `fix/terminal-gap-timer-generation` (worktree `~/omniview/wt/t698-gap`). No PR.
- Both paths use the one queue: `Manager` builds `inputQueue` per session (`manager.go:587`), and the channel terminals (#693) write through that same session queue. One fix covers both.

## The bug

A gap timer that expired while a call held `q.mu` is stopped and replaced by that call (`releaseHeld` -> `disarmGap` -> `armGap`), but `Stop` does not recall a function already running. The old `giveUp` then took the lock, cleared the NEW timer's handle, and gave up numbers the new timer still waited for: the late call was refused as stale although its time had not run out.

## Fix

Each armed timer carries a generation (`gapGen`); `giveUp(gen)` does nothing when `gen` is not the current one or no timer is armed. The timer is made by an `afterFunc` field of the queue (default `time.AfterFunc`), which a test replaces with a fake it fires by hand: no sleeps.

## Commits

- red: `6c83198df` (hook + `TestQueueGapTimerThatFiredLateDoesNotGiveUpNumbersANewerTimerWaitsFor`; fails: "the old timer moved the queue past 2", expected 2, actual 4)
- green: `28d28b1ef` (generation + `TestQueueGapTimerHammerLeavesNoTimerAndNoGoroutine`); a later commit on the branch fixes an errcheck lint finding in the hammer test.

## Negative control

`go test -overlay` with `ordered.go` copied and the check replaced by `if q.gap == nil && false {` (generation check dropped):
`go test -overlay /tmp/gap_overlay.json -run 'GapTimer|Queue' .` -> FAIL: `TestQueueGapTimerThatFiredLateDoesNotGiveUpNumbersANewerTimerWaitsFor` and `TestQueueGapTimerHammerLeavesNoTimerAndNoGoroutine` (the hammer fires stale timers too); every other `Queue` test passes.

## Hammer

400 held calls, each followed by a fire of a random timer ever made (stale included), then `close`: 0 live timers, goroutines at or below the baseline after the queue's executor stops.

## Commands

- `go test -race -run GapTimer -count=8 ./pkg/terminal` -> ok
- `cd backend && go test -race ./pkg/terminal/... ./pkg/plugin/exec/...` -> ok (terminal 270.7s, exec 55.1s)
- `task check:fmt-check` -> rc 0
- Lint: the installed `golangci-lint` v2.1.6 is built with go1.26 and refuses the repo config (go 1.27). Built the latest v2 with the go1.27.4 toolchain into `/tmp/glbin` and ran `golangci-lint run ./pkg/terminal/...`: 0 findings in `ordered.go` / `ordered_test.go`. The run reports 13 findings in files this change does not touch (`manager.go`, `reattach_flood_test.go`, others; `gomoddirectives` on `go.mod`), found with the newer linter version, not by this change.
