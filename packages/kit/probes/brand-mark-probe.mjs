// The kit's BrandMark part on the REAL ui-next parts page, in WebKit and Chromium at 1440 x 900 and 1280 x 800, in every theme the frame's own "Next theme" button flips through.
//
//   node packages/kit/probes/brand-mark-probe.mjs      builds ui-next into a temp dir, serves it, runs every step
//
// Environment: DIST=<dir> reuses a build of ui-next; ENGINES=webkit,chromium; VIEWPORTS=1440x900,1280x800; SHOTS=<dir> writes a screenshot of the BrandMark examples in every theme in WebKit
// (brand-mark-<theme>-<viewport>.png, device pixel ratio 2; the part alone: brand-mark-<theme>-closeup.png); REPORT=<file> writes the JSON; NEGATIVE_CONTROL=<name> runs the probe twice per engine at 1440 x 900,
// clean and with the fault planted, and prints `detected: ...` and exits 0 when the fault is seen by the assertion it is named for and by no other and the clean run is silent (1: NOT DETECTED; 2: it trips another
// assertion; 3: the clean run is not silent); ASSERTION_OFF=<regexp> drops every failure whose text matches, and ASSERTION_OFF=says drops the control's own assertion: with it the same fault must pass undetected
// (exit 1), which shows the control trips only the assertion it is named for (docs/ui-next/AGENTS.md, rule 28).
//
// The assertions, each one named (the id in a failure's text):
//   themes   the frame visits all nine themes
//   count    each mark draws exactly one version, and a kind with no mark draws its glyph and no image; the page draws every mark of the kit (the one of Mark, the three of Sizes and one of each in Marks)
//   version  the version drawn is the file of the mark for the theme's colour scheme (`<id>-light.svg` in a light theme, `<id>-dark.svg` in a dark one; the one file `<id>.svg` of a mark with one version for both; PostgreSQL's blue and white files; Kubernetes' colour icon), byte for byte. Read from the image the page draws, not from the stylesheet
//   drawn    the image is decoded (a natural width) and laid out
//   size     the image is 16 px in a tile of 16 or 20 and 20 px in a tile of 24, in a box of the tile's own size
//   page     no error on the page
import { THEME_DEFINITIONS } from '../tokens/themes.ts';
import { execSync } from 'node:child_process';
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { launch } from './probe-lib.mjs';
import { buildUiNext, serve } from './serve.mjs';

const SIZES = {
  '1440x900': { width: 1440, height: 900 },
  '1280x800': { width: 1280, height: 800 },
};
const engines = (process.env.ENGINES ?? 'webkit,chromium').split(',');
const viewports = (process.env.VIEWPORTS ?? '1440x900,1280x800').split(',');
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
let OFF =
  process.env.ASSERTION_OFF && process.env.ASSERTION_OFF !== 'says'
    ? new RegExp(process.env.ASSERTION_OFF)
    : null;
const SHOTS = process.env.SHOTS;
const REPORT = process.env.REPORT;
const THEME_COUNT = THEME_DEFINITIONS.length;

// The files each mark draws, by id: the one the kit draws in a light theme and the one in a dark theme (BrandMark/marks.ts, which this reads from the artwork directory and not from the source).
const ARTWORK = path.resolve(import.meta.dirname, '../src/components/BrandMark/artwork');
const FILES = readdirSync(ARTWORK).filter((name) => name.endsWith('.svg'));
const OWNERS = {
  kubernetes: ['kubernetes-icon-color.svg', 'kubernetes-icon-color.svg'],
  postgresql: ['PostgreSQL_logo.1color_blue.svg', 'PostgreSQL_logo.1color_white.svg'],
};
const EXPECTED = {};
for (const name of FILES) {
  const id = name.replace(/(?:-light|-dark)?\.svg$/, '');
  if (OWNERS[id] !== undefined || /^(?:PostgreSQL|kubernetes-icon)/.test(name)) continue;
  const light = FILES.includes(`${id}-light.svg`) ? `${id}-light.svg` : `${id}.svg`;
  const dark = FILES.includes(`${id}-dark.svg`) ? `${id}-dark.svg` : `${id}.svg`;
  EXPECTED[id] = {
    light: readFileSync(path.join(ARTWORK, light), 'utf8'),
    dark: readFileSync(path.join(ARTWORK, dark), 'utf8'),
  };
}

for (const [id, [light, dark]] of Object.entries(OWNERS))
  EXPECTED[id] = {
    light: readFileSync(path.join(ARTWORK, light), 'utf8'),
    dark: readFileSync(path.join(ARTWORK, dark), 'utf8'),
  };

