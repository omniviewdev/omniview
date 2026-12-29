// A monochrome picture that the window has once is never blank again, in WebKit and Chromium: the real visual store and the kit's parts over a server that answers the picture ONCE and holds every later request for it.
//
//   node ui-next/shell/probes/mask-picture-probe.mjs      (after `task packages`; ENGINES=webkit,chromium)
//
// WebKit keeps one copy of an address in memory. A CSS mask asks in CORS mode; a loader that asks without it drops that copy, and the next part that masks with the picture paints nothing until the address has been loaded again.
// The assertions:
//   drawn   a tile, and one drawn after the graph has used the picture, has its picture in the first screenshot: no request of its own is answered
//   once    the picture was asked for once, by everything that uses it
//   page    no error on the page
//   names   in the approval window, at the width of the native one, a tile leaves the name of its connection to be read, however long the name is
//   glyphs  there, the glyph at the left of a fact is on the middle of the line of its label (1 px), at the text sizes 100 and 125
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';
import { build, loadConfigFromFile, mergeConfig } from 'vite';
import { launch } from '../../../packages/kit/probes/probe-lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');
const engines = (process.env.ENGINES ?? 'webkit,chromium').split(',');
// 16 x 16, the left half opaque: as a mask it paints two colours in the box, and none where the picture is missing.
const PICTURE = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAYAAAAf8/9hAAAAGElEQVR42mP4TwAwEAKjBowaMGrAcDEAABKk/hDUSfHhAAAAAElFTkSuQmCC',
  'base64',
);
const TYPES = {
  '.html': 'text/html',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.woff2': 'font/woff2',
};

const dist = mkdtempSync(path.join(os.tmpdir(), 'mask-picture-'));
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
      rollupOptions: {
        input: ['mask-picture-fixture.html', 'long-names-fixture.html'].map((name) =>
          path.join(here, name),
        ),
      },
    },
  }),
);

const NAME =
  'arn:aws:eks:eu-central-1:123456789012:cluster/payments-production-with-a-name-that-goes-on-and-on';
const TILE = { letters: 'PP', tone: 'teal' };
const asks = (more) => ({
  id: 'r',
  title: 'Delete the order?',
  message: '',
  effect: 'write',
  sessionID: 's',
  credentialID: '',
  mcpName: '',
  pluginName: 'Alpha Metrics',
  connectionName: '',
  argumentsJSON: '{}',
  incarnation: '',
  kind: 'window',
  providerDeclared: false,
  target: {
    Provider: 'alpha',
    Connection: 'c',
    ResourceType: '',
    Object: 'orders',
    Action: 'delete',
    Scope: null,
  },
  ...more,
});
const QUESTIONS = {
  'an operation that ends': asks({
    stage: 'end-operations',
    label: 'End',
    operations: [
      { title: 'Upgrade', state: 'Running', plugin: 'Alpha Metrics', where: NAME, tile: TILE },
      {
        title: 'Upgrade',
        state: 'Running',
        plugin: 'A plugin whose name is as long as that of its connection',
        where: NAME,
        tile: TILE,
      },
    ],
  }),
  'an action': asks({
    stage: 'exact',
    connectionName: NAME,
    connectionTile: TILE,
    facts: [{ label: 'Its connection', values: [{ text: NAME, tile: TILE }] }],
  }),
  'the connection itself': asks({
    stage: 'exact',
    connectionTile: TILE,
    subject: { name: NAME, kind: 'Connection', meta: '' },
  }),
};
let question;

let asked = 0;
const server = http.createServer((request, response) => {
  const { pathname } = new URL(request.url ?? '/', 'http://x');
  if (pathname.startsWith('/_visuals/')) {
    asked += 1;
    // As the host answers a stored picture; a second request is never answered.
    if (asked === 1)
      response
        .writeHead(200, {
          'content-type': 'image/png',
          'cache-control': 'public, max-age=31536000, immutable',
        })
        .end(PICTURE);
    return;
  }

  // The approval window's own calls: its question, and what it says of itself.
  if (pathname.endsWith('/request')) {
    response
      .writeHead(200, { 'content-type': 'application/json' })
      .end(JSON.stringify({ request: question, challenge: 'c' }));
    return;
  }

  try {
    const body = readFileSync(path.join(dist, pathname));
    response
      .writeHead(200, {
        'content-type': TYPES[path.extname(pathname)] ?? 'application/octet-stream',
      })
      .end(body);
  } catch {
    response.writeHead(404).end();
  }
});
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));

