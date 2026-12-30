// What the areas of a window paint, in Chromium and WebKit, from the tokens and the base styles alone.
//   grounds      in every theme, solid and with the window's glass, over a black and a white desktop: the sidebar is the frame, and a page, a group on it
//                and what floats are the same over both desktops. With glass the frame is not, but where a theme is solid (high contrast).
//   one-surface  the sticky header and pinned cell of a table, scrolled over marks, are the color of an ordinary cell.
//   edge         in high contrast the edge of a group is whole on all four sides, where a scroller ends at the group and what the group holds fills it.
//   join         what joins the sheet below it (`data-ov-joins`) is one shape with it, at 1x and 2x, in every shape of a theme: no line between the two; at each
//                side of its foot the corner turned over, which paints the sheet's color inside the curve and nothing outside it.
// NEGATIVE_CONTROL plants a fault that its check alone must trip; ASSERTION_OFF=<check> leaves the check out (rule 28).
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { chromium, webkit } from 'playwright';
import { RADII } from '../tokens/manifest.ts';
import { renderTokensCss } from '../tokens/render.ts';
import { DEFAULT_THEME_ID, THEME_DEFINITIONS } from '../tokens/themes.ts';

const CONTROLS = {
  'opaque-sticky': [
    'one-surface',
    '@layer ov.components { .head, .cell[data-ov-pin] { background: var(--ov-accent); } }',
  ],
  'clear-page': [
    'grounds',
    ':root[data-ov-glass] #content { background: transparent !important; }',
  ],
  'painted-corner': [
    'join',
    "[data-ov-joins='below']::before { background-color: var(--ov-fill); }",
  ],
  'covered-edge': ['edge', "@layer ov.base { [data-ov-area='group']::after { z-index: -1; } }"],
  'line-under': ['join', "[data-ov-joins='below'] { border-block-end: 1px solid red !important; }"],
};
const control = process.env.NEGATIVE_CONTROL;
assert.ok(!control || Object.hasOwn(CONTROLS, control), `Unknown control ${control}`);

const read = async (file) => readFile(path.join(import.meta.dirname, file), 'utf8');
const style = `<style>@layer ov.tokens, ov.reset, ov.base, ov.plugin, ov.components, ov.shell;
${renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID)}
${await read('../src/styles/base.css')}
${await read('../src/components/DataTable/DataTable.module.css')}
${control ? CONTROLS[control][1] : ''}`;

// Boxes with no text, so that the middle of a box is its fill.
const areas = `<!doctype html><html>${style}
body { margin: 0; }
#desktop { background: var(--_desktop); }
#window { display: grid; grid-template-columns: 60px 150px 60px 60px; gap: 10px; padding: 10px; }
#window > * { height: 120px; }
#group { width: 30px; height: 60px; }
.mark { height: 100%; background: var(--ov-accent); }
</style><div id="desktop"><div id="window" data-ov-area="window"><div id="sidebar" data-ov-area="sidebar"></div>
<div data-ov-area="content"><div class="region" id="region" data-ov-scrolls="view" style="height: 120px">
  <table class="table" style="--_table-width: 300px; --_pin-0: 0px"><colgroup>${'<col class="col" style="--_width: 100px">'.repeat(3)}</colgroup>
  <thead><tr><th class="head" data-ov-pin="0" id="pinnedHead"></th><th class="head"></th><th class="head" id="head"></th></tr></thead>
  <tbody><tr class="row">${'<td class="cell"><div class="mark"></div></td>'.repeat(3)}</tr>${'<tr class="row"><td class="cell" data-ov-pin="0" data-id="pinned"></td><td class="cell"><div class="mark"></div></td><td class="cell" data-id="plain"></td></tr>'.repeat(4)}</tbody></table>
</div></div>
<div id="content" data-ov-area="content"><div id="group" data-ov-area="group"></div></div><div id="floating" data-ov-area="floating"></div></div></div></html>`;

const GROUP = { left: 20, top: 10, width: 200, height: 80 };
const edge = `<!doctype html><html>${style}
body { margin: 0; }
#page { width: 260px; height: 100px; }
#scroller { position: absolute; left: ${GROUP.left}px; top: ${GROUP.top}px; width: ${GROUP.width}px; height: ${GROUP.height}px; overflow: hidden; }
#group { height: 100%; }
#held { height: 100%; isolation: isolate; background: var(--ov-fill); }
</style><div id="page" data-ov-area="content"><div id="scroller"><div id="group" data-ov-area="group"><div id="held"></div></div></div></div></html>`;

