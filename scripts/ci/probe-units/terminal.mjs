// The Terminal tool (T1, T2a): the real host's window with no plugin and a synthetic shell behind the real exec feed (ui-next/shell/probes/terminal-fixture.tsx, which invents only the far end: the host's exec bindings, with the host's
// credit flow control, its ordered input calls, its typed end, its busy fact and its typed refusals), in a production build of the fixture (the measurements) and a development one (React's Profiler counts commits there), against the
// mock's own terminal body (ui-next/shell/probes/mock-terminal.json, measured by mock-terminal-measure.mjs) within 1 px.
//
// THE PROBE IS TWO UNITS. The whole probe took 238 s on the runner (head 8c54c3a7: the laptop's 206 s), and no unit may pass half a shard (216 s), so it runs in two parts that cover every section once (`PART=` in terminal-probe.mjs, which
// refuses to start when a section is in neither part or in both): `terminal` is PART=view, the sections of the page (the rectangles, the words, the tab named by the shell, how a process ended, a refused start, the keys, the close
// question and where the keyboard goes after a no, the resize messages, the size the process starts at, the emulator that costs nothing until the first terminal, what is painted, axe, the screen reader mode and what it costs), and
// `terminal-data` is PART=data, through the wrapper terminal-data-probe.mjs (a probe runs once, so the second half is a script of its own): a hidden panel that takes in what the shell writes, an idle terminal, the commits of an output
// chunk, a 16 MB flood, the latency of a key, 1,000,000 lines kept to the cap, and the input as numbered calls. Both build the fixture through the shard's shared BUILD_CACHE (the first process of a shard builds, the others read), as every
// negative control does: the build is given an environment without the control, and every control plants its fault in the loaded page or in what the fixture reads of its address.
//
// THE SECONDS ARE THE RUNNER'S. Units that did not change are listed at ceil5(ceil5(real) x 1.15) of the runner's seconds in head 8c54c3a7 (body 156, reader 90, facts 81); the two halves of the probe and the units of controls that
// changed are the laptop's seconds, builds included, times 1.25 (the runner was 1.15 times slower for the probe and 1.24 times for the work controls) and 15 percent: the probe 105 and 106 s of sections with a build each,
// the controls 2 to 17 s each. The probe's bounds that are times are held on the runner with room: a key reaches the process in 50 ms or less idle and 100 ms under a flood (the laptop reads 1 to 6 ms under a flood that really runs),
// a task is under 120 ms, and the flood's frames are a COUNT, not a percentile of milliseconds (a tenth at most may take longer than two frames; the laptop has none to one in 300). What a hidden panel costs is bounded by counts
// and by milliseconds with at least 3 times the laptop's room (docs/ui-next/status/T2a.md has the numbers). The first CI run of the final head measured: terminal 131, terminal-data 121, body 97, close 46, cost 66, facts 26, hidden 76,
// input 43, reader 43, work 73 s, all under what is listed here; the numbers stay conservative on purpose, because the same unit has measured 1.6 to 3 times slower on another run (reader 43 and 90, facts 26 and 81, body 97 and 156)
// and a one-sample proposal of the shard summary would fail the drift gate on a slow runner; `terminal` is 160 (the view half: 131 on the runner, 106 on the laptop).