const failures = [];
const report = { runs: {} };
let checks = 0;

function check(ok, where, id, message) {
  checks += 1;
  if (ok) return;
  const text = `${where} ${id}: ${message}`;
  if (OFF !== null && OFF.test(` ${id}: `)) return;
  failures.push(text);
}

/** What the page draws for each BrandMark in the examples: the box, the images and what each is. Read in the page. */
const read = (page) =>
  page.evaluate(() => {
    const decode = (image) =>
      decodeURIComponent(image.getAttribute('src').replace('data:image/svg+xml,', ''));
    const marks = [
      ...document.querySelectorAll('[data-example^="BrandMark/"] [data-ov-brand]'),
    ].map((box) => {
      const visible = [...box.querySelectorAll('img')].filter(
        (image) => getComputedStyle(image).display !== 'none',
      );
      return {
        brand: box.getAttribute('data-ov-brand'),
        size: Number(box.getAttribute('data-ov-size')),
        box: Math.round(box.getBoundingClientRect().width),
        visible: visible.length,
        svg: visible.map((image) => decode(image)),
        drawn: visible.map(
          (image) => image.naturalWidth > 0 && image.getBoundingClientRect().width > 0,
        ),
        width: visible.map((image) => Math.round(image.getBoundingClientRect().width)),
      };
    });
    const bare = [
      ...document.querySelectorAll(
        '[data-example="BrandMark/WithoutMark"] [data-ov-tone][data-ov-size]',
      ),
    ].map((tile) => ({
      images: tile.querySelectorAll('img').length,
      glyphs: tile.querySelectorAll('svg').length,
    }));
    return {
      theme: document.documentElement.getAttribute('data-ov-theme'),
      scheme: getComputedStyle(document.documentElement).colorScheme,
      marks,
      bare,
    };
  });

function assertTheme(state, where) {
  const light = state.scheme.includes('light');
  const label = `${where} ${state.theme}`;
  const wanted = 4 + Object.keys(EXPECTED).length;
  check(
    state.marks.length === wanted,
    label,
    'count',
    `${state.marks.length} marks on the page, want ${wanted} (one in Mark, three in Sizes, one of each of the ${Object.keys(EXPECTED).length} marks in Marks)`,
  );
  for (const mark of state.marks) {
    check(
      mark.visible === 1,
      label,
      'count',
      `a mark of size ${mark.size} draws ${mark.visible} images, want 1`,
    );
    const files = EXPECTED[mark.brand];
    check(
      files !== undefined && mark.svg[0] === (light ? files.light : files.dark),
      label,
      'version',
      `the ${mark.brand} mark does not draw its file for a ${state.scheme} theme`,
    );
    check(
      mark.drawn[0] === true,
      label,
      'drawn',
      `a mark of size ${mark.size} is not decoded and laid out`,
    );
    check(
      mark.box === mark.size,
      label,
      'size',
      `the box of a tile of ${mark.size} is ${mark.box} px`,
    );
    check(
      mark.width[0] === (mark.size === 24 ? 20 : 16),
      label,
      'size',
      `the image of a tile of ${mark.size} is ${mark.width[0]} px`,
    );
  }

  check(
    state.bare.length === 2 && state.bare.every((tile) => tile.images === 0 && tile.glyphs === 1),
    label,
    'count',
    `a kind with no mark draws ${JSON.stringify(state.bare)}, want one glyph and no image in each of two tiles`,
  );
}

async function steps(page, where, viewport, engine) {
  const seen = new Set();
  for (let step = 0; step < THEME_COUNT + 1; step += 1) {
    const state = await read(page);
    if (seen.has(state.theme)) break;
    seen.add(state.theme);
    assertTheme(state, where);
    if (SHOTS !== undefined && engine === 'webkit') {
      await page.screenshot({
        path: path.join(SHOTS, `brand-mark-${state.theme}-${viewport}.png`),
      });
      if (viewport === '1440x900')
        await page
          .locator('[data-example="BrandMark/Mark"]')
          .locator('xpath=ancestor::div[1]')
          .screenshot({ path: path.join(SHOTS, `brand-mark-${state.theme}-closeup.png`) });
    }

    await page.getByRole('button', { name: 'Next theme' }).click();
  }

  check(
    seen.size === THEME_COUNT,
    where,
    'themes',
    `${seen.size} themes visited, want ${THEME_COUNT}`,
  );
}

