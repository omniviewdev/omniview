// The host's Logs tool (P1b-3a) on the host fixture (`?logs=1`): the log view fills the panel's body, opening a session moves nothing outside the log view, switching tool and back keeps the lines and the scroll place, what
// the plugin counts of its feed (the registry and the view listen while the session is on screen, only the registry while another tool is shown, none once the tab is closed), and what the 10,000 lines a second session
// costs: at most one commit a frame (and at least one) with the panel open (React's development build), and with the panel closed or another tool shown no commit, no frame requested, no timer started, no DOM mutation and
// (Chromium) no layout or style recalculation, WHILE THE FEED WENT ON, and back on the Logs tool the view shows newer lines than it had when it was hidden, with every line the feed made since accounted for, at 1440 x 900
// and 1280 x 800. The source of a line (L2): a session that follows two sources has a Source column whose cell on every row names the source the feed gave the line, one that follows one has none (and no strip of sources), and a column that
// appears while a session is open moves no row, scrolls nothing, measures nothing (the strip of sources that comes with it has the one observer of its box, which reports it once) and (Chromium) lays the page out once. A plugin's unload (A21, on the host fixture's `window.__plugin`): the sessions of an item (one
// streams, one ended, one failed) stay in the same views with the oldest line each showed, each stream is closed once and the registry lets go of it, and closing the tabs leaves no listener; and, in Chromium, the heap
// after forced collections (CDP) falls back once the tab of a session that held 100,000 lines is closed. A Logs session is its plugin and its target (A22, section `identity`): pressing a target whose session is running
// shows it and starts no second stream, moves no focus, opens the panel and chooses Logs from a hidden panel or another tool; a twin of another scope makes both tabs draw their scope and closing one takes it off the other;
// a target whose session ended or failed opens a new session beside it, the tabs named `x, ended` and `x (2)`; and (section `a11y`) axe on the real log view with the scoped twin tabs and with an ended session beside its
// replacement. The toolbar (P1b-4a, LOGS-MS D11 and D12, section `toolbar`): the column and its seven buttons (Wrap lines is the third, Export the last), their glyphs and paint, against the mock's own measurement (mock-logs-toolbar.json, both engines), their names, states, tooltips and
// reasons, the keys of a vertical toolbar, Pause that holds the stream and counts the lines it holds, Follow, Clear, Copy that writes every line the list draws with its source, UTC, what a session chose and keeps, the level
// filter, and a panel too short for every button, where the last buttons are behind the `⋯` More actions menu. It builds its own fixtures, so it does not read PROBE_DIST. The script holds two probes, `PART=tool` (all of the above, which
// this unit runs) and `PART=set` (the sources of a Logs session, which logs-sources-probe.mjs runs as the unit `logs-sources`): the tool's took 420 s on the runner before the second existed and no unit may pass the limit.