const TAB = { left: 60, width: 120, top: 10, height: 30 };
const join = `<!doctype html><html>${style}
body { margin: 0; }
#window { position: relative; width: 260px; height: 100px; }
#tab { position: absolute; box-sizing: border-box; left: ${TAB.left}px; top: ${TAB.top}px; width: ${TAB.width}px; height: ${TAB.height}px; }
#sheet { position: absolute; inset: ${TAB.top + TAB.height}px 10px 0; }
</style><div id="window" data-ov-area="window"><div id="tab" data-ov-area="content" data-ov-joins="below"></div><div id="sheet" data-ov-area="content"></div></div></html>`;

/** The pixels at `points`, in CSS pixels, as the engine composited them. */
async function pixels(page, points) {
  const png = await page.screenshot({ animations: 'disabled' });
  return page.evaluate(
    async ({ base64, points }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext('2d', { willReadFrequently: true });
      context.drawImage(image, 0, 0);
      return points.map(([x, y]) => [
        ...context
          .getImageData(Math.floor(x * devicePixelRatio), Math.floor(y * devicePixelRatio), 1, 1)
          .data.slice(0, 3),
      ]);
    },
    { base64: png.toString('base64'), points },
  );
}

const differ = (a, b) => Math.max(...a.map((channel, index) => Math.abs(channel - b[index]))) > 1;

async function dress(page, theme, glass, desktop) {
  await page.evaluate(
    ([theme, glass, desktop]) => {
      const root = document.documentElement;
      root.setAttribute('data-ov-theme', theme);
      root.toggleAttribute('data-ov-glass', glass);
      root.style.setProperty('--_desktop', desktop);
      const region = document.getElementById('region');
      region.scrollLeft = 100;
      region.scrollTop = region.querySelector('tbody > tr').getBoundingClientRect().height;
    },
    [theme, glass, desktop],
  );
  const names = ['window', 'sidebar', 'content', 'group', 'floating'];
  const cells = ['pinned', 'pinnedHead', 'head', 'plain'];
  const points = await page.evaluate(
    ({ names, cells }) => {
      const top = document.getElementById('region').getBoundingClientRect().top;
      const box = (name) => document.getElementById(name).getBoundingClientRect();
      return [
        ...names.map((name) => {
          const at = box(name);
          if (name === 'window') return [at.left + 4, at.top + 4];
          return name === 'content' ? [at.right - 6, at.bottom - 6] : [at.left + 12, at.top + 24];
        }),
        ...cells.map((name) => {
          const at = [...document.querySelectorAll(`#${name}, [data-id='${name}']`)]
            .map((element) => element.getBoundingClientRect())
            .find((rect) => rect.top >= top);
          return [at.left + 20, at.top + at.height / 2];
        }),
      ];
    },
    { names, cells },
  );
  const got = await pixels(page, points);
  return Object.fromEntries([...names, ...cells].map((name, index) => [name, got[index]]));
}

async function areaFindings(page) {
  const findings = [];
  await page.setContent(areas);
  for (const { id } of THEME_DEFINITIONS) {
    for (const glass of [false, true]) {
      const where = `${id}${glass ? ' glass' : ''}`;
      const [black, white] = [
        await dress(page, id, glass, 'rgb(0 0 0)'),
        await dress(page, id, glass, 'rgb(255 255 255)'),
      ];
      const through = glass && !id.startsWith('high-contrast-');
      const say = (check, text) => findings.push([check, `${where}: ${text}`]);
      if (differ(black.window, white.window) !== through)
        say('grounds', `the frame is ${black.window} over black and ${white.window} over white`);
      if (differ(black.window, black.sidebar)) say('grounds', 'the sidebar is not the frame');
      for (const name of ['content', 'group', 'floating'])
        if (differ(black[name], white[name])) say('grounds', `the desktop shows through ${name}`);
      for (const name of ['pinned', 'pinnedHead', 'head'])
        if (differ(black[name], black.plain))
          say('one-surface', `${name} is ${black[name]}, a cell ${black.plain}`);
    }
  }

  return findings;
}