// ---- the faults a control plants ----------------------------------------------------------------------------------------------------
const CONTROLS = {
  'light-shows-dark-version': {
    says: / version: /,
    fault: 'a light surface draws the version for a dark one',
    plant: (page) =>
      page.addStyleTag({
        content:
          '[data-ov-brand] img:first-child { display: block !important; } [data-ov-brand] img:last-child { display: none !important; }',
      }),
  },
  'image-stretched': {
    says: / size: /,
    fault: 'the image is stretched to 40 px, outside the glyph size',
    plant: (page) =>
      page.addStyleTag({
        content: '[data-ov-brand] img { width: 40px !important; height: 40px !important; }',
      }),
  },
};

async function runOne(browser, engine, viewport, partsUrl, plant) {
  const errors = [];
  const context = await browser.newContext({ viewport: SIZES[viewport], deviceScaleFactor: 2 });
  const page = await context.newPage();
  page.on('pageerror', (error) => errors.push(error.message));
  page.on(
    'console',
    (message) =>
      message.type() === 'error' &&
      !message.text().startsWith('Failed to load resource') &&
      errors.push(message.text()),
  );
  page.on(
    'response',
    (response) =>
      response.status() >= 400 &&
      !/\/(?:favicon\.ico|wails\/(?:custom\.js|runtime))$/.test(response.url()) &&
      errors.push(`${response.status()} ${response.url()}`),
  );
  await page.goto(`${partsUrl}&part=BrandMark`);
  await page.waitForSelector('[data-example="BrandMark/Mark"] [data-ov-brand]');
  if (plant) await plant(page);
  const where = `${engine}@${viewport}`;
  try {
    await steps(page, where, viewport, engine);
  } catch (error) {
    failures.push(`${where} page: the step threw: ${String(error.message).split('\n')[0]}`);
  }

  for (const message of errors) check(false, where, 'page', `error: ${message}`);
  checks += 1;
  await context.close();
}

async function runControl(partsUrl) {
  const control = CONTROLS[CONTROL];
  if (control === undefined)
    throw new Error(
      `no control named ${CONTROL}; the controls are ${Object.keys(CONTROLS).join(', ')}`,
    );
  if (process.env.ASSERTION_OFF === 'says') OFF = control.says;
  let code = 0;
  for (const engine of engines) {
    const browser = await launch(engine);
    const clean = [];
    const planted = [];
    for (const [into, plant] of [
      [clean, null],
      [planted, control.plant],
    ]) {
      failures.length = 0;
      await runOne(browser, engine, '1440x900', partsUrl, plant);
      into.push(...failures);
    }

    await browser.close();
    if (clean.length > 0) {
      console.log(
        `INVALID: ${CONTROL} (${engine}): the clean run is not silent, so the control proves nothing:\n  ${clean.join('\n  ')}`,
      );
      code = Math.max(code, 3);
      continue;
    }

    const strays = planted.filter((text) => !control.says.test(text));
    if (strays.length > 0) {
      console.log(
        `INVALID: ${CONTROL} (${engine}; ${control.fault}) trips assertions it is not named for: ${strays.slice(0, 3).join(' | ')}`,
      );
      code = Math.max(code, 2);
    } else if (planted.length === 0) {
      console.log(`NOT DETECTED: ${CONTROL} (${engine}; ${control.fault})`);
      code = Math.max(code, 1);
    } else {
      console.log(`detected: ${CONTROL} (${engine}; ${control.fault}): ${planted[0]}`);
    }
  }

  return code;
}

console.log(`uptime: ${execSync('uptime').toString().trim()}`);
const started = Date.now();
if (SHOTS !== undefined) mkdirSync(SHOTS, { recursive: true });
const dist = buildUiNext();
const { server, partsUrl } = await serve(dist);
let code = 0;
try {
  if (CONTROL !== '') {
    code = await runControl(partsUrl);
  } else {
    for (const engine of engines) {
      const browser = await launch(engine);
      for (const viewport of viewports) await runOne(browser, engine, viewport, partsUrl, null);
      await browser.close();
    }

    const unique = [...new Set(failures)];
    for (const text of unique) console.log(`FAIL ${text}`);
    console.log(
      `brand-mark-probe: ${checks} checks, ${unique.length} failures (${((Date.now() - started) / 1000).toFixed(1)}s in all)`,
    );
    if (REPORT !== undefined)
      writeFileSync(
        REPORT,
        `${JSON.stringify({ checks, failures: unique, ...report }, null, 1)}\n`,
      );
    code = unique.length === 0 ? 0 : 1;
  }
} finally {
  server.close();
}

process.exit(code);
