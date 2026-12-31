// One list over ten connections with 50,000 rows in the whole window (together-fixture.tsx), in WebKit and Chromium, in a production build.
//
//   node ui-next/shell/probes/together-probe.mjs      (after `task packages`; ENGINES=webkit,chromium)
//
//   all     every row is counted, a few are drawn, and the plugin made each once
//   change  one row that changed is made again and no other, and the page is not drawn more often than it must be
//   still   the rows of a connection that answers late wait while the pointer is in the rows, and are said; Show lets them in
//   top     a row that comes above while the list is scrolled moves nothing on screen
//   batch   the row at the top goes elsewhere by its own value while nine come in above it: the rows in view stay
//   scroll  rows that come while the list is scrolled move nothing when it stands still
//   narrow  at 1000 px the page does not scroll sideways, and the column of the connections is in it
// The times are printed. They are held to bounds far above them, as a machine that builds beside it is slow.
// NEGATIVE_CONTROL=hidden-owner takes the column away; `row-jumps` moves the rows on screen when one comes.
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { launch } from '../../../packages/kit/probes/probe-lib.mjs';

process.env.OMNIVIEW_NEW_FRAME = '1';
const { build, loadConfigFromFile, mergeConfig } = await import('vite');

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');
const engines = (process.env.ENGINES ?? 'webkit,chromium').split(',');
const control = process.env.NEGATIVE_CONTROL;
if (control && !['hidden-owner', 'row-jumps'].includes(control)) {
  throw new Error(`Unknown control ${control}`);
}