export const units = [
  {
    id: 'terminal',
    name: 'Probe the Terminal tool against the pinned mock reference',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40', PART: 'view', REPORT: '$RUNNER_TEMP/terminal-probe.json' },
    seconds: 175,
  },

  // What flows and what it costs: a hidden panel that goes on taking in what its shell writes (2 MB and 20 MB), an idle terminal, a chunk of output that renders nothing, a 16 MB flood, the latency of a key, 1,000,000 lines kept to the
  // cap, the input as numbered calls. WebKit and Chromium at 1440 x 900.
  {
    id: 'terminal-data',
    name: 'Probe what the Terminal tool takes in and what it costs',
    script: 'ui-next/shell/probes/terminal-data-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-data-probe.json' },
    seconds: 145,
  },

  // The negative controls of the terminal probe, each perturbs one thing in the page after it loaded (or in the fixture) and passes only when the probe sees it, on the assertion that must (Chromium, 1440 x 900; the flood's
  // in WebKit, the heap's in Chromium); with that assertion dropped (ASSERTION_OFF) it is not detected. The body's nine: a lane border in red, buttons of 32 px, the screen's outline back, the emulator's scrollbar forced
  // visible, the same scrollbar kept visible after the pointer left it, a listener that swallows F6, one that blurs on Escape, a dialog that is not modal, a settle of 100 ms that is 0.
  {
    id: 'terminal-controls-body',
    name: 'Probe that the terminal probe sees a terminal body that is wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['lane-border', 'button-size', 'ring-back', 'scrollbar-block', 'scrollbar-stuck', 'f6-trap', 'escape-leaves', 'modal-off', 'resize-chatty'],
    plants: 'page',
    seconds: 155,
  },

  // The terminal that does work it should not: an interval left running, a component that renders for each chunk, frames that come 45 ms late, a sample of frames that stops before the flood, a key handler that takes 80 ms. The five that tell a hidden
  // panel's work, and the four of the close question, are units of their own since the first runner measure of the work controls (227 s for the nine, head 8c54c3a7).
  {
    id: 'terminal-controls-work',
    name: 'Probe that the terminal probe sees a terminal that works when it should not',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['idle-timer', 'chunk-commit', 'flood-janky', 'flood-no-sample', 'echo-slow'],
    plants: 'page',
    seconds: 145,
  },

  // The terminal that costs what it should not: the emulator's chunk imported before the first terminal, four times the scrollback, a page that holds every event it was sent, every parsed write acknowledged twice, and the memory measured of a flood
  // that the page did not take in.
  {
    id: 'terminal-controls-cost',
    name: 'Probe that the terminal probe sees a terminal that costs too much',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['lazy-load', 'big-scrollback', 'leaky-heap', 'memory-undrained', 'ack-double'],
    plants: 'page',
    seconds: 140,
  },

  // A hidden panel (docs/ui-next/status/T2a.md: it goes on reading, parsing and acknowledging, in frames of a smaller share, and draws nothing of the page's), each in Chromium: the create call answers after the shell's first output (the first
  // acknowledgement comes late, with something owed), the output is credited as it is delivered and not when it is parsed, the credit that comes while the host is paused is lost (it never reads again), two slices of the output never reach
  // the emulator and are acknowledged all the same, the fifth slice comes after the sixth, three more loops of animation frames than the bytes need, one callback that holds the main thread for 150 ms, one task that holds it for 400 ms where no callback
  // shows it (PT2: the long task bound, docs/ui-next/status/PT2/terminal-samples.txt), a frame loop and an interval at rest, a page that changes its own document for every event it is given.
  {
    id: 'terminal-controls-hidden',
    name: 'Probe that the terminal probe sees a hidden terminal that stalls its shell, loses output or works too much',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['flow-late', 'ack-on-receipt', 'ack-lost', 'drop-held', 'swap-held', 'hidden-frames', 'hidden-burn', 'hidden-long-task', 'hidden-rest', 'draw-hidden'],
    plants: 'page',
    seconds: 95,
  },

  // The input and the size (docs/ui-next/terminal-channel-protocol.md section 4, T2a), each in Chromium: a host that takes a size frame and keeps its size, a page that sends what is typed one frame at a time, each after the one before was applied, a size told before
  // the GPU renderer is in place, a host that opens the pty one column wider than it was asked to, a close question that leaves the keyboard on the pointer-only close button, and a Delete on the tab that never asks the question. The controls
  // that were about numbered calls (a host that applies them in the order they arrive, calls numbered with a number missing, an old call made as well) are gone with the numbers: the order is the stream's.
  {
    id: 'terminal-controls-input',
    name: 'Probe that the terminal probe sees input that is sent wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['resize-dropped', 'input-serial', 'early-size', 'size-off', 'webgl-every-show', 'focus-close-button', 'focus-delete-swallowed'],
    plants: 'page',
    seconds: 60,
  },

  // The question a close asks when what the host says is wrong (docs/ui-next/status/T1-go.md 2.3), in Chromium: `IsBusy` says a program named sleep runs while the shell is at its prompt (a question that must not be asked), says one
  // runs and does not name it, a host that cannot say is told idle, a host that counts jobs below the shell and says idle, and the page's wait of 1.5 s for an answer never ends.
  {
    id: 'terminal-controls-close',
    name: 'Probe that the terminal probe sees a close that asks wrongly',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['busy-always', 'busy-nameless', 'unknown-idle', 'children-idle', 'ask-never'],
    plants: 'page',
    seconds: 55,
  },

  // The screen reader switch (docs/ui-next/status/T1.md section 16), each in Chromium: an emulator that is never put in the mode the window says it is in, one that is put in it and never taken out, a description that keeps the words of
  // the mode off, an announcement made twice, an accessibility violation that exists only while the mode is on, a frame loop while the hidden panel is at rest with the mode on, an interval while the terminal is idle with it on.
  {
    id: 'terminal-controls-reader',
    name: 'Probe that the terminal probe sees a screen reader mode that is wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['reader-claims', 'reader-stuck', 'reader-words-stale', 'reader-announce-twice', 'reader-axe', 'reader-hidden-frames', 'reader-idle-timer'],
    plants: 'page',
    seconds: 155,
  },

  // What the host says of the shell wrong (T2a), each in Chromium: a create answer with no shell name, an end with no code, no signal, no one who closed it, a refusal to find a shell with its words and no code, a plain start failure
  // with the code of a missing shell, and a violation in the lane of a terminal that could not start.
  {
    id: 'terminal-controls-facts',
    name: 'Probe that the terminal probe sees a shell the host did not describe',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['no-shell-name', 'exit-code-lost', 'signal-lost', 'closed-lost', 'code-less', 'start-typed', 'axe-failed'],
    plants: 'page',
    seconds: 40,
  },

  // A terminal survives a reload of the page (the terminal channel: a capability and one stream for each terminal), the probe's own far end holding the host for the whole browser context (terminal-host.mjs, terminal-serve.mjs, terminal-reattach.mjs). Three units of the probe, which no unit passes half a shard
  // for (216 s): the capability slot, the saved session and a reload under a flood; a query in a replay, the modes of a program and the size after a reload; and a terminal another tab took, a lease, a saved tab whose terminal is gone, the
  // page that is going away, a shell that ended while no page held it, and axe on a terminal that another tab took and on one that is reattaching. WebKit and Chromium at both viewports (axe at the first). The seconds are the laptop's at load under 10 (33 s, 38 s and 101 s, builds shared) times about 2.5, until a runner has measured them.
  {
    id: 'terminal-reattach',
    name: 'Probe that a terminal survives a reload of the page: the key, the session and an exact join',
    script: 'ui-next/shell/probes/terminal-reattach-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-probe.json' },
    seconds: 50,
  },
  {
    id: 'terminal-reattach-b',
    name: 'Probe that a terminal survives a reload of the page: the replay, its modes and its size',
    script: 'ui-next/shell/probes/terminal-reattach-b-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-b-probe.json' },
    seconds: 50,
  },
  {
    id: 'terminal-reattach-c',
    name: 'Probe that a terminal survives a reload of the page: who holds it, how it ends and its input',
    script: 'ui-next/shell/probes/terminal-reattach-c-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-c-probe.json' },
    seconds: 105,
  },

  // The reattach assertions' faults, each in Chromium at one viewport, in four units by what they cost: the page puts its capability in the address, the window's state never keeps the capability slot, nor the session, and a replay with a gap
  // (the first); a page that never credits the replay, a reply to a query of the replay that reaches the shell, modes the host lost and a resize the pty ignores (the second); a takeover nobody is told of and a lease that never runs out (the third); and a host that lists a terminal it no longer has, a kept end it lists
  // as a terminal that runs and a page that never says it is leaving (the fourth). The controls of the events lane's numbers (a late duplicate at the offset the page expects, a number of the input lost on the way, a takeover named with its own number) are gone with the numbers.
  {
    id: 'terminal-controls-reattach',
    name: 'Probe that the reattach probe sees a key and a session that are lost',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['cap-in-url', 'cap-in-state', 'cap-forgotten', 'no-session', 'replay-gap'],
    plants: 'page',
    seconds: 55,
  },
  {
    id: 'terminal-controls-reattach-b',
    name: 'Probe that the reattach probe sees a join, a replay and a size that are wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['replay-unacked', 'unmuted-reply', 'modes-lost', 'resize-ignored'],
    plants: 'page',
    seconds: 45,
  },
  {
    id: 'terminal-controls-reattach-c',
    name: 'Probe that the reattach probe sees a takeover and a lease that are wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['no-taken-over', 'lease-never'],
    plants: 'page',
    seconds: 50,
  },
  {
    id: 'terminal-controls-reattach-d',
    name: 'Probe that the reattach probe sees a list, a tombstone, a leave and an input that are wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['list-ghost', 'tombstone-adopted', 'detached-axe', 'leave-lost'],
    plants: 'page',
    seconds: 20,
  },

  // T2d: the panel's saved open flag, taking a terminal back (and the guard of its button, and what a tab that was offline learns when it asks again) and the stream coming back after a drop (the reconnect by offset, the reconnect
  // past the ring, the keys typed while a late replay is written, the acknowledgement in flight, a terminal that is gone), each a probe of its own (the sections are in terminal-reattach-followups.mjs, the far end is terminal-host.mjs).
  // WebKit and Chromium at both viewports. The seconds are the laptop's measure times 1.3 (the runner measured about the laptop for the reattach units); the laptop's measure of the probes is 10, 33 and 45 s: the sections wait on what the
  // page shows and on counters, with no clock, so they take 1 to 5 s each at each of the four sizes.
  {
    id: 'terminal-reattach-d',
    name: 'Probe that the panel comes back as it was left after a reload: open or closed, its tool, its session and its height',
    script: 'ui-next/shell/probes/terminal-reattach-d-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-d-probe.json' },
    seconds: 25,
  },
  {
    id: 'terminal-reattach-e',
    name: 'Probe that a terminal whose taker has gone can be taken back, with a button and one attach, that a stale button asks the host first, and what a tab whose events were down learns when they are back',
    script: 'ui-next/shell/probes/terminal-reattach-e-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-e-probe.json' },
    seconds: 128,
  },
  {
    id: 'terminal-reattach-f',
    name: 'Probe what the page does when its events come back after a gap: the rejoin by offset, the rejoin past the ring, the keys typed while a late replay is written, an acknowledgement in flight and a terminal that is gone',
    script: 'ui-next/shell/probes/terminal-reattach-f-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-f-probe.json' },
    seconds: 100,
  },

  // A page restored from the back-forward cache (#698 item 20): the terminals it left at `pagehide` are attached again at `pageshow` with `persisted`, once, in their tabs, with the screen replayed and the input working; a `pageshow` that is not a
  // restore attaches nothing; a terminal that vanished or ended while the page was away is shown as a reload shows it (the sections are in terminal-reattach-followups.mjs). Neither Playwright engine restores a page from the cache, so the first
  // section drives the engine's own Back and says what it did, and the others send the event sequence through the page. WebKit and Chromium at both viewports. The seconds are the laptop's 74 s times 1.3.
  {
    id: 'terminal-reattach-g',
    name: 'Probe that a page restored from the back-forward cache attaches the terminals it left, once, and shows one that vanished or ended as a reload does',
    script: 'ui-next/shell/probes/terminal-reattach-g-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-reattach-g-probe.json' },
    seconds: 100,
  },

  // The faults of the follow-ups, each in Chromium at one viewport, in three units by what they cost: a saved panel that comes back the other way (the first, 13 s on the laptop); a take-back that is not offered when the taker has gone, one
  // that attaches twice, a violation in the lane with its button, a take-back that is not asked of the host, and a tab that never asks it again (the second, 32 s); and a reconnect that starts from the first byte, one given
  // nothing of what was missed, one that never credits the replay, a gap that the host hides, a terminal that is gone and answered with a plain close, a screen that drops the keys typed while a replay is written, an engine that gives the
  // emulator's answers as keys and a stale acknowledgement that the host takes after the attach (the third, 69 s).
  {
    id: 'terminal-controls-reattach-e',
    name: 'Probe that the reattach probe sees a panel that does not come back as it was left',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['restore-forgets-open', 'restore-forgets-closed'],
    plants: 'page',
    seconds: 25,
  },
  {
    id: 'terminal-controls-reattach-f',
    name: 'Probe that the reattach probe sees a take-back that is wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['taker-gone-ignored', 'take-back-twice', 'free-axe', 'takeback-unguarded', 'refresh-skipped'],
    plants: 'page',
    seconds: 40,
  },
  {
    id: 'terminal-controls-reattach-g',
    name: 'Probe that the reattach probe sees a rejoin that is wrong',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['rejoin-from-zero', 'reconnect-drops-missed', 'reconnect-replay-unacked', 'gap-hidden', 'gone-keeps-attaching', 'keys-dropped', 'replies-as-keys', 'ack-stale-restore'],
    plants: 'page',
    seconds: 158,
  },
  // The faults of a page restored from the back-forward cache, each in Chromium at one viewport (the source faults are in ui-next/shell/probes/terminal-bfcache-controls.sh): a window that never delivers `pageshow`, a `persisted` that is always
  // true, a terminal that is gone and answered with a plain close, and a shell whose end lost its code.
  {
    id: 'terminal-controls-reattach-h',
    name: 'Probe that the reattach probe sees a restored page that does not attach, attaches a page that was not restored, or shows a gone or ended terminal wrongly',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['bfcache-no-listener', 'bfcache-persisted-ignored', 'bfcache-gone-transient', 'bfcache-ended-code-lost'],
    plants: 'page',
    seconds: 100,
  },

  // The command gutter (issue #694 step 5): a mark for each command beside its row and over no cell, hidden by the alternate screen, the words of the pointer on it, the keys that jump and the copy of an output, the gutter after a reload,
  // and axe (the sections are in terminal-gutter.mjs, the host is the probe's own with the shell's integration on). WebKit and Chromium at both viewports. The seconds are a guess to be set from the runner's first summary.
  {
    id: 'terminal-gutter',
    name: 'Probe that the command gutter draws a mark for each command beside its row, hides it on the alternate screen, says what ran on hover, jumps and copies by key, comes back after a reload and passes axe',
    script: 'ui-next/shell/probes/terminal-gutter-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-gutter-probe.json' },
    seconds: 60,
  },

  // Where a terminal opens and what it is called (issue #695 steps 2 to 5): the menu beside the + that lists the shells (rows, keys, the choice), the title a program sets on the tab (bounded, as text) and the rename in place, the lane of an
  // ended terminal that offers Restart, and axe (the sections are in terminal-where.mjs; the host is the probe's own, whose synthetic shell speaks the title frame). WebKit and Chromium at both viewports. 200 s is an ESTIMATE from the laptop
  // (the probe took 194 s with the build of the fixture, load 8.6): the nightly corrects it.
  {
    id: 'terminal-where',
    name: 'Probe that the shell menu, the program title, the rename and the Restart of an ended terminal are drawn and work',
    script: 'ui-next/shell/probes/terminal-where-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-where-probe.json' },
    seconds: 200,
  },

  // The person's terminal settings (#697 step 1): a change reaches a terminal that is open in one event with no new emulator and the scrollback kept (settings.live), and a font that is not loaded when it is chosen is loaded before the
  // emulator measures its cell, when the terminal is made and while it is open (settings.font-open, settings.font-live). The sections are in terminal-settings.mjs. WebKit and Chromium at both viewports. 60 s is an ESTIMATE from the laptop
  // (the probe took 39 s with a build made before, load 11: a build of the fixture is 52 s more), to be set from the first nightly figure.
  {
    id: 'terminal-settings',
    name: 'Probe that a change of the terminal settings reaches an open terminal without a new emulator or lost scrollback, and that a font is loaded before it is measured',
    script: 'ui-next/shell/probes/terminal-settings-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-settings-probe.json' },
    seconds: 100,
  },

  // What the person's settings do to a terminal that is open (#697 steps 2 and 3): the blink of the cursor is a timer only with the focus and the setting (counted), a smaller scrollback trims and a larger one keeps, Option as Meta on a
  // Mac follows the setting and the keyboard's layout, and the bell fades a shown screen, marks the tab of one that is not, and is silent (the sections are in terminal-apply.mjs). WebKit and Chromium at both viewports. 100 s is an
  // ESTIMATE from the laptop (82 s with a build made before, load 6: a build of the fixture is 52 s more), to be set from the first nightly figure.
  {
    id: 'terminal-apply',
    name: 'Probe that the blink, the scrollback, Option as Meta and the bell follow the settings of a terminal that is open',
    script: 'ui-next/shell/probes/terminal-apply-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-apply-probe.json' },
    seconds: 100,
  },

  // Copy on select and the multi-line paste warning (#697 step 5): a drag copies and a click does not, the paste is asked about in a modal dialog of three lines and nothing reaches the shell meanwhile, bracketed paste is respected,
  // a pasted ESC [ 2 0 1 ~ cannot end the bracket, the preview is bounded for 1 MB and 20,000 lines, and axe (the sections are in terminal-copy.mjs). WebKit and Chromium at both viewports. 120 s is an ESTIMATE from the laptop,
  // to be set from the first nightly figure.
  {
    id: 'terminal-copy',
    name: 'Probe that a drag copies and a click does not, and that a multi-line paste is asked about in a bounded modal dialog, with bracketed paste respected',
    script: 'ui-next/shell/probes/terminal-copy-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-copy-probe.json' },
    seconds: 120,
  },

  // The accessible scrollback view (#698 item 18): a keyboard opens a read only text of the buffer (Alt F2), the text holds what the emulator holds with the rows it wrapped joined into lines, opening 5,000 lines is one text and a
  // few nodes, axe finds nothing in the view, and Escape gives the keyboard back to the emulator (the sections are in terminal-accessible.mjs). WebKit and Chromium at both viewports. 90 s is an ESTIMATE from the laptop (60 s
  // there, the fixture build included), to be set from the first nightly figure.
  {
    id: 'terminal-accessible',
    name: 'Probe that a keyboard opens a read only text of the terminal buffer with wrapped rows joined and no axe violation, and that Escape gives the keyboard back to the emulator',
    script: 'ui-next/shell/probes/terminal-accessible-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-accessible-probe.json' },
    seconds: 90,
  },

  // The renderer the person chose (#697 step 4): the kill switch makes no WebGL context and lets go of the one a terminal has, auto falls back to the DOM's renderer for good after two lost contexts, and on tries again (the sections
  // are in terminal-renderer.mjs). WebKit and Chromium at both viewports. 150 s is an ESTIMATE from the laptop, to be set from the first nightly figure.
  {
    id: 'terminal-renderer',
    name: 'Probe that the GPU setting makes no context when off, lets go of the one a terminal has, and falls back to the DOM renderer for good after two lost contexts with auto',
    script: 'ui-next/shell/probes/terminal-renderer-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-renderer-probe.json' },
    seconds: 150,
  },

  // T3a: find in the scrollback, the context menu of the terminal and the links in its output (the sections are in terminal-find.mjs, the fixture is terminal-fixture.tsx, the mock's bar is measured by
  // mock-terminal-find-measure.mjs), four probes of their own, WebKit and Chromium at both viewports. The seconds are the laptop's measure times 1.3: the sections wait on what the page shows and on counters, with no clock,
  // so they take 1 to 5 s each at each of the four sizes.
  {
    id: 'terminal-find-a',
    name: 'Probe that the find bar opens over an unchanged screen where the mock puts it, counts what the buffer holds, steps and clears with the keys, and asks for the code that finds once',
    script: 'ui-next/shell/probes/terminal-find-a-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-find-a-probe.json' },
    seconds: 15,
  },
  {
    id: 'terminal-find-b',
    name: 'Probe that the find searches a replayed scrollback, that a closed bar is no node and no commit, that the count stops at 20,000 and that axe finds nothing in the bar',
    script: 'ui-next/shell/probes/terminal-find-b-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-find-b-probe.json' },
    seconds: 45,
  },
  {
    id: 'terminal-find-c',
    name: 'Probe that the context menu of the terminal opens by the pointer and the keyboard with its items, that each does what it says, that a program that has the mouse keeps the right click, and that axe finds nothing in it',
    script: 'ui-next/shell/probes/terminal-find-c-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-find-c-probe.json' },
    seconds: 10,
  },
  {
    id: 'terminal-find-d',
    name: 'Probe that the pointer on a link in the output says how to follow it, that only the platform\'s modifier opens a web address and only once, and that axe finds nothing in the tooltip',
    script: 'ui-next/shell/probes/terminal-find-d-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-find-d-probe.json' },
    seconds: 20,
  },

  // The faults of T3a, each in Chromium at both viewports, in six units by the sections they belong to (each is under half a shard): the bar's opening and the toolbar's Find button (the first), its count (the second), its keys and
  // its lazy code (the third), the replay, the idle bar, the cap and the bar's axe (the fourth), the menu (the fifth) and the links (the sixth).
  {
    id: 'terminal-controls-find-a',
    name: 'Probe that the find probe sees a chord that is lost, a bar that pushes the screen, and a toolbar button that does not say the bar is open or does nothing',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['find-chord-lost', 'find-pushes-grid', 'find-button-unpressed', 'find-button-dead'],
    plants: 'page',
    seconds: 45,
  },
  {
    id: 'terminal-controls-find-b',
    name: 'Probe that the find probe sees a count that is wrong: a buffer that lacks lines, a case, a whole word or a pattern that is ignored, and a find that does not step',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['known-short', 'count-case-ignored', 'count-word-ignored', 'count-regex-ignored', 'step-stuck'],
    plants: 'page',
    seconds: 105,
  },
  {
    id: 'terminal-controls-find-c',
    name: 'Probe that the find probe sees keys that do nothing, a row of buttons that Tab cannot enter, a bar that forgets its text and code that is asked for too soon',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['find-escape-stuck', 'find-f3-lost', 'find-escape-terminal-stuck', 'find-ctrl-f-lost', 'find-tab-stop-lost', 'reopen-forgets', 'search-eager'],
    plants: 'page',
    seconds: 121,
  },
  {
    id: 'terminal-controls-find-d',
    name: 'Probe that the find probe sees a replay with a gap, a closed bar that stays, a page that commits at rest, a cap that is wrong and a violation in the bar',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['find-replay-gap', 'find-mounted', 'idle-commits', 'cap-unlimited', 'cap-short', 'decorations-leak', 'find-axe'],
    plants: 'page',
    seconds: 155,
  },
  {
    id: 'terminal-controls-find-e',
    name: 'Probe that the find probe sees a menu that lacks an item or draws a shortcut, a paste or a copy that goes nowhere, a keyboard that cannot open it, a right click that is not the program\'s and a violation in the menu',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['menu-item-missing', 'menu-shortcut-drawn', 'paste-lost', 'trigger-lost', 'clipboard-dropped', 'mouse-never', 'mouse-reporting-lost', 'shift-menu-blocked', 'menu-axe'],
    plants: 'page',
    seconds: 95,
  },
  {
    id: 'terminal-controls-find-f',
    name: 'Probe that the find probe sees a link that is never hovered or never left, a plain click that follows, an address opened twice or with no way to open it, and a violation in the tooltip',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['links-hover-never', 'links-leave-never', 'links-plain-follows', 'open-twice', 'open-given', 'tooltip-axe'],
    plants: 'page',
    seconds: 70,
  },
  {
    id: 'terminal-controls-gutter',
    name: 'Probe that the gutter probe sees a mark over the output, one on the alternate screen, no mark at all, a tooltip that stays or never comes, a jump that is lost, a clipboard that keeps nothing, a replay with no marks, and a violation',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['gutter-alt-shown', 'gutter-marks-never', 'gutter-tip-stuck', 'gutter-tip-never', 'gutter-reload-forgets'],
    plants: 'page',
    seconds: 305,
  },
  {
    id: 'terminal-controls-gutter-2',
    name: 'Probe that the gutter probe sees a mark over the output, one on the alternate screen, no mark at all, a tooltip that stays or never comes, a jump that is lost, a clipboard that keeps nothing, a replay with no marks, and a violation (share 2)',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['gutter-covers-text', 'gutter-jump-lost', 'gutter-clipboard-dropped', 'gutter-axe'],
    plants: 'page',
    seconds: 305,
  },
  {
    id: 'terminal-controls-where',
    name: 'Probe that the where probe sees a menu with no default, one that loses the keyboard, a wrong shell asked for, a title kept after its program, a title that was never cleaned, a rename a title takes, a Restart that is not drawn, a transcript that is gone, and a violation',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['where-menu-default-unmarked', 'where-menu-focus-lost', 'where-menu-wrong-shell', 'where-title-kept', 'where-title-raw', 'where-rename-unpinned', 'where-restart-hidden', 'where-restart-transcript-lost', 'where-axe'],
    plants: 'page',
    // An ESTIMATE from the laptop, to be set from the first nightly figure.
    seconds: 200,
  },

  {
    id: 'terminal-controls-settings',
    name: 'Probe that the settings probe sees a setting the terminal never hears, an emulator made for a change, a scrollback lost by it, and a font measured before it loaded (when the terminal is made and while it is open)',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['settings-not-live', 'settings-recreate', 'settings-scrollback-lost', 'settings-font-unloaded-open', 'settings-font-unloaded-live', 'settings-cell-unmeasured'],
    plants: 'page',
    // An ESTIMATE from the laptop, to be set from the first nightly figure.
    seconds: 100,
  },
  // The panes of the Terminal tool (issue #697 step 6, the layout): Split terminal and the panes it makes (equal within a pixel, 80 px at least, one terminal in each, started where the host says the first is), the sash's drag and keys, a window made
  // narrower, a split refused when no pane fits, the WebGL contexts of three panes hidden and shown ten times, and axe (the sections are in terminal-panes.mjs; the host is the probe's own). WebKit and Chromium at both viewports. 240 s is an
  // ESTIMATE from the laptop (one engine at one viewport took 105 s with the build of the fixture): the nightly corrects it.
  {
    id: 'terminal-panes',
    name: 'Probe that Split terminal makes panes that are equal, hold 80 px, follow the sash and the window, and keep the WebGL contexts at one for each terminal',
    script: 'ui-next/shell/probes/terminal-panes-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-panes-probe.json' },
    seconds: 240,
  },
  {
    id: 'terminal-controls-panes',
    name: 'Probe that the panes probe sees panes that are unequal, a split that is not where the host said, a keyboard that stays, a pane under 80 px, a sash that does not reset or hear its keys, one that is not a Tab stop, panes never fitted, a split with no room, a context for each showing and a violation',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['panes-chords-lost'],
    plants: 'page',
    seconds: 310,
  },
  {
    id: 'terminal-controls-panes-2',
    name: 'Probe that the panes probe sees panes that are unequal, a split that is not where the host said, a keyboard that stays, a pane under 80 px, a sash that does not reset or hear its keys, one that is not a Tab stop, panes never fitted, a split with no room, a context for each showing and a violation (share 2)',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['panes-wrong-directory', 'panes-focus-stays', 'panes-keys-lost', 'panes-fit-lost', 'panes-gl-every-show', 'panes-order-lost', 'panes-chords-sent-to-shell', 'panes-gone-kept', 'panes-ended-closed', 'panes-attach-never'],
    plants: 'page',
    seconds: 305,
  },
  {
    id: 'terminal-controls-panes-3',
    name: 'Probe that the panes probe sees panes that are unequal, a split that is not where the host said, a keyboard that stays, a pane under 80 px, a sash that does not reset or hear its keys, one that is not a Tab stop, panes never fitted, a split with no room, a context for each showing and a violation (share 3)',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['panes-unequal', 'panes-min-lost', 'panes-reset-lost', 'panes-sash-not-a-stop', 'panes-full-enabled', 'panes-axe', 'panes-remounted', 'panes-reload-forgets-layout', 'panes-sash-unfocusable'],
    plants: 'page',
    seconds: 300,
  },

  {
    id: 'terminal-controls-apply',
    name: 'Probe that the apply probe sees a timer left running with no focus or with the blink off, a scrollback and an Option that are never heard, a layout that is wrong, a bell mark that is lost or stuck, a screen that fades with the bell off, and a sound',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['apply-blink-unfocused', 'apply-blink-off', 'apply-scrollback-not-live', 'apply-meta-not-live', 'apply-meta-layout-wrong', 'apply-bell-mark-lost', 'apply-bell-mark-stuck', 'apply-bell-off-fades', 'apply-bell-beeps'],
    plants: 'page',
    // An ESTIMATE from the laptop, to be set from the first nightly figure.
    seconds: 200,
  },

  // URLs and OSC 8 hyperlinks through the host's opener (#696 step 1): a hyperlink whose text and target differ shows its target before it opens, the platform's click opens the target and never calls window.open or confirm, a script, a
  // file and the host's own server are refused, the links in view are reachable from the keyboard (Open link in the menu), and axe (the sections are in terminal-urls.mjs). WebKit and Chromium at both viewports. An ESTIMATE from the
  // laptop, to be set from the first nightly figure.
  {
    id: 'terminal-urls',
    name: 'Probe that a hyperlink shows its target, opens through the host and is reachable by keyboard, and that a script, a file and the host\'s own server are refused',
    script: 'ui-next/shell/probes/terminal-urls-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-urls-probe.json' },
    seconds: 120,
  },
  {
    id: 'terminal-controls-urls',
    name: 'Probe that the urls probe sees a target that is not shown, a window that is opened, the text opened for the target, a file, a script or the host\'s own server followed, a menu that names a link by its text and a violation',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['urls-target-hidden', 'urls-host-hidden', 'urls-window-open', 'urls-text-opened', 'urls-file-allowed', 'urls-script-allowed', 'urls-own-allowed', 'urls-userinfo-allowed', 'urls-keys-text', 'urls-tooltip-axe'],
    plants: 'page',
    seconds: 150,
  },

  // FILE LINKS through the host's resolver (#696 step 4): under the modifier a path the host resolved is a link with its resolved path in the tooltip, a missing path is none, a path resolves against the directory of the command that printed
  // it, at most 10 candidates of the hovered line are asked about and no other line, a megabyte of `a:1` makes no link, nothing is asked while a program holds the foreground, the keyboard lists the files in view, and axe (the sections are
  // in terminal-filelinks.mjs). WebKit and Chromium at both viewports. An ESTIMATE from the laptop, to be set from the first nightly figure.
  {
    id: 'terminal-filelinks',
    name: 'Probe that a path the host resolved is a link under the modifier, against the right directory, and asked for in bounds',
    script: 'ui-next/shell/probes/terminal-filelinks-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/terminal-filelinks-probe.json' },
    seconds: 240,
  },
  {
    id: 'terminal-controls-filelinks',
    name: 'Probe that the file links probe sees a link for a missing file, a page that asks for every line or with no cap, a link while a program holds the foreground, the wrong directory, a modifier that is always held, a copy that goes nowhere and a violation',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['files-missing-link', 'files-all-lines', 'files-no-cap', 'files-foreign-link', 'files-wrong-directory', 'files-no-modifier', 'files-reveal-dropped', 'files-reveal-current-directory', 'files-reveal-current-directory-keys', 'files-refused-leaks', 'files-clipboard-dropped', 'files-tooltip-position-lost', 'files-tooltip-axe'],
    plants: 'page',
    seconds: 300,
  },
  {
    id: 'terminal-controls-copy',
    name: 'Probe that the copy probe sees a click that copies, a drag that copies with the setting off, a question asked with bracketed paste on, a question that is not modal, and a preview that draws every line',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['copy-click-copies', 'copy-off-copies', 'paste-bracketed-asks', 'paste-not-modal', 'paste-preview-unbounded'],
    plants: 'page',
    // An ESTIMATE from the laptop, to be set from the first nightly figure.
    seconds: 120,
  },

  {
    id: 'terminal-controls-accessible',
    name: 'Probe that the accessible view probe sees a view that is editable, an Escape that does not return the keyboard, rows that are not joined and a view with no name',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['accessible-editable', 'accessible-escape-swallowed', 'accessible-rows-not-joined', 'accessible-unlabelled'],
    plants: 'page',
    // An ESTIMATE from the laptop (each control runs twice, with its assertion and with it removed), to be set from the first nightly figure.
    seconds: 150,
  },

  {
    id: 'terminal-controls-renderer',
    name: 'Probe that the renderer probe sees a context made with the GPU off, a kill switch that is never heard, a context for each showing, a context the addon does not release, and a third context after two were lost',
    script: 'ui-next/shell/probes/terminal-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['renderer-off-context', 'renderer-kill-not-live', 'renderer-context-per-show', 'renderer-no-release', 'renderer-not-sticky'],
    plants: 'page',
    // An ESTIMATE from the laptop, to be set from the first nightly figure.
    seconds: 150,
  },
];
