// The renderer the person chose, as a probe of its own (terminal-probe.mjs, `PART=renderer`; the sections are in terminal-renderer.mjs, which has its own header): the kill switch makes no WebGL context and lets go of the one a terminal
// has (renderer.off, renderer.kill, renderer.back), and a terminal whose contexts are lost stays on the DOM's renderer with auto and tries again with on (renderer.sticky, renderer.on). Everything is in terminal-probe.mjs; this file says
// only which part runs.
//
//   node ui-next/shell/probes/terminal-renderer-probe.mjs     WebKit and Chromium at 1440 x 900 and 1280 x 800 (the environment of terminal-probe.mjs applies)
process.env.PART = 'renderer';
await import('./terminal-probe.mjs');