export const units = [
  {
    id: 'logs-webkit',
    name: 'Probe the Logs tool in a real engine (WebKit)',
    script: 'ui-next/shell/probes/logs-probe.mjs',
    env: { ENGINES: 'webkit', PART: 'tool', REPORT: '$RUNNER_TEMP/logs-webkit-probe.json' },
    seconds: 335,
  },
  {
    id: 'logs-chromium',
    name: 'Probe the Logs tool in a real engine (Chromium)',
    script: 'ui-next/shell/probes/logs-probe.mjs',
    env: { ENGINES: 'chromium', PART: 'tool', REPORT: '$RUNNER_TEMP/logs-chromium-probe.json' },
    seconds: 380,
  },

  // The sources of a Logs session (LOGS-MS, S4b, logs-sources.mjs) on the fixture plugin's two sets of sources, `many` (340 sources at a limit of 20) and `few` (six): the strip draws a chip for each source while they fit and the summary
  // button when they do not, across a sweep of its width with no ResizeObserver loop and the keyboard focus kept; the picker (open, search, an answer to a query that was left not shown, a dimension and its more values, pages asked for on
  // scroll and for no more than there are, select all matching, Apply, the footer's words and a limit raised); a source's state in a mark and in words (waiting, failed, ended, not openable yet, removed); turning a source off hides its
  // lines, every source off says so and offers the choice whatever the level says, a refused selection puts the source back; the lines of two sources that came in out of the order of their times come out in the order of their times; and
  // the card of the session counts the sources as the feed does; and Since and Previous (S6): neither is in the filter row of a feed that declares neither, both are with the plugin's words for a feed that does, choosing a range reads the log
  // again in the same tab with the level filter, the find text and a hidden source kept, a reopen the plugin cannot make keeps the lines and says why, a new read that fails while it is starting keeps the old lines drawn with both controls off and their reason while it starts and as they were when it fails (the cause in the strip, which takes it away after about 8 s), pressing the range that is checked reads the log again from a time worked out then, Previous ends the source with no previous instance and, when none has one, the list says that
  // every source has ended, and both controls are Tab stops that the engine's own Tab key walks in the filter row's order (Option+Tab in WebKit on a Mac); and Export (S7, D12), the toolbar's last button: the text file is what Copy writes, the JSON lines file is an object a line with the origin of the engine's own lines, both are named for the session and the time in UTC, and a log of 2,500 lines is written in chunks with the strip saying how far it is while a second press is refused. WebKit and Chromium at 1440 x 900 and 1280 x 800.
  {
    id: 'logs-sources',
    name: 'Probe the sources of a Logs session in a real engine',
    script: 'ui-next/shell/probes/logs-sources-probe.mjs',
    seconds: 250,
  },

  // The negative controls of the Logs probe, first group: the feed goes quiet once the view is hidden, which a view that costs nothing because its feed is quiet would pass every zero of; every Source cell says the other
  // source's name; the list is scrolled 48 px when the column appears; every listener ever added to a Set is kept, so the model of a view outlives its closed tab and the heap does not fall back (A21); a stream is closed
  // twice, which the count of closed feeds does not see; a held view shows another line from the one it had (A21); a second press that starts a second stream, a tab with no twin that draws a scope, two tabs that carry one
  // name, a scoped tab whose name leaves its scope out, and the view of a session that ended and was pressed again showing another line from the one it had (A22; each is detected by its own check and by no other).
  {
    id: 'logs-controls-feed',
    name: 'Probe that the logs probe sees a feed that stopped, a wrong source and a list that moved',
    script: 'ui-next/shell/probes/logs-probe.mjs',
    controls: [
      'feed-stopped',
      'source-label',
      'column-moves',
      'kept-leak',
      'close-twice',
      'kept-lines',
      'second-stream',
      'lone-scope',
      'same-name',
      'axe-name',
      'over-lines',
    ],
    plants: 'page',
    seconds: 215,
  },

  // The negative controls of the Logs probe, second group, the toolbar's (P1b-4a, D11): the toolbar's column stands 3 px from where the mock's does, the view draws lines while the toolbar says paused, a copy names no source, the
  // count of lines after a Clear is one more than the stream made, a session's choice of UTC is lost when it comes back, the buttons read without the More button at the panel's least height, the list draws no wrap while Wrap lines is
  // pressed, a Pause press costs one more commit, and a toolbar that keeps its confirmation's clock while hidden changes the closed window.
  {
    id: 'logs-controls-toolbar',
    name: 'Probe that the logs probe sees a toolbar that is wrong',
    script: 'ui-next/shell/probes/logs-probe.mjs',
    controls: [
      'toolbar-moved',
      'pause-leaks',
      'copy-no-source',
      'clear-miscount',
      'state-lost',
      'more-missing',
      'wrap-ignored',
      'pause-commits',
      'toolbar-timer',
    ],
    plants: 'page',
    seconds: 295,
  },

  // The negative controls of the Logs probe, third group, the sources of a session's (logs-sources.mjs; each is detected by its own check and by no other, and passes undetected with that check removed): the strip's box is
  // sized by its content and a ResizeObserver on it changes its own padding (the loop error), the list of a query that was left is in the picker after the answer to the query that replaced it, the picker asks for a page after the
  // last, the chip of a source that failed draws no mark and says nothing in words, every source is off and the list says only what the level says, the rows of two sources are in the order they came in and not of their times, and
  // two lines of one source change places, the log is read again with the level filter, the find text and the hidden source lost, Previous is out of the Tab order by a means its attributes do not show, which only the engine's own Tab key walking the filter row sees, and an export whose JSON file carries no origin on the engine's own lines.
  {
    id: 'logs-controls-sources',
    name: 'Probe that the logs probe sees sources that are wrong',
    script: 'ui-next/shell/probes/logs-probe.mjs',
    controls: [
      'chips-thrash',
      'picker-stale-response',
      'picker-unbounded-pages',
      'failed-hidden',
      'empty-level-only',
      'order-arrival',
      'order-source-swap',
      'reopen-loses-filters',
      'previous-skipped',
      'export-origin-lost',
    ],
    plants: 'page',
    seconds: 135,
  },
];
