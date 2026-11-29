// A page restored from the back-forward cache, as a probe of its own (terminal-probe.mjs, `PART=reattach-g`; the sections are in terminal-reattach-followups.mjs): the terminals a page left at `pagehide` are attached again when `pageshow` says it was
// restored (reattach.bfcache-real with the engine's own Back, reattach.bfcache with the event sequence sent through the page), a `pageshow` that is not a restore attaches nothing (reattach.bfcache-fresh), a second one attaches nothing more
// (reattach.bfcache-once), and a terminal that vanished or ended while the page was away is shown as a reload shows it (reattach.bfcache-gone, reattach.bfcache-ended). Everything is in terminal-probe.mjs; this file says only which part runs.
//
//   node ui-next/shell/probes/terminal-reattach-g-probe.mjs     WebKit and Chromium at 1440 x 900 and 1280 x 800 (the environment of terminal-probe.mjs applies)
process.env.PART = 'reattach-g';
await import('./terminal-probe.mjs');