/** How many colours the box shows: one is a box with nothing in it. The screenshot's pixels are RGB or RGBA of 8 bits. */
function colours(png) {
  let at = 8,
    width = 0,
    height = 0,
    channels = 4;
  const data = [];
  while (at < png.length) {
    const length = png.readUInt32BE(at),
      type = png.toString('latin1', at + 4, at + 8),
      body = png.subarray(at + 8, at + 8 + length);
    if (type === 'IHDR')
      [width, height, channels] = [
        body.readUInt32BE(0),
        body.readUInt32BE(4),
        body[9] === 6 ? 4 : 3,
      ];
    if (type === 'IDAT') data.push(body);
    at += 12 + length;
  }

  const raw = zlib.inflateSync(Buffer.concat(data)),
    stride = width * channels,
    out = Buffer.alloc(stride * height),
    seen = new Set();
  for (let y = 0; y < height; y++) {
    const filter = raw[y * (stride + 1)];
    for (let x = 0; x < stride; x++) {
      const i = y * stride + x,
        a = x >= channels ? out[i - channels] : 0,
        b = y > 0 ? out[i - stride] : 0,
        c = x >= channels && y > 0 ? out[i - stride - channels] : 0;
      const p = a + b - c,
        pa = Math.abs(p - a),
        pb = Math.abs(p - b),
        pc = Math.abs(p - c);
      const predicted = [0, a, b, (a + b) >> 1, pa <= pb && pa <= pc ? a : pb <= pc ? b : c][
        filter
      ];
      out[i] = (raw[y * (stride + 1) + 1 + x] + predicted) & 255;
    }
  }

  for (let i = 0; i < out.length; i += channels) seen.add(out.readUIntBE(i, 3));
  return seen.size;
}

const failures = [];
for (const engine of engines) {
  asked = 0;
  const browser = await launch(engine);
  const page = await browser.newPage({ viewport: { width: 400, height: 100 } });
  page.on('pageerror', (error) => failures.push(`${engine} page: ${String(error)}`));
  // The store asks for the picture as soon as it knows it, before anything draws it.
  const first = page.waitForResponse((response) => response.url().includes('/_visuals/'));
  await page.goto(
    `http://127.0.0.1:${server.address().port}/shell/probes/mask-picture-fixture.html`,
  );
  await (await first).finished();

  const draw = async (index, when) => {
    await page.getByRole('button', { name: 'Draw a tile' }).click();
    const box = page.locator(`[data-tile="${index}"] > span`).first();
    if (colours(await box.screenshot()) < 2) failures.push(`${engine} drawn: ${when} is blank`);
  };
  await draw(0, 'the first tile');
  await draw(1, 'a second tile');
  await page.getByRole('button', { name: 'Draw a graph node' }).click();
  // Two frames: the graph's pictures have asked for what they ask for.
  await page.evaluate(
    () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
  );
  await draw(2, 'a tile drawn after the graph');
  if (asked !== 1) failures.push(`${engine} once: the picture was asked for ${asked} times`);

  await page.setViewportSize({ width: 460, height: 420 });
  let glyphs = 0;
  for (const [what, each] of Object.entries(QUESTIONS)) {
    question = each;
    await page.goto(
      `http://127.0.0.1:${server.address().port}/shell/probes/long-names-fixture.html`,
    );
    await page.getByRole('alertdialog').waitFor({ timeout: 10_000 });
    if (process.env.SHOTS)
      await page.screenshot({
        path: path.join(process.env.SHOTS, `${engine}-${what.replaceAll(' ', '-')}.png`),
      });
    // How much of each name is drawn: the part of its text's box that no box around it cuts.
    const drawn = await page.locator('[data-ov-part="avatar"]').evaluateAll((tiles) =>
      tiles.map((tile) => {
        const name = tile.nextElementSibling;
        if (name === null) return 0;
        const range = document.createRange();
        range.selectNodeContents(name);
        let { left, right } = range.getBoundingClientRect();
        for (let box = name; box !== null; box = box.parentElement) {
          if (box === name || getComputedStyle(box).overflowX !== 'visible') {
            const edge = box.getBoundingClientRect();
            left = Math.max(left, edge.left);
            right = Math.min(right, edge.right);
          }
        }

        return left >= tile.getBoundingClientRect().right ? right - left : 0;
      }),
    );
    if (drawn.length === 0 || drawn.some((width) => width < 120))
      failures.push(`${engine} names: ${what}: ${drawn.map(Math.round).join(', ')} px of the name`);
    // The glyph at the left of a fact is on the line of the fact's label, at every text size.
    for (const size of ['100', '125']) {
      const low = await page.evaluate((text) => {
        document.documentElement.dataset.ovTextSize = text;
        return [...document.querySelectorAll('dt > svg')].map((glyph) => {
          const range = document.createRange();
          range.selectNodeContents(glyph.nextSibling);
          const [label] = range.getClientRects();
          const box = glyph.getBoundingClientRect();
          return (label.top + label.bottom - box.top - box.bottom) / 2;
        });
      }, size);
      glyphs += low.length;
      if (low.some((off) => Math.abs(off) > 1))
        failures.push(
          `${engine} glyphs: ${what} at ${size}: ${low.map((off) => off.toFixed(2)).join(', ')} px off the label`,
        );
    }
  }

  if (glyphs === 0) failures.push(`${engine} glyphs: no question draws one`);
  await browser.close();
}

server.closeAllConnections();
server.close();
rmSync(dist, { recursive: true, force: true });
console.log(
  failures.length === 0
    ? `mask-picture: ${engines.join(' and ')}: drawn, once, page, names, glyphs`
    : failures.join('\n'),
);
process.exitCode = failures.length === 0 ? 0 : 1;
