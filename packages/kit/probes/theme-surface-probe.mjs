// Theme surface paint, in Chromium and WebKit.
//   opaque     a translucent theme colour paints its audited opaque mix when the material is opaque (renderThemeRule's runtime path).
//   one-surface  a DataTable's sticky header and pinned cell, scrolled over content, render the colour of an ordinary cell: in all nine themes,
//              at content opacity 100 and 40, on the opaque and the in-page material (where the backdrop is known and the cover is exact);
//              a coloured marker in the cells that pass under them never shows. The region is scrolled
//              by its own scroll position and read at once, with no `data-ov-scrolled`: the first frame, before React can have committed it.
//   glass      the same, on the glass material, where the backdrop is the desktop: reported, not asserted (black and white stand in for the
//              desktop, content and chrome opacity 40), since no paint of a sticky cell can match an unknown backdrop. Here alone the header is clear
//              on that first frame (not in a high contrast theme), so the report reads the state DataTable commits after it.
// NEGATIVE_CONTROL=opaque-sticky paints the header and the pins the island plane again (the defect): it must trip `one-surface` and nothing else,
// and pass undetected with ASSERTION_OFF=one-surface (rule 28). The control prints `detected` and exits 0, or `NOT DETECTED` and exits 1.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { chromium, webkit } from 'playwright';
import { renderThemeRule } from '../src/theme/renderThemeRule.ts';
import { renderTokensCss } from '../tokens/render.ts';
import { DEFAULT_THEME_ID, THEME_DEFINITIONS } from '../tokens/themes.ts';

const control = process.env.NEGATIVE_CONTROL;
const CONTROLS = { 'opaque-sticky': 'one-surface' };
assert.ok(!control || Object.hasOwn(CONTROLS, control), `Unknown control ${control}`);

const tokens = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
const table = await readFile(
  path.join(import.meta.dirname, '../src/components/DataTable/DataTable.module.css'),
  'utf8',
);
const planted =
  control === 'opaque-sticky'
    ? '@layer ov.components { .head, .head[data-ov-pin], .cell[data-ov-pin] { background-color: var(--ov-bg-island); } }'
    : '';

// Three 100 px columns in a 150 px region: scrolled 100 px sideways and one row down, the marked column passes under the pin and the marked row
// under the header. Cells hold no text, so a cell's centre is its fill.
const COLUMN = 100;
const fixture = `<!doctype html>
<style>@layer ov.tokens, ov.reset, ov.base, ov.plugin, ov.components, ov.shell; ${tokens} ${table} ${planted}
  @layer ov.shell {
    body { margin: 0; }
    .desktop { padding: 0; background: var(--_desktop, transparent); }
    .backdrop { background-color: var(--ov-surface-backdrop); }
    .chrome { padding: 8px; background-color: var(--ov-surface-chrome); }
    .island { width: 150px; height: 120px; background-color: var(--ov-surface-content); }
    .mark { height: 100%; background-color: var(--ov-accent); }
  }
</style>
<div class="desktop"><div class="backdrop"><div class="chrome"><div class="island">
  <div class="region" id="region">
    <table class="table" style="--_table-width: ${3 * COLUMN}px; --_pin-0: 0px">
      <colgroup>${'<col class="col" style="--_width: 100px">'.repeat(3)}</colgroup>
      <thead><tr><th class="head" data-ov-pin="0" id="pinned-head"></th><th class="head"></th><th class="head" id="head"></th></tr></thead>
      <tbody>
        <tr class="row"><td class="cell" data-ov-pin="0"><div class="mark"></div></td><td class="cell"><div class="mark"></div></td><td class="cell"><div class="mark"></div></td></tr>
        ${'<tr class="row"><td class="cell" data-ov-pin="0" id="pinned"></td><td class="cell"><div class="mark"></div></td><td class="cell" id="plain"></td></tr>'.repeat(4)}
      </tbody>
    </table>
  </div>
</div></div></div></div>`;

/** The colour at the centre of each named element, read from a screenshot (what the engine composited, not what the style says). */
async function sample(page, ids) {
  const png = await page.screenshot({ animations: 'disabled', scale: 'css' });
  const centres = await page.evaluate(
    (names) =>
      names.map((name) => {
        const box = [...document.querySelectorAll(`#${name}`)]
          .map((element) => element.getBoundingClientRect())
          .find(
            (rect) => rect.top >= document.getElementById('region').getBoundingClientRect().top,
          );
        return [
          Math.round(box.left + Math.min(box.width, 40) / 2),
          Math.round(box.top + box.height / 2),
        ];
      }),
    ids,
  );
  return page.evaluate(
    async ({ base64, points }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext('2d');
      context.drawImage(image, 0, 0);
      return points.map(([x, y]) => [...context.getImageData(x, y, 1, 1).data.slice(0, 3)]);
    },
    { base64: png.toString('base64'), points: centres },
  );
}

const delta = (a, b) => Math.max(...a.map((channel, index) => Math.abs(channel - b[index])));