async function edgeFindings(page) {
  const findings = [];
  await page.setContent(edge);
  for (const { id } of THEME_DEFINITIONS.filter((theme) => theme.id.startsWith('high-contrast-'))) {
    await page.evaluate((theme) => {
      document.documentElement.setAttribute('data-ov-theme', theme);
    }, id);
    const { left, top, width, height } = GROUP;
    const [x, y] = [left + width / 2, top + height / 2];
    const [held, ...sides] = await pixels(page, [
      [x, y],
      [x, top + 0.5],
      [left + width - 0.5, y],
      [x, top + height - 0.5],
      [left + 0.5, y],
    ]);
    sides.forEach((side, index) => {
      if (!differ(side, held))
        findings.push([
          'edge',
          `${id}: no edge at the ${['top', 'right', 'bottom', 'left'][index]}`,
        ]);
    });
  }

  return findings;
}

async function joinFindings(page, scale) {
  const findings = [];
  await page.setContent(join);
  // A line at the edge would hide the shape that is measured; high contrast has one on purpose, along the curve.
  for (const { id } of THEME_DEFINITIONS.filter(
    (theme) => !theme.id.startsWith('high-contrast-'),
  )) {
    for (const shape of Object.keys(RADII)) {
      const radius = RADII[shape].group;
      await page.evaluate(
        ([theme, radius]) => {
          document.documentElement.setAttribute('data-ov-theme', theme);
          document.documentElement.style.setProperty('--ov-radius-group', `${radius}px`);
        },
        [id, radius],
      );
      const foot = TAB.top + TAB.height;
      const { left } = TAB;
      const right = left + TAB.width;
      // On the diagonal of each foot, from the middle of its circle towards the corner of tab and sheet.
      const diagonal = (away) => away / Math.SQRT2;
      const ends = [
        [left - radius, 1],
        [right + radius, -1],
      ];
      const seam = Array.from({ length: 6 * scale }, (_, step) => [
        left + TAB.width / 2,
        foot - 3 + (step + 0.5) / scale,
      ]);
      const points = [
        [3, 3],
        [130, foot + 30],
        ...seam,
        ...ends.map(([x, to]) => [
          x + to * diagonal(radius - 2),
          foot - radius + diagonal(radius - 2),
        ]),
        ...ends.map(([x, to]) => [
          x + to * diagonal(radius + 2),
          foot - radius + diagonal(radius + 2),
        ]),
        ...ends.map(([x, to]) => [x + to * 0.5, foot - radius + 0.5]),
      ];
      const [frame, sheet, ...rest] = await pixels(page, points);
      const between = rest.splice(0, seam.length);
      const where = `${id} ${shape} ${scale}x`;
      if (!differ(frame, sheet)) findings.push(['join', `${where}: frame and sheet are one color`]);
      if (between.some((pixel) => differ(pixel, sheet)))
        findings.push([
          'join',
          `${where}: a line between the tab and the sheet: ${between.join(' | ')}`,
        ]);
      const expected = [frame, frame, sheet, sheet, frame, frame];
      rest.forEach((pixel, index) => {
        if (differ(pixel, expected[index]))
          findings.push([
            'join',
            `${where}: ${index % 2 ? 'right' : 'left'} foot, ${['outside the curve', 'inside it', 'its far corner'][index >> 1]}: ${pixel}, not ${expected[index]}`,
          ]);
      });
    }
  }

  return findings;
}

let failed = false;
for (const engine of [chromium, webkit]) {
  const browser = await engine.launch();
  try {
    const findings = [];
    for (const scale of [1, 2]) {
      const page = await browser.newPage({
        viewport: { width: 400, height: 200 },
        deviceScaleFactor: scale,
      });
      if (scale === 1) findings.push(...(await areaFindings(page)));
      findings.push(...(await edgeFindings(page)), ...(await joinFindings(page, scale)));
      await page.close();
    }

    const heard = findings.filter(([check]) => process.env.ASSERTION_OFF !== check);
    if (control) {
      const [check] = CONTROLS[control];
      const found = heard.length > 0 && heard.every(([name]) => name === check);
      console.log(
        `${engine.name()}: ${found ? `detected ${control}: ${check} (${heard.length}, first: ${heard[0][1]})` : `NOT DETECTED: ${control} ${heard.map(([name]) => name).join()}`}`,
      );
      failed ||= !found;
      continue;
    }

    assert.deepEqual(heard, []);
    console.log(
      `${engine.name()}: grounds and one-surface in ${THEME_DEFINITIONS.length} themes, solid and glass; the join in ${Object.keys(RADII).length} shapes at 1x and 2x`,
    );
  } finally {
    await browser.close();
  }
}

if (failed) process.exitCode = 1;
