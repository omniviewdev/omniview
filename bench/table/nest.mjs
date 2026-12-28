// The nest measurement: 50,000 rows in the kit's `DataTable`, flat (the build before and the build under test) and nested with every row
// open, in WebKit and Chromium, interleaved, each round with the machine's load beside it.
//
//   pnpm --filter @omniviewdev/kit run build
//   KIT_BEFORE=packages/kit/.dist-before node bench/table/nest.mjs        (KIT_BEFORE: a built kit of the base commit; optional)
import { createRequire } from 'node:module';
import { rmSync } from 'node:fs';
import http from 'node:http';
import { readFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../..');
const pw = createRequire(import.meta.url)('playwright');
const { build } = await import('vite');
const react = (
  await import(
    createRequire(path.join(repo, 'packages/kit/package.json')).resolve('@vitejs/plugin-react')
  )
).default;

async function page(name, kit) {
  const out = path.join(os.tmpdir(), `ov-nest-bench-${name}`);
  rmSync(out, { recursive: true, force: true });
  await build({
    root: path.join(here, 'nest'),
    configFile: false,
    logLevel: 'error',
    base: './',
    plugins: [react()],
    resolve: {
      alias: [
        { find: /^@omniviewdev\/kit$/, replacement: path.join(kit, 'index.js') },
        { find: /^@omniviewdev\/kit\/styles\.css$/, replacement: path.join(kit, 'styles.css') },
        { find: /^react-dom\/client$/, replacement: 'react-dom/profiling' },
      ],
      dedupe: ['react', 'react-dom'],
    },
    build: { outDir: out, emptyOutDir: true },
  });
  const server = http.createServer((request, response) => {
    const file = path.join(
      out,
      new URL(request.url, 'http://x').pathname.replace(/^\/$/, '/index.html'),
    );
    try {
      response.setHeader(
        'content-type',
        file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html',
      );
      response.end(readFileSync(file));
    } catch {
      response.statusCode = 404;
      response.end();
    }
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  return { url: `http://127.0.0.1:${server.address().port}/`, server };
}

const after = await page('after', path.join(repo, 'packages/kit/dist'));
const before = process.env.KIT_BEFORE
  ? await page('before', path.resolve(process.env.KIT_BEFORE))
  : undefined;
const configs = [
  ...(before ? [['flat-before', `${before.url}?mode=flat`]] : []),
  ['flat-after', `${after.url}?mode=flat`],
  ['nest', `${after.url}?mode=nest`],
];
const rounds = Number(process.env.ROUNDS ?? 3);
const at = (values, q) =>
  [...values].sort((a, b) => a - b)[Math.max(0, Math.ceil(values.length * q) - 1)];
const show = (values) =>
  `p50 ${at(values, 0.5).toFixed(1)} p95 ${at(values, 0.95).toFixed(1)} max ${Math.max(...values).toFixed(1)}`;

for (const engine of (process.env.ENGINES ?? 'webkit,chromium').split(',')) {
  const browser = await pw[engine].launch();
  const all = Object.fromEntries(
    configs.map(([name]) => [
      name,
      {
        interval: [],
        work: [],
        update: [],
        cells: [],
        commits: [],
        blank: 0,
        openBig: [],
        closeBig: [],
        openSmall: [],
        updateCells: [],
      },
    ]),
  );
  for (let round = 0; round < rounds; round++) {
    console.log(
      `${engine} round ${round + 1}: load ${os
        .loadavg()
        .map((n) => n.toFixed(0))
        .join(' ')}`,
    );
    for (let step = 0; step < configs.length; step++) {
      const [name, url] = configs[(step + round) % configs.length];
      const context = await browser.newContext({ viewport: { width: 1100, height: 800 } });
      const tab = await context.newPage();
      const errors = [];
      tab.on('pageerror', (error) => errors.push(error.message));
      await tab.goto(url);
      await tab.waitForSelector('tbody tr[data-ov-index]');
      await tab.waitForTimeout(500);
      const into = all[name];
      const scrolled = await tab.evaluate(() => window.bench.scroll(240, 96));
      into.interval.push(...scrolled.intervals);
      into.work.push(...scrolled.work);
      into.cells.push(scrolled.cells);
      into.commits.push(scrolled.commits);
      into.blank += scrolled.blank;
      for (let count = 1; count <= 30; count++) {
        const cells = await tab.evaluate(() => window.bench.counts.cells);
        into.update.push(await tab.evaluate((n) => window.bench.update(n), count));
        into.updateCells.push((await tab.evaluate(() => window.bench.counts.cells)) - cells);
        await tab.waitForTimeout(100);
      }

      if (name === 'nest') {
        await tab.evaluate(() => {
          document.querySelector('[role="region"]').scrollTop = 0;
        });
        await tab.waitForTimeout(200);
        for (let count = 0; count < 5; count++) {
          into.closeBig.push(await tab.evaluate(() => window.bench.open('repository-00', false)));
          into.openBig.push(await tab.evaluate(() => window.bench.open('repository-00', true)));
          await tab.evaluate(() => window.bench.open('repository-00/workflow-0', false));
          into.openSmall.push(
            await tab.evaluate(() => window.bench.open('repository-00/workflow-0', true)),
          );
        }
      }

      if (errors.length) console.log(`${name} errors: ${errors.join(' | ')}`);
      await context.close();
    }
  }

  await browser.close();
  for (const [name, r] of Object.entries(all)) {
    console.log(
      `${engine} ${name}\n  frame interval ${show(r.interval)}\n  frame work     ${show(r.work)}\n  scroll: cells ${r.cells.join('/')} commits ${r.commits.join('/')} blank frames ${r.blank}\n  leaf update    ${show(r.update)} cells ${show(r.updateCells)}`,
    );
    if (r.openBig.length)
      console.log(
        `  open repository (1,010 rows) ${show(r.openBig)}\n  close repository             ${show(r.closeBig)}\n  open workflow (100 rows)     ${show(r.openSmall)}`,
      );
  }
}

after.server.close();
before?.server.close();
