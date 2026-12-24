// The focus rings of the kit's parts page, share 1 of 3 of its parts, as a probe of its own, so that each share fits a shard (ring-clip-probe.mjs, `ONLY=parts RING_SHARD=1/3`, has the header, the assertions
// and the controls). This file says only which share runs.
//
//   node packages/kit/probes/ring-clip-parts-a-probe.mjs     WebKit and Chromium at 1440 x 900 and 1280 x 800 (the environment of ring-clip-probe.mjs applies)
process.env.ONLY = 'parts';
process.env.RING_SHARD = '1/3';
await import('./ring-clip-probe.mjs');
