// Probes the shell's rail in WebKit and Chromium at 1440 x 900 and 1280 x 800 (decision A15; 1030 x 720 is retired).
// The shell is read on the fixture (fixture.tsx `?case=injected`: the real `Shell` with the registration of the mock's reference screen, whose rail has three entries, the first of them
// current). The mock's rail (mock-rail.json, made by mock-rail-measure.mjs from the mock's own two rails) is the reference for what the owner did NOT change: the track (40 px, at the mock's
// place), the tab stop, which entry is open, the tip that opens at once, the colours of an entry at rest and under the pointer, and the radius.
//
// What the owner changed (WS2, "Rail ordering and interaction"), and this probe holds to the new numbers and not the mock's:
//   geometry   an entry is the whole cell: as wide as the track (40 px, the mock's 37 x 40 target with a 30 x 30 face inset 5 px before and 2 px after is gone) and 40 px high, so the cells touch and the
//              target and the paint are one box; the glyph is 24 px (the mock's 20) and sits in the middle of the cell, with the same room on both sides.
//   selection  the open entry keeps its ink and has the fill of what is chosen (`--ov-chosen-fill`) and no bar, whatever the pointer or the focus does; another entry has the hover fill (`--ov-hover`) under the pointer. Both as they are at the entry: the look says
//              what is chosen by a fill, in the rail as in a list.
//   focus      the ring is the theme's (`--ov-focus-ring`), drawn inside the cell (3 px, offset -3 px).
//
//   node ui-next/shell/probes/rail-probe.mjs        builds the fixture into a temp dir, serves it, probes it
//
//   FIXTURE_DIST=<dir>   probe an existing build      FONT_DELAY_MS=40   as a runner serves fonts      ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   (defaults: both of each)
//   REPORT=<file>   the full report as JSON      SHOTS=<dir>   a screenshot per engine and viewport
//
// What it checks, per engine and viewport:
//   geometry   the track against the mock's; every entry's cell (40 x 40, from the track's left edge, one under another), its glyph (24 px, centred, equal room before and after); the entry that holds
//              the tab stop; the tip that opens at once
//   paint      the entry's fill, outline and radius, and its colour, exactly, in the states rest (the open entry, another entry), hover, hover over the open entry, a keyboard focus, the open entry
//              focused, and the open entry while the sidebar has the focus
// What it does not compare: where the tip opens. The mock opens a rail tip to the right of the tool; the kit's tooltip host opens below its trigger and `tip` has no side option
// (docs/ui-next/status/S2a.md, "Known differences"). Exit code 1 when anything else differs.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { ENGINES, normalizeFont } from '../../../packages/kit/probes/probe-lib.mjs';
import { NATIVE_VIEWPORTS, buildFixtures, open, serveFixtures, sleep } from './harness.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const reference = JSON.parse(readFileSync(path.join(here, 'mock-rail.json'), 'utf8'));
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(NATIVE_VIEWPORTS).join(',')).split(',');
const SHOTS = process.env.SHOTS;
if (SHOTS) mkdirSync(SHOTS, { recursive: true });

const failures = [];
const report = { geometry: {}, states: {}, notes: [] };
const fail = (where, what) => failures.push(`${where}: ${what}`);
const ENTRIES = 3;
/** The cell of an entry, and the glyph in it, in pixels (the kit's `RailItem`). */
const CELL = 40;
const GLYPH = 24;
const url = (origin) => `${origin}/shell/probes/fixture.html?case=injected`;

// ---------------------------------------------------------------------------------------------------------------------------
// The shell's side of the reading, from the shell's own markup.
const READ = () => {
  const r2 = (v) => Math.round(v * 100) / 100;
  const rect = (el) => {
    if (!el) return null;
    const b = el.getBoundingClientRect();
    return [r2(b.x), r2(b.y), r2(b.width), r2(b.height)];
  };
  const rail = document.querySelector('[data-shell-part="rail"]');
  const buttons = rail === null ? [] : [...rail.querySelectorAll('button')];
  return {
    track: rect(rail),
    buttons: buttons.map(rect),
    glyphs: buttons.map((button) => rect(button.querySelector('svg'))),
    open: buttons.map((button) => button.getAttribute('aria-current') === 'true'),
    stops: buttons.map((button) => button.tabIndex),
    tip: buttons.map((button) => ({
      delay: button.getAttribute('data-ov-tip-delay'),
      text: button.getAttribute('data-ov-tip'),
    })),
  };
};

