// A monochrome picture that the window has once is never blank again, in WebKit and Chromium: the real visual store and the kit's parts over a server that answers the picture ONCE and holds every later request for it.
//
//   node ui-next/shell/probes/mask-picture-probe.mjs      (after `task packages`; ENGINES=webkit,chromium)
//
// WebKit keeps one copy of an address in memory. A CSS mask asks in CORS mode; a loader that asks without it drops that copy, and the next part that masks with the picture paints nothing until the address has been loaded again.
// The assertions:
//   drawn   a tile, and one drawn after the graph has used the picture, has its picture in the first screenshot: no request of its own is answered
//   once    the picture was asked for once, by everything that uses it
//   page    no error on the page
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
      rollupOptions: { input: [path.join(here, 'mask-picture-fixture.html')] },
    },
  }),
);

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
  await browser.close();
}

server.closeAllConnections();
server.close();
rmSync(dist, { recursive: true, force: true });
console.log(
  failures.length === 0
    ? `mask-picture: ${engines.join(' and ')}: drawn, once, page`
    : failures.join('\n'),
);
process.exitCode = failures.length === 0 ? 0 : 1;
