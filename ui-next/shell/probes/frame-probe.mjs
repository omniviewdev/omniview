// The tab on screen is one shape with its page, in the window's new frame as it is built, in WebKit and Chromium.
//
//   node ui-next/shell/probes/frame-probe.mjs      (after `task packages`; ENGINES=webkit,chromium; SHOTS=<dir> keeps a picture of each case)
//
// `packages/kit/probes/area-probe.mjs` proves the shape itself. Here is what the frame can do to it. The assertions, over glass and solid, at 1x and 2x:
//   seam    every pixel of the tab's foot, and of the page under it, is the page's color: no line, no corner that is still round
//   feet    beside the foot the page's color runs out in a curve, on both sides, and a step above it is the frame: in the middle of the strip, for a pinned
//           first tab, for the last beside the new-tab button, and where the strip is scrolled so far that the tab holds at its edge
//   quiet   a tab beside it has no line towards it, and under the pointer a fill that keeps clear of the feet
//   page    no error on the page
// NEGATIVE_CONTROL=round-foot gives the tab four round corners, as the strip's own faces have; `cut-foot` cuts what stands outside its box.
import { mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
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
const ACTIVE = '[data-shell-part="tab"][data-active]';
const CONTROLS = {
  'round-foot': `${ACTIVE} { border-radius: 6px !important; }`,
  'cut-foot': `${ACTIVE} { overflow: clip !important; }`,
};
const control = process.env.NEGATIVE_CONTROL;
if (control && !Object.hasOwn(CONTROLS, control)) throw new Error(`Unknown control ${control}`);
const shots = process.env.SHOTS;
if (shots) mkdirSync(shots, { recursive: true });

const dist = mkdtempSync(path.join(os.tmpdir(), 'frame-'));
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
      rollupOptions: { input: [path.join(here, 'frame-fixture.html')] },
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
    const body = readFileSync(file);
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
const base = `http://127.0.0.1:${server.address().port}/shell/probes/frame-fixture.html`;

/** A picture of a part of the page (whole CSS pixels) as a function from a place in the page to its color. */
async function picture(page, scale, clip) {
  const png = await page.screenshot({ animations: 'disabled', clip });
  const { data, width } = await page.evaluate(async (base64) => {
    const image = new Image();
    image.src = `data:image/png;base64,${base64}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    canvas.width = image.width;
    canvas.height = image.height;
    const context = canvas.getContext('2d', { willReadFrequently: true });
    context.drawImage(image, 0, 0);
    return {
      width: image.width,
      data: [...context.getImageData(0, 0, image.width, image.height).data],
    };
  }, png.toString('base64'));
  return (x, y) => {
    const at = (Math.floor((y - clip.y) * scale) * width + Math.floor((x - clip.x) * scale)) * 4;
    return data.slice(at, at + 3);
  };
}

const far = (a, b) => Math.max(...a.map((channel, index) => Math.abs(channel - b[index])));
const CASES = [
  { name: 'middle', width: 1440, tab: 1 },
  { name: 'pinned first', width: 1440, tab: 0 },
  { name: 'last', width: 1440, tab: 4 },
  { name: 'held at the start', width: 900, tab: 1, scroll: 9999 },
  { name: 'held at the end', width: 900, tab: 4, scroll: -9999 },
];
const problems = [];

for (const engine of engines) {
  const browser = await launch(engine);
  try {
    for (const scale of [1, 2]) {
      for (const [theme, glass] of [
        ['void', true],
        ['void', false],
        ['light', true],
      ]) {
        const page = await browser.newPage({
          viewport: { width: 1440, height: 500 },
          deviceScaleFactor: scale,
        });
        page.on('pageerror', (error) => problems.push(`${engine} page: ${error.message}`));
        await page.goto(`${base}?theme=${theme}`);
        await page.locator(ACTIVE).waitFor();
        await page.evaluate((on) => {
          const root = document.documentElement;
          root.toggleAttribute('data-ov-glass', on);
          // The desktop.
          if (on) root.style.setProperty('background', 'rgb(90 110 130)', 'important');
        }, glass);
        if (control) await page.addStyleTag({ content: CONTROLS[control] });
        for (const { name, width, tab, scroll } of CASES) {
          const where = `${engine} ${scale}x ${theme}${glass ? ' glass' : ''} ${name}`;
          const say = (check, text) => problems.push(`${check}: ${where}: ${text}`);
          await page.setViewportSize({ width, height: 500 });
          await page.locator('[data-shell-part="tab"] [role="tab"]').nth(tab).click();
          await page.mouse.move(700, 300);
          const at = await page.evaluate(
            async ([active, by]) => {
              const face = document.querySelector(active);
              if (by !== undefined) {
                for (let box = face; box; box = box.parentElement) box.scrollLeft += by;
              }
              await new Promise((done) => {
                requestAnimationFrame(() => requestAnimationFrame(done));
              });
              const { left, right, bottom, height } = face.getBoundingClientRect();
              const style = getComputedStyle(face, '::before');
              return { left, right, bottom, height, foot: Number.parseFloat(style.width) };
            },
            [ACTIVE, scroll],
          );
          const x = Math.max(0, Math.floor(at.left) - 40);
          const clip = {
            x,
            y: Math.floor(at.bottom) - 44,
            width: Math.ceil(at.right) + 40 - x,
            height: 60,
          };
          if (shots) {
            await page.screenshot({
              path: path.join(shots, `${where.replaceAll(' ', '-')}.png`),
              clip,
            });
          }

          const color = await picture(page, scale, clip);
          const step = 1 / scale;
          const sheet = color((at.left + at.right) / 2, at.bottom + 4);
          let seam = 0;
          for (let y = at.bottom - 3; y < at.bottom + 3; y += step) {
            for (let x = at.left + 1; x < at.right - 1; x += step) {
              if (far(color(x + step / 2, y + step / 2), sheet) > 1) seam++;
            }
          }
          if (seam > 0) say('seam', `${seam} pixels at the foot are not the page's color`);
          for (const [side, edge, out] of [
            ['left', at.left, -1],
            ['right', at.right, 1],
          ]) {
            const beside = color(edge + out * (step / 2), at.bottom - step / 2);
            const above = color(edge + out * (at.foot - 1), at.bottom - at.foot + 1);
            // The pixel in the corner of tab and page has the page's color but for a little of the curve.
            if (far(beside, sheet) * 3 > far(above, sheet))
              say(
                'feet',
                `${side}: ${beside} beside the foot, ${above} above it, the page ${sheet}`,
              );
            if (far(above, sheet) < 6)
              say('feet', `${side}: the frame does not show above the curve`);
          }
        }

        await page.setViewportSize({ width: 1440, height: 500 });
        await page.locator('[data-shell-part="tab"] [role="tab"]').nth(1).click();
        await page.locator('[data-shell-part="tab"]').nth(2).hover();
        const quiet = await page.evaluate(() => {
          const next = document.querySelectorAll('[data-shell-part="tab"]')[2];
          const fill = getComputedStyle(next, '::after');
          return {
            own: getComputedStyle(next).backgroundColor,
            inset: Number.parseFloat(fill.left),
            line: getComputedStyle(next).borderInlineStartWidth,
          };
        });
        if (quiet.own !== 'rgba(0, 0, 0, 0)' || !(quiet.inset >= 2) || quiet.line !== '0px')
          problems.push(`quiet: ${engine} ${theme}: ${JSON.stringify(quiet)}`);
        await page.close();
      }
    }
  } finally {
    await browser.close();
  }
}

server.close();
rmSync(dist, { recursive: true, force: true });
if (control) {
  const found = problems.filter((text) => /^(?:seam|feet)/.test(text));
  console.log(
    found.length > 0
      ? `detected ${control}: ${found[0]} (${found.length})`
      : `NOT DETECTED: ${control}`,
  );
  if (found.length === 0) process.exitCode = 1;
} else if (problems.length > 0) {
  console.error(problems.join('\n'));
  process.exitCode = 1;
} else {
  console.log(
    `the tab joins its page in ${engines.join(' and ')}: ${CASES.length} places in the strip, solid and glass, 1x and 2x`,
  );
}