/** Compares the shell's reading with what the mock says of what is unchanged and with the owner's numbers for what changed: the largest difference, and a line for each beyond the tolerance. */
function compareGeometry(mock, shell, where, tolerance = 1) {
  let worst = 0;
  const near = (name, a, b, keys = [0, 1, 2, 3]) => {
    if (a === null || a === undefined || b === null || b === undefined) {
      fail(`geometry ${where}`, `${name}: the shell does not draw it`);
      return;
    }
    for (const k of keys) {
      const delta = Math.round(Math.abs(a[k] - b[k]) * 100) / 100;
      worst = Math.max(worst, delta);
      if (delta > tolerance)
        fail(
          `geometry ${where}`,
          `${name}[${'xywh'[k]}]: wanted ${a[k]} shell ${b[k]} (off by ${delta})`,
        );
    }
  };
  if (shell.buttons.length !== ENTRIES)
    fail(
      `geometry ${where}`,
      `${shell.buttons.length} entries, the reference screen has ${ENTRIES}`,
    );
  near('track', mock.second.track, shell.track);
  const [x, y] = shell.track ?? [0, 0];
  for (let index = 0; index < ENTRIES; index += 1) {
    const name = `entry ${index + 1}`;
    // The whole cell, one under another from the top of the track: as wide as the track, 40 px high.
    near(`${name} cell`, [x, y + index * CELL, shell.track?.[2] ?? 0, CELL], shell.buttons[index]);
    near(
      `${name} glyph size`,
      [0, 0, GLYPH, GLYPH],
      [0, 0, ...(shell.glyphs[index] ?? [0, 0, 0, 0]).slice(2)],
      [2, 3],
    );
    // The glyph is in the middle of the cell, with the same room before it and after it.
    const cell = shell.buttons[index];
    const glyph = shell.glyphs[index];
    if (cell && glyph) {
      const before = glyph[0] - cell[0];
      const after = cell[0] + cell[2] - (glyph[0] + glyph[2]);
      worst = Math.max(worst, Math.abs(before - after));
      if (Math.abs(before - after) > 0.5)
        fail(
          `geometry ${where}`,
          `${name}: ${before} px before the glyph and ${after} px after it, not the same`,
        );
      near(
        `${name} glyph centre`,
        [cell[0] + cell[2] / 2, cell[1] + cell[3] / 2, 0, 0],
        [glyph[0] + glyph[2] / 2, glyph[1] + glyph[3] / 2, 0, 0],
        [0, 1],
      );
    }
  }
  const stops = mock.second.stops.slice(0, ENTRIES);
  if (shell.stops.join() !== stops.join())
    fail(
      `geometry ${where}`,
      `tab stops ${shell.stops.join()}, the mock's rail has ${stops.join()}`,
    );
  if (JSON.stringify(shell.open) !== JSON.stringify(mock.second.open.slice(0, ENTRIES)))
    fail(
      `geometry ${where}`,
      `open marks ${shell.open.join()}, the mock's rail has ${mock.second.open.slice(0, ENTRIES).join()}`,
    );
  shell.tip.forEach((entry, index) => {
    if (entry.delay !== mock.second.tip[index].delay)
      fail(
        `geometry ${where}`,
        `entry ${index + 1} opens its tip after "${entry.delay}", the mock after "${mock.second.tip[index].delay}"`,
      );
  });
  return worst;
}