/** Load one setting, scroll the region over the marks and read the pinned cell, the pinned header, a header and an ordinary cell. */
async function surfaces(page, { theme, material, content, chrome = 100, desktop }) {
  await page.evaluate(
    ({ theme, material, content, chrome, desktop }) => {
      const root = document.documentElement;
      root.setAttribute('data-ov-theme', theme);
      root.setAttribute('data-ov-material', material);
      for (const [role, value] of [
        ['content', content],
        ['chrome', chrome],
      ]) {
        if (value === 100) root.removeAttribute(`data-ov-${role}-opacity`);
        else root.setAttribute(`data-ov-${role}-opacity`, String(value));
      }
      document.querySelector('.desktop').style.setProperty('--_desktop', desktop);
      const region = document.getElementById('region');
      region.removeAttribute('data-ov-scrolled');
      region.scrollTo(0, 0);
      region.scrollLeft = 100;
      region.scrollTop = region.querySelector('tbody > tr').getBoundingClientRect().height;
      // What DataTable's scroll handler commits (unit test: "names the axes it is scrolled on"). Only glass needs it to paint the cover.
      if (material === 'glass') region.setAttribute('data-ov-scrolled', 'inline block');
    },
    { theme, material, content, chrome, desktop },
  );
  const [pinned, pinnedHead, head, plain] = await sample(page, [
    'pinned',
    'pinned-head',
    'head',
    'plain',
  ]);
  return { pinned, pinnedHead, head, plain };
}

/** `one-surface`: every sticky paint within a channel step of the ordinary cell where the backdrop is known. */
async function oneSurface(page) {
  const findings = [];
  for (const { id } of THEME_DEFINITIONS) {
    // In-page also runs chrome at 40%, so that the cover's chain (content onto chrome onto the known backdrop) is proved, not only its last step.
    for (const [material, chromes] of [
      ['opaque', [100]],
      ['in-page', [100, 40]],
    ]) {
      for (const chrome of chromes) {
        for (const content of [100, 40]) {
          const got = await surfaces(page, {
            theme: id,
            material,
            content,
            chrome,
            desktop: 'transparent',
          });
          for (const part of ['pinned', 'pinnedHead', 'head']) {
            if (delta(got[part], got.plain) > 1)
              findings.push(
                `${id} ${material} content ${content}% chrome ${chrome}%: ${part} ${got[part]} against the cell's ${got.plain}`,
              );
          }
        }
      }
    }
  }
  return findings;
}

/** The glass report: the largest channel difference between a sticky paint and an ordinary cell, over a black and a white desktop. */
async function glass(page) {
  const rows = [];
  for (const { id } of THEME_DEFINITIONS) {
    let worst = 0;
    for (const desktop of ['rgb(0 0 0)', 'rgb(255 255 255)']) {
      for (const chrome of [100, 40]) {
        const got = await surfaces(page, {
          theme: id,
          material: 'glass',
          content: 40,
          chrome,
          desktop,
        });
        worst = Math.max(worst, delta(got.pinned, got.plain), delta(got.head, got.plain));
        const atRest = await page.evaluate(() => {
          document.getElementById('region').removeAttribute('data-ov-scrolled');
          return getComputedStyle(document.getElementById('head')).backgroundColor;
        });
        assert.equal(
          atRest === 'rgba(0, 0, 0, 0)',
          !id.startsWith('high-contrast-'),
          `${id} glass: only a cover that cannot equal the surface is cleared at rest, got ${atRest}`,
        );
        if (chrome === 100)
          assert.ok(
            delta(got.head, got.plain) <= 1,
            `${id} glass, chrome 100%: the cover is exact when chrome is opaque, got ${got.head} against ${got.plain}`,
          );
      }
    }
    rows.push(`${id} ${worst}`);
  }
  return rows;
}

const fills = [
  ['chrome', { colour: 'bg-window', opacity: 'chrome' }],
  ['content', { colour: 'bg-island', opacity: 'content' }],
];
let undetected = false;
for (const engine of [chromium, webkit]) {
  const browser = await engine.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 400, height: 300 } });
    if (control) {
      await page.setContent(fixture);
      const findings = (await oneSurface(page)).filter(
        () => process.env.ASSERTION_OFF !== CONTROLS[control],
      );
      if (findings.length > 0)
        console.log(
          `${engine.name()}: detected ${control}: ${CONTROLS[control]} (${findings.length} settings, first: ${findings[0]})`,
        );
      else {
        console.log(`${engine.name()}: NOT DETECTED: ${control}`);
        undetected = true;
      }
      continue;
    }

    // opaque
    for (const [alpha, expected] of [
      ['00', 'rgb(0, 0, 0)'],
      ['80', 'rgb(128, 128, 128)'],
    ]) {
      for (const forceOpaque of [true, false]) {
        const theme = {
          id: 'plugin:probe/test/night',
          scheme: 'dark',
          colors: {
            'bg-window': '#000000',
            'bg-island': `#FFFFFF${alpha}`,
            'border-control': '#707378',
          },
        };
        const css = renderThemeRule(theme, [], fills, '--ov-', false, forceOpaque, undefined, true);
        await page.setContent(
          `<html data-ov-theme="${theme.id}" data-ov-material="opaque"><style>@layer ov.tokens {${css}} main{background:var(--ov-surface-content)}</style><main></main></html>`,
        );
        assert.equal(
          await page.locator('main').evaluate((el) => getComputedStyle(el).backgroundColor),
          expected,
        );
        assert.equal(await page.locator('html').getAttribute('style'), null);
      }
    }
    console.log(`${engine.name()}: opaque and forced-opaque theme surface paint passed`);

    await page.setContent(fixture);
    assert.deepEqual(
      await oneSurface(page),
      [],
      'one-surface: a sticky cell must render as the cells beside it',
    );
    console.log(
      `${engine.name()}: one-surface: header and pinned cell equal an ordinary cell in ${THEME_DEFINITIONS.length} themes, opaque and in-page, content 100% and 40%, with the marks hidden`,
    );
    console.log(
      `${engine.name()}: glass (content 40%, chrome 100% and 40%, black and white desktop), worst channel delta per theme: ${(await glass(page)).join(', ')}`,
    );
  } finally {
    await browser.close();
  }
}

if (undetected) process.exitCode = 1;
