// The units of the seam check (N29, scripts/ci/seam-shards.mjs): what ui-next/plugins/e2e/seam.check.mjs does, in pieces that a job of one engine can take, each with the `seconds` it takes on the runner.
//
// `phases: [...]` is one run of the check that does only those phases (`SEAM_PHASES=<id>,<id>`, in the check's order, on a host of their own; `PHASE_IDS` in the check names them all). Its seconds are the phases' own, as the check prints
// them (`SEAM-PHASE <engine> <id> <seconds>`); the start of the host the run begins with (about 15 s) is not in them, and the plan adds it to each shard that has a phase unit.
// `runs: [...]` is some negative controls, one `SEAM_CONTROL=<run>` after the other. A run is one control for the plain ones and every control of a table for the scenarios that have one (the check's `SEAM_LIST=1` prints which): the
// settings controls are one run each, because `SEAM_CONTROL=settings` does not detect `settings-reach` (each control does alone). Its seconds are the runs' added up, a run's start included.
//
// Every phase and every run of the check is in exactly one unit (`node scripts/ci/seam-shards.mjs check` fails, naming it, for one that is in none, and the job `Seam check` fails for one that did not run), so a scenario or a
// control added to the check is added here: a phase to a unit with `phases`, a control to the unit of its scenario, a table of controls of its own as a `runs` entry. After a unit's first CI run set its `seconds` to the ones the
// shard's summary prints (a unit that takes more or less than its seconds by the larger of a quarter of them and 60 s is a warning with the number, never a failure).
//
// The first values are read from the runner's logs of N29's measurements (the last 20 runs, both engines): the phases from the order and time of their output, the controls from the table of seconds each control printed, less the 8 s
// every run waited for at its end (N29: a timer that nothing cleared), the new ones (the controls of the load that fails and of the Plugins page, which no CI step ran before) by the scenario's own seconds.

