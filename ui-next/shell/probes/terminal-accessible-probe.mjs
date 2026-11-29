// The accessible scrollback view of the terminal as a probe of its own (terminal-probe.mjs, `PART=accessible`; the sections are in terminal-accessible.mjs, which has its own header): a keyboard opens a read only text of the
// buffer, the text is the buffer's with wrapped rows joined, axe finds nothing in it, and Escape gives the keyboard back to the emulator. Everything is in terminal-probe.mjs; this file says only which part runs.
//
//   node ui-next/shell/probes/terminal-accessible-probe.mjs     WebKit and Chromium at 1440 x 900 and 1280 x 800 (the environment of terminal-probe.mjs applies)
process.env.PART = 'accessible';
await import('./terminal-probe.mjs');
