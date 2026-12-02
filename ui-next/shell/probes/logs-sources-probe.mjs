// The sources half of the Logs probe (logs-probe.mjs, `PART=set`) on its own, as a probe of its own so that CI runs it as a unit of its own: the probe of the Logs tool took 420 s on the runner (the sections of the tool, `PART=tool`, which
// the unit of logs-probe.mjs still runs) and no unit may pass half a shard (216 s). It holds the sections of the sources of a Logs session (LOGS-MS: sources-strip, sources-picker, source-states, sources-filter, ordering, card, in logs-sources.mjs,
// which has its own header), on the fixture plugin's two sets of sources: `many`, 340 of them at a limit of 20, and `few`, six. The probe refuses to start when a section is in neither part or in both, so that no assertion is left out by the
// split. Everything is in logs-probe.mjs (the engines and viewports, the controls' table, the report, the shared build); this file says only which part runs. The negative controls of the sources run through logs-probe.mjs.
//
//   node ui-next/shell/probes/logs-sources-probe.mjs     WebKit and Chromium at 1440 x 900 and 1280 x 800 (the environment of logs-probe.mjs applies)
process.env.PART = 'set';
await import('./logs-probe.mjs');
