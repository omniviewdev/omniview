# T8-held: a page-side bound when acknowledgements stop (#698 item 22)

- Worktree: `~/omniview/wt/t698-held`, branch `fix/terminal-held-backlog-bound`, from `origin/main` `47ced9efc`.
- Closed: the item is closed by proof, with no cap. Closing line: **`held` cannot exceed the host's window (`ChannelInflightBytes`, 1 MiB; measured 1,048,576 bytes in 16 chunks) from the first acknowledgement on, across any number of stall releases; the host's stall release frees the shell, not the sender.**

## The question

The triage of 2026-11-28 (`channel.go:92`, `channel.go:132`, `execFeed.ts:554`, `:1121`, `:1678-1807`): the host paces by credit, the page credits only what its reader parsed, so the residual risk is the stall release sending past the window to a page that stops acknowledging, with `held` (`execFeed.ts:574`, `heldOutput.ts`) uncapped.

## What the code does (read, then measured)

- The stall release (`channel_pace.go` `mustWait`, `waitChannelRoom`) decides only whether the PUMP waits before the next read of the shell. A released pump reads on, and the ring (`ChannelRingBytes`) overwrites its oldest bytes and counts them.
- What reaches the stream is decided by the sender, not the pump: `nextStep` (`channel_serve.go`) cuts every output frame to `creditLeft` once the stream has seen an acknowledgement (`ackSeen`): the window less what was begun and not acknowledged. With no credit it sends nothing (`stepWaitAck`). What the ring overwrote before the cursor goes as a `gap` frame, which is not output: the feed drops what it held, credits it (`onGap`), and takes a replay of nothing.
- The first acknowledgement, of nothing, is sent by the feed before anything else when the stream is ready (`execFeed.ts` `link?.ack(0)`), so a feed is windowed from the host's receipt of that frame on; before it, the sender has no credit limit (see "Not closed here").
- A replay is credited as it arrives and is not held (`gathering`), and it is bounded by what the host replays (at most the ring it retains), not held.

## Evidence

1. **The real host** (`backend/pkg/terminal/channel_held_test.go`, `TestAPageThatStopsAcknowledgingIsNeverSentPastTheWindowAcrossStallReleases`): a real shell child writes a counting sequence; the page acknowledges nothing but once (of nothing), then acknowledges 0, 4096, 1, 17000, 513 and 20000 bytes in turn, four times over; the manager's clock is a fake one the test moves past the stall. At each of the 24 stall releases the page was handed exactly the window plus what it had acknowledged (asserted by equality, and by `<=`), and the host's own counter `sentBytes - acked <= window`. One run: the shell wrote 1,446,454 bytes (5.5 rings of 256 KiB), was let go 24 times, the ring overwrote 1,245,184 bytes, the page was handed 211,976 and had acknowledged 166,440 (window 65,536).
2. **The page** (`ui-next/shell/panel/terminal/execFeed.test.ts`, "a reader that stops acknowledging"): a fake host that follows the same rule frame by frame (ring, gap, credit cut to a frame, flow control from the first acknowledgement) and a reader that does not read for three stall releases at a time, then takes what the feed holds (measured) and parses 0, a quarter, a half or all of what it has taken and not acknowledged; 16 cycles, 144 MiB written by the shell past a ring of 2 MiB (48 gaps, 28 MiB handed). `held` peaked at 1,048,576 bytes (the window) in 16 chunks; the host's in-flight peaked at the window; the reader was given 7 MiB, so the bound is not a feed that starved.
3. **Controls.**
   - Go: a scratch copy of `channel_serve.go` whose `nextStep` ignores the credit (`go test -overlay`) trips `past-the-window` (the page was handed 368,862 bytes against a window of 65,536 in round 0); with the assertion switched off by `TERMINAL_CHANNEL_CONTROL_OFF=past-the-window`, the same fault passes undetected.
   - Page, the measurement: the same harness against a host with no flow control sees `held` pass the window (control test in the same file).
   - Page, the feed: a scratch copy of `execFeed.ts` that credits a frame when it arrives instead of when the reader parsed it makes `held` reach 2,097,152 bytes and trips "what the feed held, in bytes, never passed the window"; with the two held assertions removed it passes undetected.

## Decision: no cap

A cap would have to drop output (a "skipped" marker), ask for a replay, or close the stream. The first cuts escape sequences in two and loses what a person has not seen (the argument at the head of `heldOutput.ts`); the other two answer a state that cannot occur against this host, and would be code that no test can reach without a host that breaks the protocol. A host that breaks it is already a typed word (`unsupported`, the wire version); a bound against an unwindowed host is a protocol change, not a page change, and the control above shows how a regression would be seen.

## Not closed here (stated, not fixed)

- Between `ready` and the host's receipt of the first acknowledgement the sender has no credit limit (`nextStep` limits by `creditLeft` only once `ackSeen`): it sends what the transport takes. The ring bounds the unsent output the host RETAINS, not the total sent in that span, which is bounded by nothing but the shell's write rate and the round trip. The page's `held` could in principle exceed the window then. Not measured on a real WebSocket, and not bounded by this change.
- A feed that never acknowledges at all (not this feed) is sent without a window; the stall frees only the shell.
- macOS and Windows: the Go test ran on Linux only.

## Dev tools

- `/tmp/held-ctl/overlay.json` and the scratch `channel_serve.go` beside it (not committed): the Go control.

## Run (Linux x86-64, Go 1.27.4, loaded box)

- `go test -race -count=1 ./backend/pkg/terminal/`: ok (289 s).
- Terminal vitest (`ui-next/shell/panel/terminal`, 53 files): 2,714 passed on the second run; the first run, taken while `task packages` had just finished and the box was loaded, had one failed test that I did not name and did not reproduce on rerun.
- `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`, kit `typecheck`: clean. `eslint ui-next/shell/panel/terminal --report-unused-disable-directives`: clean.
