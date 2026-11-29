// Copy on select and the multi-line paste warning, as a probe of its own (terminal-probe.mjs, `PART=copy`; the sections are in terminal-copy.mjs, which has its own header): a drag copies and a click does not (copy.*), the
// paste is asked about for each setting in a modal dialog of three lines and nothing reaches the shell meanwhile (paste.*), bracketed paste is respected, an ESC [ 2 0 1 ~ cannot end the bracket, the preview is bounded for
// 1 MB and 20,000 lines, and the dialog passes axe. Everything is in terminal-probe.mjs; this file says only which part runs.
//
//   node ui-next/shell/probes/terminal-copy-probe.mjs     WebKit and Chromium at 1440 x 900 and 1280 x 800 (the environment of terminal-probe.mjs applies)
process.env.PART = 'copy';
await import('./terminal-probe.mjs');