export const units = [
  // The phases. `pages` is the thirteen scenarios of one page each on the first host (healthy to the notification centre); the Terminal tool's six are in three units so that a shard can take a part of them.
  {
    id: 'pages',
    phases: [
      'healthy',
      'rail',
      'panel',
      'panel-late',
      'logs',
      'palette',
      'twins',
      'connection',
      'providers',
      'kept',
      'identity',
      'toasts',
      'centre',
    ],
    seconds: 85,
  },
  { id: 'settings', phases: ['settings'], seconds: 75 },
  {
    id: 'terminal-core',
    phases: ['terminal', 'terminal-programs', 'terminal-reattach'],
    seconds: 100,
  },
  { id: 'terminal-restart', phases: ['terminal-takeover', 'terminal-followups'], seconds: 100 },
  // The Terminal tool's cuts of the page's two sockets (r6) and the isolation of two pages (r7): the phases' own seconds as the check prints them (`SEAM-PHASE`: 19.9 and 9.7 on the laptop, chromium; the first CI run of #716 printed the older, shorter versions of the two at 17 s and 5 s), rounded up together.
  { id: 'terminal-channel', phases: ['terminal-reconnect', 'terminal-isolation'], seconds: 30 },
  { id: 'terminal-find', phases: ['terminal-find'], seconds: 70 },
  // Scenario r9, where a terminal opens and what it is called (#695 step 6): the shells of the `+` menu, a start in /tmp with an environment, New terminal here, a program's title and a rename, and Restart, with the machine's real bash and zsh. 30 s is an ESTIMATE from the laptop (the phase took 21 s in Chromium with bash and zsh, load average 3; WebKit not yet measured), to be set from the first nightly figure.
  { id: 'terminal-where', phases: ['terminal-where'], seconds: 30 },
  // Scenario r10, the shell integration (#694 step 7): marks, gutter, jump and Select output, forged marks, the user's files, the opt-out, a reload and the canary, in the machine's real bash and zsh. 80 s is an ESTIMATE from the laptop (the phase took 51 s in Chromium and 66 s in WebKit with bash, zsh and fish, load average 12 to 14; on a runner without fish it is shorter), to be set from the first nightly figure.
  { id: 'terminal-integration', phases: ['terminal-integration'], seconds: 80 },
  { id: 'session', phases: ['session'], seconds: 15 },
  // The scenarios that start a plugin's process (the Go fixture is built once for the run).
  { id: 'plugin-process', phases: ['process', 'failed-load', 'plugins-page'], seconds: 135 },
  { id: 'connections-problems', phases: ['connections', 'problems-operations'], seconds: 65 },
  // Scenario w, the Ports tool (PF1, PF2): the port forwards the host lists, with Stop, the disabled Open and Copy port, and the bounds of `ctx.panel.ports.forward` (a user action, a cap of 64, a bounded id) on a host of its own. It took 62 s on the laptop (load 3, both engines; 32 s before PF2: the 1,000 forwards and the 9 s the lapsed call must be left alone), so 75 s here; the first CI run gives the real one.
  { id: 'ports', phases: ['ports'], seconds: 75 },
  // Scenario x, extension points on the real host (EX3): the extension pair, built by the real packager, on a host of its own: the contributor installed from a local archive is drawn at the owner's points, fenced by generation across an update, a reload and an uninstall, and gone with either side. It took 8 to 10 s on the laptop (the host's start and the build of the pair are in it; load 11 to 24, both engines, 12 runs). It took 75 s on the runner (seam run 52096689647, WebKit).
  { id: 'extensions', phases: ['extensions'], seconds: 75 },
  // Scenario y, a person's own name for a connection (LH3b): the connections fixture with its landing, on a host of its own, renamed while connected with four tabs, a second window and a third whose plugin is still loading open, refused two names, reloaded, restarted and reset. It took 7 to 9 s of phase in both engines on the laptop (load 4 to 29), so 12 s here; the first nightly figure gives the real one.
  { id: 'rename', phases: ['rename'], seconds: 12 },
  // Scenario z, the activity provider across the page's events socket (INV422), on the shared host: a proxy cuts and refuses the page's events socket while the host begins a task; once the socket is back the Operations tool lists the task, the page's own session answers its Heartbeat, no request fails, and the end of the task reaches the row. It took 3.6 to 4.1 s of phase in both engines on the laptop (load 5), so 8 s here; the first nightly figure gives the real one.
  { id: 'activity-reconnect', phases: ['activity-reconnect'], seconds: 8 },
  // Scenario aa, the scope a person chooses in a connection (SC1): the scope fixture (the connections plugin with one dimension, zones) on a host of its own; the face's picker (the host answers its read as unsupported), a typed zone chosen with the picker kept open, the list and the face, the lane's whole text at 1440x900 and 1280x800, the window's resize, a second tab of the connection, and a reload that restores the choice. It took 3.5 s (Chromium) and 4.7 to 5.4 s (WebKit) of phase on the laptop (load 7 to 9), so 8 s here; the first nightly figure gives the real one.
  { id: 'scope', phases: ['scope'], seconds: 8 },
  // Scenario ab, the settings each connection of a plugin holds (LH5): the connections fixture written with `connectionSettings` on a host of its own; a read, a write, a refused note, a clear and a change of the plugin-level note through `context.settings.connection`, with a second window that hears each with no reload. Measured by the first run.
  { id: 'connection-settings', phases: ['connection-settings'], seconds: 10 },
  // Scenario ac, the signals a plugin's page reads (S6): the signals fixture with its process on a host of its own; a value, a history, a table's rows, a log and the events, each drawn from what the process answers, then one more event and another load, which the process makes every 10 and 15 s. Measured by the first run.
  { id: 'signals', phases: ['signals'], seconds: 40 },

  // The negative controls. Scenario k (a plugin's unload and the Logs sessions) and the watch over failed requests with m (the identity of a Logs session).
  {
    id: 'controls-kept',
    runs: ['double-close', 'new-view', 'failed-ended', 'close-twice', 'page-error'],
    seconds: 135,
  },
  {
    id: 'controls-identity',
    runs: ['second-stream', 'scope-lone', 'scope-kept', 'same-name', 'runtime-4xx'],
    seconds: 125,
  },
  // Scenario s, Settings: each control runs the part it belongs to alone. `reach`, `reconnect` and `slots` are the three that take more than a few seconds (the slots part opens 100 windows).
  {
    id: 'controls-settings',
    runs: [
      'settings-persist',
      'settings-words',
      'settings-hide',
      'settings-draft',
      'settings-secret-saved',
      'settings-secret-dom',
      'settings-secret-log',
      'settings-tooltip',
      'settings-typeahead',
      'settings-error',
      'settings-log',
    ],
    seconds: 65,
  },
  {
    id: 'controls-settings-slow',
    runs: ['settings-reach', 'settings-reconnect', 'settings-slots'],
    seconds: 100,
  },
  // The scenarios that have a table of controls of their own, each made by one run of the whole table.
  { id: 'controls-process', runs: ['process'], seconds: 90 },
  { id: 'controls-failed-load', runs: ['failed-load'], seconds: 60 },
  { id: 'controls-plugins-page', runs: ['plugins-page'], seconds: 60 },
  {
    id: 'controls-connections-problems',
    runs: ['connections', 'problems-operations'],
    seconds: 80,
  },
  { id: 'controls-ports', runs: ['ports'], seconds: 90 },
  // The controls of scenario x: one run of the whole table (15 controls). It took 12 s on the laptop with its process, and 69 s on the runner (seam run 52096689647, WebKit).
  { id: 'controls-extensions', runs: ['extensions'], seconds: 70 },
  // The controls of scenario y: one run of the whole table (7 controls, each proved in three runs of its assertion). It took 7 to 12 s in both engines on the laptop, so 12 s here; the first nightly figure gives the real one.
  { id: 'controls-rename', runs: ['rename'], seconds: 12 },
  // The control of scenario ab: one run of its one control (proved in three runs of its assertion). The phase's own figure plus the control's three runs; the first nightly figure gives the real one.
  { id: 'controls-connection-settings', runs: ['connection-settings'], seconds: 30 },
  // The control of scenario z: one run of its one control (proved in three runs of its assertion). The phase took 3.6 to 5.1 s on the laptop, and the host's start on the runner is about 15 s, so 20 s here; the first nightly figure gives the real one.
  { id: 'controls-activity-reconnect', runs: ['activity-reconnect'], seconds: 20 },
  // Scenario l, the plugins' providers in the palette: one control. The scenario took 14 s on the laptop (load 50) without the host's start; the first nightly figure gives the real one.
  { id: 'controls-providers', runs: ['providers'], seconds: 20 },
  // The controls of r6 and r7, one run of each table: the first is the runner's (`control terminal-reconnect: detected (50 s)`, which the laptop measured the same), the second has no runner figure yet (the CI step that was to run it failed to start it) and is the laptop's (26 s, its four controls with the host's start).
  {
    id: 'controls-terminal-channel',
    runs: ['terminal-reconnect', 'terminal-isolation'],
    seconds: 76,
  },
  // The control of the profile assertion of scenario r2: one run of r2. 65 s is an ESTIMATE (the phase's figure of the runner, 50 s in the CI run of #716, and the host's start of about 15 s), to be set from the first CI or nightly figure.
  { id: 'controls-terminal-profile', runs: ['terminal-profile'], seconds: 65 },
  // The controls of r9: one run of the whole table (17 controls). 70 s is an ESTIMATE from the laptop (the run took 51 s of phase in Chromium, and the host's start of about 15 s is added), to be set from the first nightly figure.
  { id: 'controls-terminal-where', runs: ['terminal-where'], seconds: 70 },
  // The controls of r10: one run of the whole table (32 controls, 24 of them in each of three shells, the three end-of-session canary ones and the five file ones once). 150 s is an ESTIMATE from the laptop (the run took about 110 s in Chromium with fish, load 12 to 14, and the host's start of about 15 s is added), to be set from the first nightly figure.
  { id: 'controls-terminal-integration', runs: ['terminal-integration'], seconds: 150 },
];
