// B5 profile runner: bundles page/fitprof/fitprof.ts with esbuild, serves it with the corpus, and attributes the cold/warm plan time
// per step (performance.now), the floors (accessors, ranking, canvas) and a CDP CPU profile (self time by function). Chromium.
//   node bench/table/fitprof.mjs [--reps 60] [--runs 3] [--out docs/ui-next/baseline/columns/b5-profile]
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, copyFileSync, readFileSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { parseArgs } from 'node:util';
import { ENGINES, ensureCorpus, environment, here, repo, serve } from './lib.mjs';

const { values: args } = parseArgs({
  options: {
    reps: { type: 'string', default: '60' },
    runs: { type: 'string', default: '3' },
    loads: { type: 'string', default: '15' },
    engine: { type: 'string', default: 'chromium' },
    out: { type: 'string', default: 'bench/table/results/b5-profile' },
  },
});
const reps = Number(args.reps);
const VARIANTS = ['pre', 'head', 'p1', 'p2', 'p3', 'p4'];
ensureCorpus();
const dist = mkdtempSync(path.join(os.tmpdir(), 'fitprof-'));
execFileSync(
  'pnpm',
  [
    'exec',
    'esbuild',
    'bench/table/page/fitprof/fitprof.ts',
    '--bundle',
    '--format=esm',
    '--target=es2022',
    '--keep-names',
    `--outfile=${dist}/fitprof.js`,
    '--log-level=warning',
  ],
  { cwd: repo, stdio: 'inherit' },
);
copyFileSync(path.join(here, 'page/fitprof/fitprof.html'), path.join(dist, 'fitprof.html'));
const server = await serve(dist);
const browser = await ENGINES[args.engine].launch();
const version = browser.version();
const context = await browser.newContext({
  viewport: { width: 1440, height: 900 },
  deviceScaleFactor: 1,
});
const page = await context.newPage();
await page.goto(`${server.url}fitprof.html`);
await page.waitForFunction(() => window.__prof !== undefined);
const out = path.resolve(repo, args.out);
mkdirSync(out, { recursive: true });
const uptime = () => execFileSync('uptime', { encoding: 'utf8' }).trim();
const accuracy = {};
for (const name of ['5025', 'tail-5025', '1025', '25']) {
  for (const variant of VARIANTS) {
    accuracy[`${variant}-${name}`] = await page.evaluate(
      ([v, n]) => window.__prof.accuracy(v, n),
      [variant, name],
    );
  }
}
const result = {
  engine: args.engine,
  version,
  accuracy,
  boundCheck: await page.evaluate(() => window.__prof.boundCheck()),
  runs: [],
  same: await page.evaluate(() => window.__prof.same('tail-5025')),
};
for (let run = 0; run < Number(args.runs); run += 1) {
  const entry = { run, uptimeBefore: uptime(), sets: {} };
  for (const name of ['5025', 'tail-5025']) {
    const set = {
      floors: await page.evaluate(([n, r]) => window.__prof.floors(n, r), [name, reps]),
    };
    for (const variant of VARIANTS) {
      set[variant] = await page.evaluate(
        ([v, n, r]) => window.__prof.attribute(v, n, r),
        [variant, name, reps],
      );
    }
    entry.sets[name] = set;
  }
  entry.uptimeAfter = uptime();
  result.runs.push(entry);
  process.stdout.write(`run ${run}: ${entry.uptimeBefore}\n`);
}

// First call of a fresh page (JIT-cold, canvas-cold): the plan a table's first mount pays.
const firsts = {};
for (const name of ['5025', 'tail-5025']) {
  for (const [variant, prewarm] of [
    ...VARIANTS.map((v) => [v, false]),
    ['head', true],
    ['p4', true],
  ]) {
    const list = [];
    for (let i = 0; i < Number(args.loads); i += 1) {
      const fresh = await context.newPage();
      await fresh.goto(`${server.url}fitprof.html`);
      await fresh.waitForFunction(() => window.__prof !== undefined);
      list.push(
        await fresh.evaluate(([v, n, w]) => window.__prof.first(v, n, w), [variant, name, prewarm]),
      );
      await fresh.close();
    }
    firsts[`${variant}${prewarm ? '+prewarm' : ''}-${name}`] = list;
  }
}
result.firstCall = firsts;
result.uptimeAfterFirst = uptime();

// CDP CPU profile: head cold plans on real rows, self time by function name.
const cdp = args.engine === 'chromium' ? await context.newCDPSession(page) : undefined;
const profiles = {};
if (cdp !== undefined) {
  await cdp.send('Profiler.enable');
  await cdp.send('Profiler.setSamplingInterval', { interval: 50 });

  for (const variant of ['head', 'p4']) {
    for (const name of ['5025']) {
      await cdp.send('Profiler.start');
      await page.evaluate(([v, n]) => window.__prof.loop(v, n, 150), [variant, name]);
      const { profile } = await cdp.send('Profiler.stop');
      const self = new Map();
      const byId = new Map(profile.nodes.map((node) => [node.id, node]));
      for (const [i, id] of profile.samples.entries()) {
        const node = byId.get(id);
        const source =
          readFileSync(path.join(dist, 'fitprof.js'), 'utf8')
            .split('\n')
            [node.callFrame.lineNumber]?.trim()
            .slice(0, 90) ?? '';
        const key = `${node.callFrame.functionName || '(anonymous)'} ${path.basename(node.callFrame.url)}:${node.callFrame.lineNumber + 1} ${node.callFrame.url === '' ? '' : `| ${source}`}`;
        self.set(key, (self.get(key) ?? 0) + (profile.timeDeltas[i] ?? 0) / 1000);
      }
      const total = [...self.values()].reduce((a, b) => a + b, 0);
      profiles[`${variant}-${name}`] = {
        totalMs: total,
        top: [...self]
          .sort((a, b) => b[1] - a[1])
          .slice(0, 25)
          .map(([k, v]) => ({ fn: k, selfMs: v, share: v / total })),
      };
    }
  }
}
result.cpuProfile = profiles;
result.uptimeEnd = uptime();
result.environment = environment({ [args.engine]: version });
await browser.close();
await server.close();
writeFileSync(path.join(out, 'b5-profile.json'), `${JSON.stringify(result, null, 2)}\n`);
process.stdout.write(`written ${out}/b5-profile.json\n`);