const FIRST_MS = 15_000;
const CHANGE_MS = 1500;
const dist = mkdtempSync(path.join(os.tmpdir(), 'together-'));
const loaded = await loadConfigFromFile(
  { command: 'build', mode: 'production' },
  path.join(repo, 'vite.config.ts'),
);
await build(
  mergeConfig(loaded.config, {
    configFile: false,
    logLevel: 'warn',
    mode: 'production',
    build: {
      outDir: dist,
      emptyOutDir: true,
      rollupOptions: { input: [path.join(here, 'together-fixture.html')] },
    },
  }),
);
const TYPES = {
  '.html': 'text/html',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.woff2': 'font/woff2',
};
const server = http.createServer((request, response) => {
  try {
    const file = path.join(dist, path.normalize(new URL(request.url, 'http://x').pathname));
    // The invented list takes the place of a proven one: the product has no way in for it.
    const body = file.endsWith('.js')
      ? readFileSync(file, 'utf8').replace(
          /(['"`])type:\w+\/\w+:batch\/jobs\1/,
          '"type:acme/shop:/gears"',
        )
      : readFileSync(file);
    response.writeHead(200, {
      'content-type': TYPES[path.extname(file)] ?? 'application/octet-stream',
    });
    response.end(body);
  } catch {
    response.writeHead(404).end();
  }
});
await new Promise((resolve) => {
  server.listen(0, '127.0.0.1', resolve);
});
const url = `http://127.0.0.1:${server.address().port}/shell/probes/together-fixture.html`;
const problems = [];

/** Page side: the rows on screen with where each is. */
const onScreen = () => {
  const region = document.querySelector('[data-together] [data-ov-scroll-region]');
  const { top, bottom: foot } = region.getBoundingClientRect();
  return [...region.querySelectorAll('tbody tr[data-ov-index]')].flatMap((row) => {
    const box = row.getBoundingClientRect();
    return box.top < top || box.bottom > foot ? [] : [[row.textContent, Math.round(box.top)]];
  });
};
const read = (page) => page.evaluate(onScreen);
/** Runs `act` in the page and answers how long it took until the frame after it was painted. */
const timed = (page, act, given) =>
  page.evaluate(
    async ([code, args]) => {
      const start = performance.now();
      new Function('args', code)(args);
      await new Promise((resolve) => {
        requestAnimationFrame(() => setTimeout(resolve));
      });
      return Math.round(performance.now() - start);
    },
    [act, given],
  );

for (const engine of engines) {
  const browser = await launch(engine);
  const fail = (text) => problems.push(`${engine} ${text}`);
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    page.on('pageerror', (error) => fail(`page: ${error.message}`));
    // React tells the developer tools of each commit, in a production build too.
    await page.addInitScript(() => {
      window.__commits = 0;
      window.__REACT_DEVTOOLS_GLOBAL_HOOK__ = {
        renderers: new Map(),
        supportsFiber: true,
        inject: () => 1,
        onCommitFiberRoot: () => {
          window.__commits += 1;
        },
        onCommitFiberUnmount: () => undefined,
      };
    });
    const start = Date.now();
    await page.goto(url);
    const footer = page.locator('[data-together] [data-ov-part="footer"]');
    await footer.getByText('50,000 Gears from 10 clusters').waitFor({ timeout: 60_000 });
    const first = Date.now() - start;
    const drawn = await page.locator('[data-together] tbody tr[data-ov-index]').count();
    const made = await page.evaluate(() => window.__together.made());
    console.log(`${engine} all: ${first} ms, ${drawn} rows drawn, ${made} made`);
    if (first > FIRST_MS) fail(`all: the first draw took ${first} ms`);
    if (drawn > 120) fail(`all: ${drawn} rows are drawn`);
    if (made !== 50_000) fail(`all: the plugin made ${made} rows`);

    const commits = await page.evaluate(() => window.__commits);
    const change = await timed(page, 'window.__together.change(3, "gear-7", "Changed")');
    const after = await page.evaluate(() => [window.__together.made(), window.__commits]);
    console.log(`${engine} change: ${change} ms, ${after[1] - commits} commits`);
    if (change > CHANGE_MS) fail(`change: took ${change} ms`);
    if (after[0] !== 50_001) fail(`change: the plugin made ${after[0] - 50_000} rows for one`);
    if (after[1] - commits > 3) fail(`change: ${after[1] - commits} commits`);

    await page.mouse.move(700, 20);
    await page.evaluate(() => document.activeElement?.blur());
    await page.evaluate(() => {
      document.querySelector('[data-together] [data-ov-scroll-region]').scrollTop = 4000;
    });
    await page.waitForTimeout(300);
    const scrolled = await read(page);
    await timed(page, 'window.__together.add(1, "a-second")');
    await page.waitForTimeout(200);
    if (control === 'row-jumps') {
      await page.evaluate(() => {
        document.querySelector('[data-together] [data-ov-scroll-region]').scrollTop += 36;
      });
      await page.waitForTimeout(100);
    }

    const kept = await read(page);
    if (JSON.stringify(kept.slice(1, 8)) !== JSON.stringify(scrolled.slice(1, 8))) {
      fail(`top: the rows on screen moved (${kept[1]}, before ${scrolled[1]})`);
    }

    // The row at the top goes elsewhere by a value of its own while nine come in above: the others stay.
    await page
      .locator('[data-together]')
      .getByRole('button', { name: 'State', exact: true })
      .click();
    await page.evaluate(() => {
      document.querySelector('[data-together] [data-ov-scroll-region]').scrollTop = 600_000;
    });
    await page.waitForTimeout(400);
    const stood = await read(page);
    const top = await page.evaluate(() => {
      const region = document.querySelector('[data-together] [data-ov-scroll-region]');
      const { top: edge } = region.getBoundingClientRect();
      return [...region.querySelectorAll('tbody tr[data-ov-index]')]
        .find((row) => row.getBoundingClientRect().bottom > edge)
        .getAttribute('data-ov-menu-key')
        .split('\n')[1];
    });
    await timed(page, 'window.__together.batch(args, "Worn")', top);
    await page.waitForTimeout(400);
    const after9 = await read(page);
    const still = stood.filter(([text, y]) => after9.some(([one, at]) => one === text && at === y));
    if (still.length < stood.length - 3) {
      fail(`batch: ${still.length} of ${stood.length} rows stayed where they were`);
    }

    // Rows that come while it is scrolled wait until it stands still, and then move nothing.
    await page.mouse.move(700, 420);
    for (let n = 0; n < 25; n += 1) {
      await page.mouse.wheel(0, n % 5 === 4 ? -300 : 700);
      await page.evaluate((at) => window.__together.add(0, `a-wheel-${at}`), n);
      await page.waitForTimeout(16);
    }

    const landed = await page.evaluate(
      () =>
        new Promise((resolve) => {
          const region = document.querySelector('[data-together] [data-ov-scroll-region]');
          let [last, since] = [region.scrollTop, performance.now()];
          const look = () => {
            if (region.scrollTop !== last) [last, since] = [region.scrollTop, performance.now()];
            if (performance.now() - since > 60) resolve(last);
            else requestAnimationFrame(look);
          };
          look();
        }),
    );
    const settled = await read(page);
    await page.waitForTimeout(700);
    const later = await read(page);
    const kept2 = settled.filter(([text, y]) =>
      later.some(([one, at]) => one === text && at === y),
    );
    if (kept2.length < settled.length - 2) {
      fail(
        `scrolling: ${kept2.length} of ${settled.length} rows stayed where they were (${landed})`,
      );
    }

    await page.setViewportSize({ width: 1000, height: 700 });
    if (control === 'hidden-owner') {
      await page.addStyleTag({
        content: '[data-together] thead th:nth-child(2) { display: none }',
      });
    }

    await page.waitForTimeout(300);
    const narrow = await page.evaluate(() => {
      const heads = [...document.querySelectorAll('[data-together] thead th')];
      const owner = heads.find((head) => /Cluster/.test(head.textContent));
      const box = owner?.getBoundingClientRect();
      return {
        wide: document.documentElement.scrollWidth,
        owner: box !== undefined && box.width > 40 && box.right <= 1000,
      };
    });
    if (narrow.wide > 1000) fail(`narrow: the page is ${narrow.wide} px wide`);
    if (!narrow.owner) fail('narrow: the column of the connections is not on screen');
    if (process.env.SHOTS)
      await page.screenshot({ path: `${process.env.SHOTS}/together-${engine}.png` });

    const other = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    await other.goto(`${url}?late=1&rows=500`);
    const foot = other.locator('[data-together] [data-ov-part="footer"]');
    await foot.getByText('4,500 Gears').waitFor({ timeout: 60_000 });
    await other.locator('[data-together] tbody tr[data-ov-index="5"]').hover();
    await other.mouse.move(700, 420);
    await other.mouse.move(702, 424);
    const before = await read(other);
    await timed(other, 'window.__together.arrive()');
    if (JSON.stringify(await read(other)) !== JSON.stringify(before)) {
      fail('still: the rows under the pointer moved');
    }

    console.log(`${engine} still: ${(await foot.innerText()).replaceAll('\n', ' ')}`);
    await foot.getByRole('button', { name: 'Show', exact: true }).click();
    await foot.getByText('5,000 Gears').waitFor();
  } finally {
    await browser.close();
  }
}

server.close();
rmSync(dist, { recursive: true, force: true });
if (control) {
  // A planted fault is seen by its own check, and by no other.
  const own = { 'hidden-owner': / narrow: the column /, 'row-jumps': / top: / }[control];
  const isSeen = problems.length > 0 && problems.every((problem) => own.test(problem));
  console.log(`${isSeen ? 'detected' : 'NOT DETECTED'}: ${control}: ${problems.join(' | ')}`);
  process.exit(isSeen ? 0 : 1);
}

for (const problem of problems) console.log(`FAIL ${problem}`);
console.log(
  problems.length === 0 ? 'one list over several connections: ok' : `${problems.length} problems`,
);
process.exit(problems.length === 0 ? 0 : 1);