async function geometry(browser, engine, viewportName, viewport, origin) {
  const where = `${engine} ${viewportName}`;
  const { page, context, errors } = await open(browser, url(origin), viewport);
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  await sleep(250);
  const shell = await page.evaluate(READ);
  const worst = compareGeometry(reference.data[engine][viewportName], shell, where);
  report.geometry[where] = {
    worst,
    entries: shell.buttons.length,
    track: shell.track,
    buttons: shell.buttons,
    glyphs: shell.glyphs,
    errors,
  };
  for (const error of errors) fail(`errors ${where}`, error);
  if (SHOTS)
    await page.screenshot({ path: path.join(SHOTS, `rail-${engine}-${viewportName}.png`) });
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
// The paint of the open entry and of another one in each state: the entry is the box that is painted, so its own computed style is read.
const PAINT = (el) => {
  const cs = getComputedStyle(el);
  const bar = getComputedStyle(el, '::before');
  // A token has the value it has where the entry stands.
  const at = (fill) => {
    const sample = el.appendChild(document.createElement('i'));
    sample.style.backgroundColor = fill;
    const { backgroundColor } = getComputedStyle(sample);
    sample.remove();
    return backgroundColor;
  };
  return {
    matches: {
      hover: el.matches(':hover'),
      focus: el.matches(':focus'),
      focusVisible: el.matches(':focus-visible'),
    },
    color: cs.color,
    rules: { chosen: at('var(--ov-chosen-fill)'), hover: at('var(--ov-hover)') },
    bar: bar.content === 'none' ? null : [bar.backgroundColor, bar.width, bar.height, bar.left],
    face: {
      backgroundColor: cs.backgroundColor,
      outline: {
        style: cs.outlineStyle,
        width: cs.outlineWidth,
        color: cs.outlineColor,
        offset: cs.outlineOffset,
      },
      borderRadius: cs.borderTopLeftRadius,
    },
  };
};

const STATES = ['rest', 'hover', 'openHover', 'focus', 'openFocus', 'regionFocus'];

async function states(browser, engine, viewportName, viewport, origin) {
  const { page, context } = await open(browser, url(origin), viewport);
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  await sleep(250);
  const buttons = await page.$$('[data-shell-part="rail"] button');
  const [current, other] = [buttons[0], buttons[1]];
  const read = async () => ({
    open: await current.evaluate(
      (el, paint) => new Function(`return (${paint})`)()(el),
      PAINT.toString(),
    ),
    other: await other.evaluate(
      (el, paint) => new Function(`return (${paint})`)()(el),
      PAINT.toString(),
    ),
  });
  const mine = {};
  for (const state of STATES) {
    await page.evaluate(
      () => document.activeElement instanceof HTMLElement && document.activeElement.blur(),
    );
    await page.mouse.move(1, 1);
    if (state === 'hover' || state === 'openHover') {
      const box = await (state === 'hover' ? other : current).boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 2 });
    } else if (state === 'focus' || state === 'openFocus') {
      // A key press first, so the engines treat the focus as the keyboard's (focus-visible).
      await page.keyboard.press('Shift');
      await (state === 'focus' ? other : current).evaluate((el) => el.focus());
    } else if (state === 'regionFocus') {
      await page.evaluate(() =>
        document
          .querySelector('[data-shell-region="sidebar"] [role="treeitem"][tabindex="0"]')
          ?.focus(),
      );
    }
    await sleep(250);
    mine[state] = await read();
  }
  await page.mouse.move(1, 1);
  const ringColour = await page.evaluate(() => {
    const el = document.body.appendChild(document.createElement('i'));
    el.style.color = 'var(--ov-focus-ring)';
    const { color } = getComputedStyle(el);
    el.remove();
    return color;
  });
  report.states[`${engine} ${viewportName}`] = mine;

  const mock = reference.states[engine][viewportName];
  const ring = (state) => state === 'focus' || state === 'openFocus';
  for (const state of STATES) {
    for (const part of ['open', 'other']) {
      const got = mine[state][part];
      const wanted = part === 'open' ? mock.rest.other : mock[state][part];
      const where = `states ${engine} ${viewportName} ${part === 'open' ? 'the open entry' : 'another entry'} ${state}`;
      // The state is really the state: the engines agree with the mock on what is hovered and what has the keyboard's focus.
      for (const key of ['hover', 'focus', 'focusVisible']) {
        if (got.matches[key] !== mock[state][part].matches[key])
          fail(
            where,
            `matches :${key} ${got.matches[key]}, the mock's is ${mock[state][part].matches[key]}`,
          );
      }
      if (got.color !== wanted.color) fail(where, `colour ${got.color}, wanted ${wanted.color}`);
      const fill =
        part === 'open'
          ? got.rules.chosen
          : got.matches.hover
            ? got.rules.hover
            : wanted.face.backgroundColor;
      if (got.face.backgroundColor !== fill)
        fail(where, `fill ${got.face.backgroundColor}, wanted ${fill}`);
      if (got.face.borderRadius !== wanted.face.borderRadius)
        fail(where, `radius ${got.face.borderRadius}, the mock's is ${wanted.face.borderRadius}`);
      if (got.bar !== null) fail(where, `unexpected selection bar ${JSON.stringify(got.bar)}`);
      const drawn = ring(state) && (part === 'open' ? state === 'openFocus' : state === 'focus');
      if (!drawn) {
        if (got.face.outline.style !== 'none')
          fail(where, `outline ${got.face.outline.style}, none is drawn in this state`);
      } else {
        if (
          got.face.outline.style !== 'solid' ||
          got.face.outline.width !== '3px' ||
          got.face.outline.offset !== '-3px' ||
          got.face.outline.color !== ringColour
        ) {
          fail(
            where,
            `outline ${got.face.outline.style} ${got.face.outline.width} ${got.face.outline.color} at ${got.face.outline.offset}, wanted solid 3px ${ringColour} at -3px`,
          );
        }
      }
    }
  }
  if (mine.hover.other.face.backgroundColor === mine.rest.open.face.backgroundColor)
    fail(`states ${engine} ${viewportName}`, 'hover and selection have the same fill');
  // The open place is the same whatever has the focus: at rest, with the focus elsewhere, is what it is with the focus on it.
  if (mine.rest.open.face.backgroundColor !== mine.openFocus.open.face.backgroundColor)
    fail(`states ${engine} ${viewportName}`, 'the open entry changes its fill with the focus');
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
const production = await serveFixtures(buildFixtures('production'));
for (const engineName of engineNames) {
  const browser = await (engineName === 'chromium'
    ? ENGINES.chromium.launch({ args: ['--font-render-hinting=none'] })
    : ENGINES[engineName].launch());
  for (const viewportName of viewportNames) {
    const viewport = NATIVE_VIEWPORTS[viewportName];
    await geometry(browser, engineName, viewportName, viewport, production.origin);
    await states(browser, engineName, viewportName, viewport, production.origin);
    console.log(engineName, viewportName, 'done');
  }
  await browser.close();
}

production.server.close();
report.notes.push(
  'The mock opens a rail tip to the right of its tool; the kit tooltip host opens below its trigger (no side option on `tip`): not compared.',
);
report.notes.push(
  'Geometry and selection differ from the mock on purpose (WS2): the whole cell is the target and the paint, the glyph is 24 px, and the open entry keeps the fill of what is chosen whatever has the focus.',
);
if (process.env.REPORT) writeFileSync(process.env.REPORT, `${JSON.stringify(report, null, 2)}\n`);
console.log(
  JSON.stringify(
    {
      geometryWorst: Object.fromEntries(
        Object.entries(report.geometry).map(([key, value]) => [key, value.worst]),
      ),
      notes: report.notes,
    },
    null,
    1,
  ),
);
if (failures.length > 0) {
  console.error(
    `\n${failures.length} failures:\n${failures.map((line) => `  ${line}`).join('\n')}`,
  );
  process.exit(1);
}
console.log('\nrail probe: no failures');
