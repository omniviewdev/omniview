// Probes the kit's Icon, Button and IconButton on the real `ui-next` page, in WebKit and Chromium at 1440 x 900 and 1030 x 720.
//
//   pnpm --filter @omniviewdev/kit run build            # the page imports the BUILT kit
//   node packages/kit/probes/kit-probe.mjs              # builds ui-next into a temp dir, serves it, probes it
//
//   DIST=<dir>     probe an existing build instead of building one
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1030x720   (defaults: both of each; 1280x800, the native window's minimum, is there too: VIEWPORTS=1440x900,1280x800)
//   AXE=<path to axe.min.js>  also run axe-core over the parts (a dev dependency is the lead's call: `npm i axe-core` in a temp dir)
//   SHOTS=<dir>    write a screenshot of the parts section per engine and viewport
//   REPORT=<file>  write the full report as JSON
//
// What it checks, per engine and viewport:
//   tokens      in each of the nine themes, the colours a state paints are the roles of the token table, read from the theme itself
//   counts      DOM elements per instance, and no write to <html> or <body> while the pointer and the keyboard visit every part
//   keyboard    every Button and IconButton is reachable by Tab in document order, a reasoned-disabled one included; Enter and Space
//               activate an available button; busy shows the loader after one second and the loader holds still under reduced motion
//   a11y        the accessibility tree of each example (Playwright aria snapshot), and axe-core when AXE is given
//   strip       Tabs/WithPanel in a box that fits its tabs and in one that does not, back and forth: the strip keeps its height and what follows stays where it is
//   lane        DataView/ToolbarLane at 1440, 1280, 1024, 800 and 520 wide: the search, the choices and the end group on one line while the pane holds them (the State choice beside the search wherever both fit), and the end group at the end of the line
//   filters     ListFilterBar/Inspector: open, the toolbar is one line with a search of one width whatever is ticked, at every width from 320 to 900, and never shows "+n" alone; closed, one filter is named at 320, and a focused chip that folds away leaves the focus on Filter
//   applied     DataView/AppliedFilters: Enter on a focused Remove hands the focus to the next chip, then to the toolbar's search when none is left; Enter on Clear filters does the same; never the document, and with no toolbar to the region of the rows
//   container   NavList, Meter and Timeline on the parts page: the now line and the grid lines reach the last row, a cadence reaches the end of its lane, stacked timelines share their lane edges, the tracks of meters on one scale end at one x
//               and, for container views v2: the Timeline's caption on the line of its ticks and its windows on the line of the row (a capped window ends where its mark starts, centred on the line), LevelMeter's pips and caption, PathTree's rows
//               (tiled, indented by the step, guides the height of the row, trails at one edge, words on one baseline), Matrix's cells (centred, rows as high as a row, the names kept in view when it scrolls), SensitiveValue's button (it stays where
//               it was when the value is shown, and the value does not leave its place)
//               and SensitiveValue in the rows of a DataTable of thirty rows, scrolled to its start, middle and end, covered and shown: every row is the table's row height and stands where the table puts it, the table is as tall as its rows, and a shown value is one line
//   matrix      across narrow and wide panes: the row and group names absorb spare space, data columns stay at their intrinsic widths, and the last label scrolls fully into view
//   commands    DataTable/CommandsInReach at 1440, 1280 and 1024 wide, wider than its two cells: the identity pinned at the start and the commands at the end, the commands whole inside the region, an edge line on them, the scroll padding the pinned columns cover, both pins held at their edges once the region has scrolled, the scroll left alone when the region takes the focus, and a focused control moved clear of both
//   frame       ViewFrame: under a strip, the content of a scrolling body and of a filling one stands 14 px under the tabs' faces (the strip's 6 and the frame's 8), the filling one's toolbar has 8 px under it,
//               and both bodies, scrolled to their end, keep 12 px under their content
//               NEGATIVE_CONTROL=fill-gap (the filling body against its strip), strip-padding (a taller strip) or bottom-inset (no inset under the body) plants one fault and runs only this section;
//               exit 0 when the probe sees it in every engine of the run. ASSERTION_OFF=<regex> drops the failures that match.
//   header      PageHeader/LinkedFacts at 150 to 190 wide: the `+n` button stays in its line, and the focus on a Copy that moves into the menu goes to it, the line keeps its height with no `ResizeObserver` loop, a cut name keeps about 8 characters, and an update at one width changes nothing
//   tiles       Avatar/WithName at the text sizes 100 and 125: in a chip, a line, running words and a choice, the name is on the middle of the tile (1 px) and inside the box that holds both
//   cells       Markdown/WideTable, and Markdown/LongTable, which is drawn in parts, at 900, 480 and 320 wide: no word of up to 40 characters in a cell is broken, and a table that is wider than its pane scrolls in it
// Exit code 1 when anything fails.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';
import { ENGINES, VIEWPORTS, awaitFonts, launch, resolveColor } from './probe-lib.mjs';
import { buildUiNext, serve } from './serve.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const AXE = process.env.AXE ?? createRequire(import.meta.url).resolve('axe-core/axe.min.js');
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
// 1280 x 800 is the native window's minimum (AGENTS rule 21); it is a choice (VIEWPORTS=1440x900,1280x800), not one of the defaults, which are the viewports the references were measured at.
const ALL_VIEWPORTS = { ...VIEWPORTS, '1280x800': { width: 1280, height: 800 } };
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(VIEWPORTS).join(',')).split(',');
const SHOTS = process.env.SHOTS;
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const FRAME_FAULTS = {
  'fill-gap':
    '[data-ov-part="view-frame-body"][data-ov-fill] { padding-block-start: 4px !important; }',
  'strip-padding': '[data-ov-part="tabs"] { padding-block-end: 14px !important; }',
  'bottom-inset': '[data-ov-part="view-frame-body"] { padding-block-end: 0 !important; }',
};
if (CONTROL !== '' && !Object.hasOwn(FRAME_FAULTS, CONTROL))
  throw new Error(
    `NEGATIVE_CONTROL=${CONTROL} is not one of ${Object.keys(FRAME_FAULTS).join(', ')}`,
  );
// ONLY=busy, ONLY=commands, ONLY=glyphs, ONLY=rail, ONLY=container, ONLY=chart-paint, ONLY=matrix, ONLY=strip, ONLY=filters, ONLY=frame, ONLY=header, ONLY=tiles or ONLY=cells runs just that section.
const ONLY = CONTROL === '' ? process.env.ONLY : 'frame';
if (SHOTS) mkdirSync(SHOTS, { recursive: true });

// ---------------------------------------------------------------------------------------------------------------------------

// What differs on purpose, each with its reason. A deviation not listed here fails the probe.

// ---------------------------------------------------------------------------------------------------------------------------
// themes: the colour each state paints is the role of the token table, in every theme.
const THEME_CASES = [
  {
    example: 'Button/Secondary',
    rest: { color: '--ov-fg', border: '--ov-border-rest', bg: '--ov-hover-row', icon: null },
    hover: { bg: '--ov-hover-toolbar' },
    active: { bg: '--ov-pressed' },
  },
  {
    example: 'Button/Primary',
    rest: { color: '--ov-fg-over-accent', border: '--ov-accent', bg: '--ov-accent' },
    hover: { bg: '--ov-accent' },
    active: { bg: '--ov-accent' },
  },
  {
    example: 'Button/Ghost',
    rest: { color: '--ov-fg', border: null, bg: null },
    hover: { bg: '--ov-hover-toolbar' },
    active: { bg: '--ov-pressed' },
  },
  {
    example: 'Button/Danger',
    rest: { color: '--ov-error-fg', border: '--ov-border-rest', bg: '--ov-hover-row' },
    hover: { bg: '--ov-hover-toolbar' },
    active: { bg: '--ov-pressed' },
  },
  {
    example: 'Button/PrimaryDanger',
    rest: { color: '--ov-fg-over-accent', border: '--ov-error-control', bg: '--ov-error-control' },
    hover: { bg: '--ov-error-control' },
    active: { bg: '--ov-error-control' },
  },
  {
    example: 'Button/SecondaryDisabled',
    rest: { color: '--ov-fg-disabled', border: '--ov-border-disabled', bg: '--ov-bg-island' },
    hover: { bg: '--ov-bg-island' },
    active: { bg: '--ov-bg-island' },
  },
  {
    example: 'Button/GhostCompactDisabled',
    rest: { color: '--ov-fg-disabled', border: null, bg: null },
    hover: { bg: null },
    active: { bg: null },
  },
  {
    example: 'Button/WithIcon',
    rest: { color: '--ov-fg', border: null, bg: null, icon: '--ov-icon' },
    hover: {},
    active: {},
  },
  {
    example: 'Button/WithIconDisabled',
    rest: { color: '--ov-fg-disabled', border: null, bg: null, icon: '--ov-icon-disabled' },
    hover: {},
    active: {},
  },
  {
    example: 'Button/PrimaryWithIcon',
    rest: {
      color: '--ov-fg-over-accent',
      border: '--ov-accent',
      bg: '--ov-accent',
      icon: '--ov-fg-over-accent',
    },
    hover: {},
    active: {},
  },
  {
    example: 'IconButton/Danger',
    rest: {
      color: '--ov-error-fg',
      border: '--ov-border-rest',
      bg: '--ov-hover-row',
      icon: '--ov-error-fg',
    },
    hover: {},
    active: {},
  },
];

const failures = [];
const report = {
  glyphs: {},
  themes: {},
  counts: {},
  keyboard: {},
  a11y: {},
  matrixFrames: [],
  notes: [],
};
const OFF =
  process.env.ASSERTION_OFF === undefined ? undefined : new RegExp(process.env.ASSERTION_OFF);
const fail = (where, what) => {
  const line = `${where}: ${what}`;
  if (OFF === undefined || !OFF.test(line)) failures.push(line);
};

async function open(
  browser,
  url,
  viewport,
  options = {},
  ready = '[data-example="Button/Secondary"]',
) {
  const context = await browser.newContext({ viewport, ...options });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message.slice(0, 200)));
  page.on('response', (response) => {
    // The Go host serves /wails/*; the static server of this probe does not, and the page does not need it.
    if (
      response.status() >= 400 &&
      !response.url().endsWith('/favicon.ico') &&
      !response.url().includes('/wails/') &&
      !response.url().endsWith('/missing/plugin-icon.svg')
    )
      errors.push(`${response.status()} ${response.url()}`);
  });
  page.on('console', (message) => {
    if (message.type() === 'error' && !message.text().startsWith('Failed to load resource'))
      errors.push(message.text().slice(0, 200));
  });
  await page.goto(url, { waitUntil: 'load' });
  await page.waitForSelector(ready);
  return { page, context, errors };
}

const target = (example) =>
  example.startsWith('Icon/')
    ? `[data-example="${example}"] svg`
    : `[data-example="${example}"] button`;

// ---- the box of every glyph and where its ink sits -------------------------------------------------------------------------
// A glyph is drawn at 12, 16 and 20 px: its svg is exactly that square, and the ink it draws (the geometry of its paths and half a stroke
// beyond it) stays inside its artboard and sits at its centre. The artboard is Lucide's 24, whose keylines keep the ink in 2..22 and
// centred. The tolerance is the off-centre ink of Lucide's short, wide and lopsided glyphs (case-sensitive is at most 1.0).
// `wrap-text` (Lucide text-wrap) hangs its returning arrow below its lines: its ink is centred 1.5 below, and it alone has that room.
const INK_OFF_CENTRE = 1.0;
const INK_OFF_CENTRE_GLYPH = { 'wrap-text': 1.5 };
async function glyphGeometry(page, where) {
  const rows = await page.locator('[data-example="Icon/AllGlyphs"] svg').evaluateAll((svgs) =>
    svgs.map((svg) => {
      const rect = svg.getBoundingClientRect();
      const box = svg.viewBox.baseVal.width;
      let minX = Infinity,
        minY = Infinity,
        maxX = -Infinity,
        maxY = -Infinity;
      for (const path of svg.querySelectorAll('path')) {
        const b = path.getBBox();
        const pad =
          path.getAttribute('stroke') === null && path.getAttribute('data-ov-stroke') === null
            ? 0
            : Number(path.getAttribute('stroke-width') ?? 1) / 2;
        minX = Math.min(minX, b.x - pad);
        minY = Math.min(minY, b.y - pad);
        maxX = Math.max(maxX, b.x + b.width + pad);
        maxY = Math.max(maxY, b.y + b.height + pad);
      }

      return {
        glyph: svg.getAttribute('data-ov-glyph'),
        size: Number(svg.getAttribute('data-ov-size')),
        w: rect.width,
        h: rect.height,
        box,
        minX,
        minY,
        maxX,
        maxY,
        cx: (minX + maxX) / 2,
        cy: (minY + maxY) / 2,
      };
    }),
  );
  const bad = [];
  for (const row of rows) {
    const diffs = [];
    if (Math.abs(row.w - row.size) > 0.01 || Math.abs(row.h - row.size) > 0.01)
      diffs.push(`drawn ${row.w}x${row.h}, not ${row.size}x${row.size}`);
    if (
      row.minX < -0.01 ||
      row.minY < -0.01 ||
      row.maxX > row.box + 0.01 ||
      row.maxY > row.box + 0.01
    )
      diffs.push(
        `ink ${row.minX.toFixed(2)},${row.minY.toFixed(2)} to ${row.maxX.toFixed(2)},${row.maxY.toFixed(2)} leaves the ${row.box} artboard`,
      );
    const room = INK_OFF_CENTRE_GLYPH[row.glyph] ?? INK_OFF_CENTRE;
    if (
      Math.abs(row.cx - row.box / 2) > room + 0.01 ||
      Math.abs(row.cy - row.box / 2) > room + 0.01
    )
      diffs.push(
        `ink centred at ${row.cx.toFixed(2)},${row.cy.toFixed(2)}, more than ${room} from the centre of the ${row.box} artboard`,
      );
    for (const diff of diffs) fail(where, `glyph ${row.glyph} at ${row.size}: ${diff}`);
    if (diffs.length) bad.push(row.glyph);
  }

  const names = new Set(rows.map((row) => row.glyph));
  if (rows.length !== names.size * 3)
    fail(
      where,
      `AllGlyphs draws ${rows.length} svgs for ${names.size} glyphs, expected three sizes each`,
    );
  report.notes.push(
    `${where} glyph geometry: ${names.size} glyphs x 3 sizes, box, ink inside the artboard and centred; widest off-centre ${Math.max(...rows.map((row) => Math.max(Math.abs(row.cx - row.box / 2), Math.abs(row.cy - row.box / 2)))).toFixed(2)}`,
  );

  // In running text, the decoration belongs beside the first line's capitals, not beside the font's x-height.
  const facets = page.locator(
    '[data-example="FacetLabel/CategoryAndState"] [data-ov-part="facet-label"]',
  );
  await facets.first().waitFor({ state: 'attached' });
  const offsets = await facets.evaluateAll(async (labels) => {
    await document.fonts.ready;
    const cap = document.createElement('i');
    cap.style.cssText =
      'display:inline-block; width:0; height:1cap; font:inherit; vertical-align:baseline';
    return labels.map((label) => {
      label.prepend(cap);
      const reference = cap.getBoundingClientRect();
      const icon = label.querySelector('svg').getBoundingClientRect();
      cap.remove();
      return {
        name: label.textContent,
        offset: icon.top + icon.height / 2 - (reference.top + reference.height / 2),
      };
    });
  });
  for (const { name, offset } of offsets) {
    if (Math.abs(offset) > 0.75)
      fail(where, `facet ${name}: glyph center is ${offset.toFixed(2)} px from the capital center`);
  }
  return rows;
}

// ---- tokens ------------------------------------------------------------------------------------------------------------------
// What a control paints in a state, read from the page without the settling of `measure`: the colours are read twice a frame apart.
async function paintOf(page, selector, state) {
  const handle = await page.locator(selector).first().elementHandle();
  await handle.scrollIntoViewIfNeeded();
  if (state !== 'rest') {
    const box = await handle.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    if (state === 'active') await page.mouse.down();
  }

  await page.evaluate(
    () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
  );
  const painted = await handle.evaluate((element) => {
    const style = getComputedStyle(element);
    const glyph = element.querySelector('svg');
    return {
      color: style.color,
      bg: style.backgroundColor,
      border: style.borderTopColor,
      icon: glyph ? getComputedStyle(glyph).color : undefined,
    };
  });
  await page.mouse.move(1, 1);
  if (state === 'active') await page.mouse.up();
  await handle.dispose();
  return painted;
}

async function themes(page, where) {
  let checked = 0;
  const resolve = (name) => resolveColor(page, name);
  const flip = page.getByRole('button', { name: 'Next theme' });
  const seenThemes = [];
  for (let step = 0; step < 9; step += 1) {
    const theme = await page.evaluate(() => document.documentElement.getAttribute('data-ov-theme'));
    seenThemes.push(theme);
    for (const spec of THEME_CASES) {
      for (const state of ['rest', 'hover', 'active']) {
        const rules = state === 'rest' ? spec.rest : { bg: spec[state].bg };
        if (Object.keys(rules).length === 0 || (state !== 'rest' && spec[state].bg === undefined))
          continue;
        const got = await paintOf(page, target(spec.example), state);
        const want = {
          color: rules.color === undefined ? undefined : await resolve(rules.color),
          bg:
            rules.bg === undefined
              ? undefined
              : rules.bg === null
                ? 'rgba(0, 0, 0, 0)'
                : await resolve(rules.bg),
          border:
            rules.border === undefined
              ? undefined
              : rules.border === null
                ? 'rgba(0, 0, 0, 0)'
                : await resolve(rules.border),
          icon:
            rules.icon === undefined || rules.icon === null ? undefined : await resolve(rules.icon),
        };
        for (const key of ['color', 'bg', 'border', 'icon']) {
          if (want[key] !== undefined && want[key] !== got[key])
            fail(
              where,
              `theme ${theme} ${spec.example} ${state} ${key}: the token is ${want[key]}, painted ${got[key]}`,
            );
        }

        checked += 1;
      }
    }

    await flip.click();
    await page.mouse.move(1, 1);
  }

  if (new Set(seenThemes).size !== 9) fail(where, `themes visited: ${seenThemes.join(', ')}`);
  return checked;
}

// ---- counts and root writes -------------------------------------------------------------------------------------------------------
async function countsAndRootWrites(page, where) {
  const counts = await page.evaluate(() => {
    const out = {};
    for (const figure of document.querySelectorAll(
      '[data-example^="Button/"], [data-example^="IconButton/"], [data-example^="Icon/"]',
    )) {
      const stage = figure.querySelector('div');
      out[figure.getAttribute('data-example')] = stage ? stage.querySelectorAll('*').length : -1;
    }

    return out;
  });
  const expect = {
    'Button/Secondary': 1,
    'Button/WithIcon': 3,
    'Button/Busy': 3,
    'Button/SecondaryDisabled': 2,
    'Button/WithIconDisabled': 4,
    'IconButton/Secondary': 3,
    'IconButton/SecondaryDisabled': 4,
    'IconButton/Busy': 3,
    'Icon/Default': 2,
    'Icon/Small': 2,
  };
  for (const [example, count] of Object.entries(expect)) {
    if (counts[example] !== count)
      fail(where, `elements of ${example}: expected ${count}, found ${counts[example]}`);
  }

  report.counts[where] = counts;

  // No write to <html> or <body> while the pointer visits every control and the keyboard walks through them.
  await page.evaluate(() => {
    window.__rootWrites = [];
    const observer = new MutationObserver((records) =>
      window.__rootWrites.push(...records.map((r) => `${r.target.nodeName}:${r.attributeName}`)),
    );
    observer.observe(document.documentElement, { attributes: true });
    observer.observe(document.body, { attributes: true });
    window.__rootStyleBefore = [
      document.documentElement.getAttribute('style'),
      document.body.getAttribute('style'),
    ];
    window.__rootPropsBefore = [...document.documentElement.style];
  });
  const boxes = await page.locator('[data-example] button').evaluateAll((buttons) =>
    buttons.map((b) => {
      const r = b.getBoundingClientRect();
      return { x: r.x + r.width / 2, y: r.y + r.height / 2, w: r.width };
    }),
  );
  for (const box of boxes.slice(0, 12)) {
    await page.mouse.move(box.x, Math.min(box.y, 800));
  }

  await page.mouse.move(1, 1);
  const writes = await page.evaluate(() => ({
    writes: window.__rootWrites,
    style: [document.documentElement.getAttribute('style'), document.body.getAttribute('style')],
    before: window.__rootStyleBefore,
    props: [...document.documentElement.style].filter(
      (p) => p.startsWith('--') && !window.__rootPropsBefore.includes(p),
    ),
  }));
  if (writes.writes.length)
    fail(where, `writes to the document root while hovering: ${writes.writes.join(', ')}`);
  if (JSON.stringify(writes.style) !== JSON.stringify(writes.before))
    fail(where, 'the style attribute of <html> or <body> changed');
  if (writes.props.length) fail(where, `custom properties on <html>: ${writes.props.join(', ')}`);
}

// ---- keyboard ---------------------------------------------------------------------------------------------------------------
async function keyboard(browser, url, viewport, engineName, where) {
  // A fresh page: the sequential focus starting point of the engine is the document, not the last element a probe touched.
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  await page.goto(url, { waitUntil: 'load' });
  await page.waitForSelector('[data-example="Button/Secondary"]');
  // Safari and Playwright's WebKit on macOS leave buttons out of the Tab order unless the system asks for it; Alt+Tab reaches them.
  const key = engineName === 'webkit' ? 'Alt+Tab' : 'Tab';
  // The walk covers the parts with this probe's keyboard contract: every button is one Tab stop, in document order (the frame's buttons, Button,
  // IconButton, and the TooltipHost examples). The other parts have their own keyboard model (a DataTable's header buttons and grid, a RovingGroup's
  // one stop, a virtual list that grows as Tab scrolls it, ...), tested with the part: their examples are made `inert` here, so Tab skips them.
  const COUNTED = '^(Button|IconButton|TooltipHost)/';
  const { names, stops } = await page.evaluate((counted) => {
    // A toolbar is one Tab stop and the arrows reach the rest of it.
    const isCounted = (b) => {
      if (b.tabIndex < 0 && b.closest('[role="toolbar"]') !== null) return false;
      const example = b.closest('[data-example]');
      return !example || new RegExp(counted).test(example.getAttribute('data-example') ?? '');
    };
    for (const example of document.querySelectorAll('[data-example]')) {
      if (!new RegExp(counted).test(example.getAttribute('data-example') ?? ''))
        example.setAttribute('inert', '');
    }

    return {
      names: [...document.querySelectorAll('button')]
        .filter(isCounted)
        .map(
          (b) => b.getAttribute('aria-label') ?? b.textContent?.replace(/\s+/g, ' ').trim() ?? '',
        ),
      stops: document.querySelectorAll('button, a[href], input, select, textarea, [tabindex]')
        .length,
    };
  }, COUNTED);
  await page.mouse.move(1, 1);
  // Walk to the first button (the walk starts wherever the last step left the focus); every following Tab must land on the next button in document order.
  await page.keyboard.press(key);
  const seen = [];
  for (let i = 0; i < 2 * stops + 4 && seen.length < names.length; i += 1) {
    const info = await page.evaluate((counted) => {
      // A toolbar is one Tab stop and the arrows reach the rest of it.
      const isCounted = (b) => {
        if (b.tabIndex < 0 && b.closest('[role="toolbar"]') !== null) return false;
        const example = b.closest('[data-example]');
        return !example || new RegExp(counted).test(example.getAttribute('data-example') ?? '');
      };
      const a = document.activeElement;
      if (!a || a.tagName !== 'BUTTON' || !isCounted(a)) return null;
      const all = [...document.querySelectorAll('button')].filter(isCounted);
      return {
        index: all.indexOf(a),
        name: a.getAttribute('aria-label') ?? a.textContent?.replace(/\s+/g, ' ').trim(),
        disabled: a.getAttribute('aria-disabled') === 'true',
        native: a.disabled,
        focusVisible: a.matches(':focus-visible'),
      };
    }, COUNTED);
    if (info && (seen.length > 0 || info.index === 0)) seen.push(info);
    if (seen.length < names.length) await page.keyboard.press(key);
  }

  const indexes = seen.map((s) => s.index);
  const inOrder = indexes.every((value, i) => value === i);
  if (!inOrder || seen.length !== names.length)
    fail(
      where,
      `Tab order: reached ${seen.length} of ${names.length} buttons, in order: ${inOrder} (first out of order at ${indexes.findIndex((value, i) => value !== i)}: ${indexes
        .slice(Math.max(0, indexes.findIndex((value, i) => value !== i) - 2))
        .slice(0, 8)
        .join(',')})`,
    );
  const unavailable = seen.filter((s) => s.disabled);
  if (unavailable.length === 0) fail(where, 'no reasoned-disabled button was reached by Tab');
  if (seen.some((s) => s.native)) fail(where, 'a button is natively disabled');
  if (seen.some((s) => !s.focusVisible))
    fail(where, 'a focused button did not match :focus-visible');
  report.keyboard[where] = {
    buttons: names.length,
    reached: seen.length,
    reasonedDisabledReached: unavailable.length,
    key,
  };

  // Enter and Space activate an available button: the frame's own Next theme button flips the theme.
  const theme = () => page.evaluate(() => document.documentElement.getAttribute('data-ov-theme'));
  const before = await theme();
  await page.getByRole('button', { name: 'Next theme' }).focus();
  await page.keyboard.press('Enter');
  const afterEnter = await theme();
  await page.keyboard.press('Space');
  const afterSpace = await theme();
  if (afterEnter === before || afterSpace === afterEnter)
    fail(
      where,
      `Enter or Space did not activate Next theme (${before} -> ${afterEnter} -> ${afterSpace})`,
    );
  report.keyboard[where].activation = `${before} -> ${afterEnter} -> ${afterSpace}`;
  await context.close();
}

// ---- busy -------------------------------------------------------------------------------------------------------------------
// The rule (packages/kit/src/shared/useCommand.ts: LOADER_DELAY_MS = 1000; design 13 M2, 05 local loading): a busy command says so at once and its icon
// becomes the loader after one second. The delay is a JS timer, `setTimeout(…, LOADER_DELAY_MS)` started in the effect that runs after the commit
// of `busy` (no CSS animation or transition delay is involved).
//
// Measured in the page, on one clock (`performance.now()`), at the moment each thing happens:
//   timer set    the call of `setTimeout` made while the busy button shows its icon (a wrapper installed before the page's scripts records it)
//   loader       the MutationObserver record that turns the glyph into the loader (the commit of the timer's own `setState`: it can only be seen late)
//   icon         the first MutationObserver record with the icon (seen late as well)
// The old assertion took `loader - icon`. React runs the effect (the timer starts) inside the task that commits the icon, and the observer's record is
// delivered when that task ends: `icon` is therefore later than the timer's start by the rest of the task (15 to 27 ms on a quiet machine, more than 100 ms on
// a loaded one: the 897 and 898 ms of runs 44667706048 and others, against a lower bound of 900), so `loader - icon = delay - lateness`. `loader - timer set` carries no such error.
const LOADER_DELAY_MS = 1000;
// performance.now() is whole milliseconds in WebKit: a difference of two readings is off by one at most.
const CLOCK_MS = 1;
// What the page may add to the delay (a timer fires late on a loaded runner, the commit of the loader follows) and how long after the icon the timer may start.
const LOADER_LATE_MS = 300;

/** What is wrong with a busy button's icon-to-loader timing, or undefined. `timeline` records glyph changes, `timers` the `setTimeout` calls made while the icon showed. */
function judgeLoader({ timeline, timers }) {
  const first = timeline[0];
  const swapped = timeline.find((entry) => entry.glyph === 'loader');
  if (first?.glyph !== 'refresh' || swapped === undefined)
    return `busy timeline ${JSON.stringify(timeline)}: expected refresh, then loader`;
  // The timer that ended in the loader: the longest one that fired before the loader was committed (the latest, among equals).
  const started = timers
    .filter((timer) => timer.fired !== undefined && timer.fired <= swapped.at)
    .sort((a, b) => b.delay - a.delay || b.fired - a.fired)[0];
  if (started === undefined)
    return `no timer set while the icon showed had fired when the loader came (timers ${JSON.stringify(timers)})`;
  const waited = swapped.at - started.set;
  // Not early, and by a timer of the second: how late a loaded runner fires it says nothing of the button.
  if (started.delay !== LOADER_DELAY_MS || waited < LOADER_DELAY_MS - CLOCK_MS) {
    return `the loader came ${waited.toFixed(1)} ms after its timer was set (timer of ${started.delay} ms set at ${started.set.toFixed(1)}, fired at ${started.fired.toFixed(1)}, loader at ${swapped.at.toFixed(1)}), expected a timer of ${LOADER_DELAY_MS} ms and no earlier`;
  }
  if (started.set - first.at > LOADER_LATE_MS)
    return `the timer was set ${(started.set - first.at).toFixed(1)} ms after the icon appeared: the second does not start with the icon`;
  return undefined;
}

// The gallery mounts after the load event. Wait for the actual transition in both motion modes, not a
// sample at an arbitrary offset from navigation. This timeout bounds a missing fixture; judgeLoader's
// timer-to-commit window above is the independent timing assertion, even on a slow first mount.
const busyIcon = '[data-example="Button/Busy"] svg';
async function waitForLoader(page, url) {
  await page.goto(url, { waitUntil: 'load' });
  try {
    await page
      .locator(`${busyIcon}[data-ov-glyph="loader"]`)
      .waitFor({ state: 'attached', timeout: 5000 });
  } catch (error) {
    if (error.name !== 'TimeoutError') throw error;
    // Keep the partial trace below so a missing transition reports the actual glyph and timers.
  }
}

async function busy(browser, url, viewport, where) {
  // The Button part alone: what is timed here is one button's own timer, and the whole parts page (every example at once) holds an engine's main thread for seconds while it is laid out (WebKit on Linux: 7 to 8 s
  // on two cores), so that the timer fired that late.
  const buttons = `${url}&part=Button`;
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  await page.addInitScript(() => {
    window.__busy = { timeline: [], timers: [] };
    const start = performance.now();
    const icon = () => document.querySelector('[data-example="Button/Busy"] svg');
    const note = () => {
      const glyph = icon()?.getAttribute('data-ov-glyph');
      if (glyph === undefined) return;
      if (window.__busy.timeline.at(-1)?.glyph !== glyph) {
        window.__busy.timeline.push({
          glyph,
          at: performance.now() - start,
          busy: icon().closest('button').getAttribute('aria-busy'),
        });
      }
    };
    new MutationObserver(note).observe(document, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ['data-ov-glyph'],
    });
    const nativeSetTimeout = window.setTimeout;
    window.setTimeout = function setTimeoutNoted(handler, delay, ...args) {
      if (typeof handler !== 'function' || icon()?.getAttribute('data-ov-glyph') !== 'refresh')
        return nativeSetTimeout.call(this, handler, delay, ...args);
      const timer = { delay, set: performance.now() - start, fired: undefined };
      window.__busy.timers.push(timer);
      return nativeSetTimeout.call(
        this,
        function noted(...rest) {
          timer.fired = performance.now() - start;
          return handler.apply(this, rest);
        },
        delay,
        ...args,
      );
    };
  });
  await waitForLoader(page, buttons);
  const { timeline, timers } = await page.evaluate(() => window.__busy);
  const wrong = judgeLoader({ timeline, timers });
  if (wrong !== undefined) fail(where, `${wrong}; timers ${JSON.stringify(timers)}`);
  if (timeline[0]?.busy !== 'true') fail(where, 'aria-busy was not set with the initial icon');
  // Sample the actual animation at two angles. The svg box turns (an engine composites that; a shape inside the svg
  // it cannot), so its client rectangle grows with the angle. What must hold still is the 16 px slot: the centre the
  // box turns about. A static keyframe must not pass by name alone.
  const { spinning, turns, fixed } = await page.locator(busyIcon).evaluate((svg) => {
    const spinning = getComputedStyle(svg).animationName;
    const animation = svg
      .getAnimations()
      .find((item) => item.effect.getTiming().iterations === Infinity);
    if (!animation || animation.playState !== 'running') return { spinning, turns: false };
    animation.pause();
    animation.currentTime = 0;
    const before = svg.getBoundingClientRect();
    const first = getComputedStyle(svg).transform;
    animation.currentTime = animation.effect.getTiming().duration / 8;
    const after = svg.getBoundingClientRect();
    const moved = Math.max(
      Math.abs(before.x + before.width / 2 - after.x - after.width / 2),
      Math.abs(before.y + before.height / 2 - after.y - after.height / 2),
    );
    return {
      spinning,
      turns: first !== getComputedStyle(svg).transform,
      fixed: before.width === 16 && before.height === 16 && moved < 0.05,
    };
  });
  if (timeline.at(-1)?.glyph === 'loader') {
    if (!turns || spinning === 'none') fail(where, 'the loader does not turn');
    if (fixed === false) fail(where, 'the loader moves or resizes its 16 px slot');
  }
  const ariaBusy = await page.evaluate(() =>
    document.querySelector('[data-example="Button/Busy"] button').getAttribute('aria-busy'),
  );
  if (ariaBusy !== 'true') fail(where, 'aria-busy is not true');
  await context.close();

  const still = await browser.newContext({ viewport, reducedMotion: 'reduce' });
  const quiet = await still.newPage();
  await waitForLoader(quiet, buttons);
  const reduced = await quiet
    .locator(busyIcon)
    .evaluate((svg) => ({
      glyph: svg.getAttribute('data-ov-glyph'),
      animation: getComputedStyle(svg).animationName,
    }));
  if (reduced.glyph !== 'loader' || reduced.animation !== 'none')
    fail(where, `reduced motion: ${JSON.stringify(reduced)}, expected a still loader`);
  // This parts page has no settings service. Exercise the kit's document contract on its real loader; the settings seam drives the same attribute from the control in a running host.
  const motionName = (preference) =>
    quiet.locator(busyIcon).evaluate((glyph, value) => {
      if (value !== undefined) document.documentElement.setAttribute('data-ov-motion', value);
      return getComputedStyle(glyph).animationName;
    }, preference);
  const normalOverride = await motionName('normal');
  const systemReduced = await motionName('system');
  await quiet.emulateMedia({ reducedMotion: 'no-preference' });
  const systemNormal = await motionName();
  const reducedOverride = await motionName('reduced');
  const modes = { normalOverride, systemReduced, systemNormal, reducedOverride };
  if (
    normalOverride === 'none' ||
    systemReduced !== 'none' ||
    systemNormal === 'none' ||
    reducedOverride !== 'none'
  )
    fail(where, `loader motion overrides: ${JSON.stringify(modes)}`);
  await still.close();
  (report.keyboard[where] ??= {}).busy = {
    timeline,
    timers,
    spinning,
    turns,
    fixed,
    reducedMotion: reduced,
    modes,
  };
}

// ---- a11y -------------------------------------------------------------------------------------------------------------------
async function a11y(page, engineName, where) {
  const snapshots = {};
  for (const example of await page
    .locator('[data-example^="Button/"], [data-example^="IconButton/"]')
    .evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-example')))) {
    snapshots[example] = (await page.locator(`[data-example="${example}"] > div`).ariaSnapshot())
      .replace(/\n\s*/g, ' ')
      .trim();
  }

  const nameless = Object.entries(snapshots)
    .filter(([, snapshot]) => !/button "[^"]+"/.test(snapshot))
    .map(([example]) => example);
  if (nameless.length)
    fail(where, `buttons without a name in the accessibility tree: ${nameless.join(', ')}`);
  const unavailable = Object.entries(snapshots)
    .filter(([example]) => /Disabled|DisabledWithVisibleReason/.test(example))
    .filter(([, snapshot]) => !/\[disabled\]/.test(snapshot))
    .map(([example]) => example);
  if (unavailable.length)
    fail(where, `reasoned-disabled examples not exposed as disabled: ${unavailable.join(', ')}`);
  report.a11y[where] = { snapshots };

  // Chromium only: the engine's own accessibility tree (name, description, role and states), which Playwright's aria snapshot does not
  // show for a description. What the DOM says (aria-label or text, the hidden reason, aria-disabled, aria-busy) must be what the engine computes.
  if (engineName === 'chromium') {
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('DOM.enable');
    await cdp.send('Accessibility.enable');
    const { root } = await cdp.send('DOM.getDocument');
    const tree = {};
    for (const example of Object.keys(snapshots)) {
      const { nodeId } = await cdp.send('DOM.querySelector', {
        nodeId: root.nodeId,
        selector: `[data-example="${example}"] button`,
      });
      const { nodes } = await cdp.send('Accessibility.getPartialAXTree', {
        nodeId,
        fetchRelatives: false,
      });
      const node = nodes[0];
      const states = Object.fromEntries(
        (node.properties ?? []).map((property) => [property.name, property.value.value]),
      );
      const dom = await page.locator(`[data-example="${example}"] button`).evaluate((button) => ({
        name:
          button.getAttribute('aria-label') ??
          [...button.childNodes]
            .filter((n) => n.nodeType === 3)
            .map((n) => n.textContent)
            .join('')
            .trim(),
        reason: button.querySelector('[hidden]')?.textContent ?? '',
        unavailable: button.getAttribute('aria-disabled') === 'true',
        busy: button.getAttribute('aria-busy') === 'true',
      }));
      tree[example] = {
        role: node.role?.value,
        name: node.name?.value,
        description: node.description?.value ?? '',
        disabled: states.disabled === true,
        focusable: states.focusable === true,
        busy: states.busy === true,
      };
      const row = tree[example];
      if (row.role !== 'button') fail(where, `${example}: role ${row.role}`);
      if (row.name !== dom.name)
        fail(
          where,
          `${example}: name ${JSON.stringify(row.name)}, expected ${JSON.stringify(dom.name)}`,
        );
      if (row.description !== dom.reason)
        fail(
          where,
          `${example}: description ${JSON.stringify(row.description)}, expected ${JSON.stringify(dom.reason)}`,
        );
      if (row.disabled !== dom.unavailable)
        fail(where, `${example}: disabled ${row.disabled}, expected ${dom.unavailable}`);
      if (!row.focusable) fail(where, `${example}: not focusable in the accessibility tree`);
      // Chromium's tree does not surface aria-busy on a button (busy stays false); the attribute is in the DOM, which is what is checked above.
      row.busyInDom = dom.busy;
    }

    report.a11y[where].tree = tree;
    await cdp.detach();
  }

  if (process.env.NO_AXE === undefined) {
    await page.addScriptTag({ path: AXE });
    const result = await page.evaluate(async () => {
      const axeResult = await axe.run(
        { include: [['[data-example]']] },
        { resultTypes: ['violations'] },
      );
      return axeResult.violations.map((v) => ({
        id: v.id,
        impact: v.impact,
        nodes: v.nodes.length,
        help: v.help,
        where: v.nodes
          .slice(0, 3)
          .map((n) => ({ target: n.target.join(' '), data: n.any[0]?.data ?? null })),
      }));
    });
    report.a11y[where].axe = result;
    for (const violation of result.filter((v) => v.impact === 'serious' || v.impact === 'critical'))
      fail(
        where,
        `axe ${violation.impact}: ${violation.id} on ${violation.nodes} node(s): ${violation.help} ${JSON.stringify(violation.where)}`,
      );
  }
}

// ---- the frame of a large view: one gap between its strip and whatever a tab draws -------------------------------------------------------------
async function frame(browser, url, where) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  await page.goto(`${url}&part=ViewFrame`, { waitUntil: 'load' });
  await page.waitForSelector('[data-example="ViewFrame/FillUnderTabs"] tbody tr');
  if (CONTROL !== '') await page.addStyleTag({ content: FRAME_FAULTS[CONTROL] });
  await awaitFonts(page);
  const gaps = await page.evaluate(() => {
    const at = (example, selector) =>
      document.querySelector(`[data-example="ViewFrame/${example}"] ${selector}`);
    const box = (example, selector) => at(example, selector).getBoundingClientRect();
    const under = (example, selector) =>
      box(example, selector).top - box(example, '[data-ov-part="tab"]').bottom;
    const end = (example, selector) => {
      const body = at(example, '[data-ov-part="view-frame-body"]');
      body.scrollTop = body.scrollHeight;
      return body.getBoundingClientRect().bottom - box(example, selector).bottom;
    };
    const toolbar = '[data-ov-block="toolbar"]';
    return {
      'scrolling body under the tab faces': [under('WithTabs', '[role="tabpanel"]'), 14],
      'filling body under the tab faces': [under('FillUnderTabs', toolbar), 14],
      'under the toolbar': [
        box('FillUnderTabs', '[data-ov-part="body"]').top - box('FillUnderTabs', toolbar).bottom,
        8,
      ],
      'under a scrolling body': [end('WithTabs', '[role="tabpanel"]'), 12],
      'under a filling body': [end('FillUnderTabs', '[data-ov-part="footer"]'), 12],
    };
  });
  for (const [what, [gap, wanted]] of Object.entries(gaps))
    if (Math.abs(gap - wanted) > 0.5) fail(where, `frame: ${what} is ${gap} px, not ${wanted}`);
  report.notes.push(
    `${where} frame: ${Object.entries(gaps)
      .map(([what, [gap]]) => `${what} ${gap}`)
      .join(', ')}`,
  );
  if (SHOTS) {
    for (const example of ['WithTabs', 'FillUnderTabs'])
      await page
        .locator(`[data-example="ViewFrame/${example}"]`)
        .screenshot({ path: path.join(SHOTS, `${where}-${example}.png`) });
  }
  await context.close();
}

// ---- the identity line of a page header where it is too narrow for its plain facts and the `+n` button -------------------------------------------
async function headerFacts(browser, url, where) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  // A `ResizeObserver` whose answer resizes what it watches says so as an error event of the window, not as a thrown one.
  await page.addInitScript(() => {
    window.loops = [];
    window.addEventListener('error', (event) => window.loops.push(event.message));
  });
  await page.goto(`${url}&part=PageHeader`, { waitUntil: 'load' });
  const example = '[data-example="PageHeader/LinkedFacts"]';
  await page.waitForSelector(`${example} [data-ov-fact-more]`);
  await awaitFonts(page);
  // The header measures on its own resize: two frames pass before it is read.
  const narrow = (width) =>
    page.evaluate(
      async ([selector, to]) => {
        const header = document.querySelector(`${selector} header`);
        header.parentElement.style.cssText = `width: ${to}px; max-width: none; flex: none`;
        for (let frame = 0; frame < 3; frame += 1)
          await new Promise((done) => requestAnimationFrame(done));
        const more = header.querySelector('[data-ov-fact-more]');
        if (more === null || more.getBoundingClientRect().width === 0) return null;
        return (
          more.getBoundingClientRect().right - more.parentElement.getBoundingClientRect().right
        );
      },
      [example, width],
    );
  for (const width of [150, 170, 190]) {
    const past = await narrow(width);
    if (past === null) fail(where, `header: at ${width} px no +n button is drawn`);
    else if (past > 0.5)
      fail(where, `header: at ${width} px the +n button ends ${past} px past its line`);
  }
  const height = () =>
    page.evaluate(
      (selector) =>
        document.querySelector(`${selector} [data-ov-fact]`).parentElement.getBoundingClientRect()
          .height,
      example,
    );
  // What stands beside a name gives way first: a plain fact cut while the line is not tight still shows about 8 characters of its words, or all of them.
  for (const width of [300, 420, 620]) {
    await narrow(width);
    const short = await page.evaluate((selector) => {
      const facts = document.querySelectorAll(
        `${selector} [data-ov-linked]:not([data-ov-tight]) > [data-ov-fact]:not([data-ov-link])`,
      );
      return [...facts].flatMap((fact) => {
        const words = fact.querySelector('[data-ov-clip]');
        // 8 characters of the line's face, a figure being 0.6 of its size.
        const least = Math.min(
          words.scrollWidth,
          8 * 0.6 * parseFloat(getComputedStyle(words).fontSize),
        );
        return words.clientWidth < least - 1
          ? [`${words.textContent} shows ${words.clientWidth} of ${words.scrollWidth} px`]
          : [];
      });
    }, example);
    if (short.length > 0) fail(where, `header: at ${width} px ${short.join(', ')}`);
  }
  // An update measures again, and at one width it must answer the same: a mark left from the last reading must not change what is read. A face that loads is such an update.
  const moved = await page.evaluate(async (selector) => {
    const header = document.querySelector(`${selector} header`);
    const frame = () => new Promise((done) => requestAnimationFrame(done));
    const drawn = () =>
      [...header.querySelectorAll('[data-ov-fact]:not([data-ov-folded]), [data-ov-fact-more]')]
        .map((part) => Math.round(part.getBoundingClientRect().width))
        .join();
    const widths = [];
    for (let width = 280; width <= 900; width += 1) {
      header.parentElement.style.cssText = `width: ${width}px; max-width: none; flex: none`;
      await frame();
      await frame();
      const first = drawn();
      for (let update = 0; update < 2; update += 1) {
        document.fonts.dispatchEvent(new Event('loadingdone'));
        await frame();
        if (drawn() !== first) {
          widths.push(width);
          break;
        }
      }
    }
    return widths;
  }, example);
  if (moved.length > 0)
    fail(
      where,
      `header: an update changes the line at ${moved.length} widths, ${moved[0]} px first`,
    );
  await narrow(800);
  const wide = await height();
  await page.locator(`${example} [data-ov-fact] > button`).first().focus();
  await narrow(230);
  const tight = await height();
  if (tight !== wide)
    fail(where, `header: the line of facts is ${tight} px high where it is tight, ${wide} px wide`);
  const loops = await page.evaluate(() => window.loops);
  if (loops.length > 0) fail(where, `header: ${loops.join('; ')}`);
  const focused = await page.evaluate(() =>
    document.activeElement.hasAttribute('data-ov-fact-more'),
  );
  if (!focused) fail(where, 'header: the focus on a Copy that moved into the +n menu is not on +n');
  await context.close();
}

// ---- the tile of a connection beside its name, in each kind of line ----------------------------------------------------------------------------------
async function tileLines(browser, url, where) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  await page.goto(`${url}&part=Avatar`, { waitUntil: 'load' });
  await page.waitForSelector('[data-tile-line]');
  await awaitFonts(page);
  for (const size of ['100', '125']) {
    const lines = await page.evaluate((text) => {
      document.documentElement.dataset.ovTextSize = text;
      return [...document.querySelectorAll('[data-tile-line]')].map((line) => {
        const tile = line.querySelector('[data-ov-part="avatar"]');
        const words = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
        let node = words.nextNode();
        while (node !== null && !node.textContent.includes('orders')) node = words.nextNode();
        let box = tile.parentElement;
        while (!box.contains(node)) box = box.parentElement;
        const range = document.createRange();
        range.selectNodeContents(node);
        const [name] = range.getClientRects();
        const [a, b] = [tile, box].map((element) => element.getBoundingClientRect());
        return {
          line: line.dataset.tileLine,
          off: (name.top + name.bottom) / 2 - (a.top + a.bottom) / 2,
          past: Math.max(b.top - name.top, name.bottom - b.bottom),
          // A chip has an edge, which the tile neither covers nor is cut by.
          over: Math.max(b.top + box.clientTop - a.top, a.bottom - (b.bottom - box.clientTop)),
        };
      });
    }, size);
    if (lines.length !== 5) fail(where, `tiles: ${lines.length} lines on the parts page, not 5`);
    for (const { line, off, past, over } of lines) {
      if (line.endsWith('chip') && over > 0.01)
        fail(where, `tiles: ${line} at ${size}: the tile is ${over.toFixed(2)} px over the edge`);
      if (Math.abs(off) > 1)
        fail(where, `tiles: ${line} at ${size}: the name is ${off.toFixed(2)} px off the tile`);
      // The box of the letters is a little higher than their line in Chromium: a pixel is no letter.
      if (past > 1) fail(where, `tiles: ${line} at ${size}: the name is ${past.toFixed(2)} px out`);
    }
  }

  await context.close();
}

// ---- the words of a Markdown table in a narrow pane ---------------------------------------------------------------------------------------------------
async function tableWords(browser, url, where) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  await page.goto(`${url}&part=Markdown`, { waitUntil: 'load' });
  await page.waitForSelector('[data-example="Markdown/LongTable"] col', { state: 'attached' });
  await awaitFonts(page);
  for (const [name, width] of ['WideTable', 'LongTable'].flatMap((example) =>
    [900, 480, 320].map((inline) => [example, inline]),
  )) {
    const at = `cells: ${name} at ${width} px`;
    const { words, broken, out } = await page.evaluate(
      ([selector, inline]) => {
        const box = document.querySelector(selector);
        box.style.inlineSize = `${inline}px`;
        const found = [];
        for (const cell of box.querySelectorAll('th, td')) {
          const texts = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT);
          for (let node = texts.nextNode(); node !== null; node = texts.nextNode()) {
            for (const { 0: word, index } of node.data.matchAll(/\S+/g)) {
              const range = document.createRange();
              range.setStart(node, index);
              range.setEnd(node, index + word.length);
              const tops = new Set([...range.getClientRects()].map(({ top }) => Math.round(top)));
              // A longer one breaks, so that it does not take the room of what is said of it.
              if (word.length <= 40) found.push([word, tops.size]);
            }
          }
        }
        return {
          words: found.length,
          broken: found.filter(([, lines]) => lines > 1).map(([word]) => word),
          out: box.scrollWidth - box.clientWidth,
        };
      },
      [`[data-example="Markdown/${name}"]`, width],
    );
    if (words < 25) fail(where, `${at}: ${words} words, not all of them`);
    if (broken.length > 0) fail(where, `${at} broken: ${broken.slice(0, 5).join(', ')}`);
    if (out > 0) fail(where, `${at} is ${out} px over its pane`);
  }
  await context.close();
}

// ---- the lane of a collection: controls flow on one line and wrap only when the pane is too narrow --------------------------------------------
// A toolbar with an end group takes the whole line (DataView.module.css). The widths are the window's (1440 and 1280, decision A15), the 1024 below them, 800, and one where the lane does
// not fit on a line: there the choices and the end group wrap, as far as the pane needs it.
const LANE = [
  { width: 1440, wraps: false },
  { width: 1280, wraps: false },
  { width: 1024, wraps: false },
  { width: 800, wraps: false },
  { width: 520, wraps: true },
];

async function lane(browser, url, where) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  await page.goto(`${url}&part=DataView`, { waitUntil: 'load' });
  await page.waitForSelector('[data-example="DataView/ToolbarLane"]');
  for (const { width, wraps } of LANE) {
    await page.setViewportSize({ width, height: 900 });
    await awaitFonts(page);
    const at = await page.evaluate(() => {
      const figure = document.querySelector('[data-example="DataView/ToolbarLane"]');
      const rect = (element) => ({
        top: element.getBoundingClientRect().top,
        right: element.getBoundingClientRect().right,
        width: element.getBoundingClientRect().width,
      });
      const choice = [...figure.querySelectorAll('button')].find((button) =>
        button.textContent?.includes('All groups'),
      );
      return {
        header: rect(figure.querySelector('[data-ov-part="header"]')),
        search: rect(figure.querySelector('input[type="search"]')),
        state: rect(figure.querySelector('[data-ov-part="select"] select')),
        choice: rect(choice),
        end: rect(figure.querySelector('[data-ov-end]')),
      };
    });
    const line = (a, b) => Math.abs(a.top - b.top) < 1;
    const named = `${where} lane at ${width}`;
    if (!line(at.search, at.state) && at.search.width + 8 + at.state.width <= at.header.width)
      fail(
        named,
        `the State choice (${at.state.top}) is not on the line of the search (${at.search.top}), though both fit in ${at.header.width} px`,
      );
    if (!wraps && !line(at.search, at.choice))
      fail(
        named,
        `the search (${at.search.top}) and the choice (${at.choice.top}) are not on one line`,
      );
    if (wraps === line(at.search, at.end))
      fail(
        named,
        wraps
          ? 'the end group did not wrap, though the pane is too narrow for the lane'
          : `the end group (${at.end.top}) is not on the line of the search (${at.search.top})`,
      );
    if (!wraps && Math.abs(at.end.right - at.header.right) > 1)
      fail(
        named,
        `the end group stops ${at.header.right - at.end.right} px short of the end of the line`,
      );
  }

  report.notes.push(`${where} lane: ${LANE.map((entry) => entry.width).join(', ')} wide`);
  await context.close();
}

// ---- a tab strip that scrolls sideways is no taller than one whose tabs fit: nothing below it moves as the box narrows and widens ------------------
async function strip(browser, url, where) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  await page.goto(`${url}&part=Tabs`, { waitUntil: 'load' });
  await page.waitForSelector('[data-example="Tabs/WithPanel"]');
  await awaitFonts(page);
  const seen = [];
  for (const width of [900, 200, 900, 200]) {
    const at = await page.evaluate(async (boxWidth) => {
      const figure = document.querySelector('[data-example="Tabs/WithPanel"]');
      const list = figure.querySelector('[role="tablist"]');
      const panel = figure.querySelector('[role="tabpanel"]');
      // The gallery lays an example out as it likes: here the panel follows the strip, in a box of the width asked for.
      list.parentElement.style.display = 'block';
      list.parentElement.style.width = `${boxWidth}px`;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      return {
        overflows: list.scrollWidth > list.clientWidth,
        height: list.getBoundingClientRect().height,
        below: panel.getBoundingClientRect().top - list.getBoundingClientRect().top,
      };
    }, width);
    seen.push({ width, ...at });
  }
  const [fits] = seen;
  const named = `${where} tab strip`;
  if (fits.overflows) fail(named, 'the wide box does not hold the tabs, so the check says nothing');
  for (const { width, overflows, height, below } of seen) {
    if (width < 900 && !overflows)
      fail(named, 'the narrow box holds the tabs, so the check says nothing');
    if (height !== fits.height || below !== fits.below)
      fail(
        named,
        `at ${width} wide the strip is ${height} px high and what follows starts ${below} px under it, ${fits.height} and ${fits.below} where the tabs fit`,
      );
  }
  report.notes.push(`${where} tab strip: ${seen.map((entry) => entry.height).join(', ')} px high`);

  // With no bar: the side with more fades, a plain wheel moves the strip, and pressing the face at the edge walks to the last one.
  const list = page.locator('[data-example="Tabs/WithPanel"] [role="tablist"]');
  const read = () =>
    list.evaluate((element) => {
      const box = element.getBoundingClientRect();
      const faces = [...element.querySelectorAll('[role="tab"]')].map((face) => ({
        left: face.getBoundingClientRect().left - box.left,
        right: face.getBoundingClientRect().right - box.left,
      }));
      return {
        at: element.scrollLeft,
        width: element.clientWidth,
        faces,
        more: element.getAttribute('data-ov-more'),
        mask: getComputedStyle(element).maskImage,
      };
    });
  await list.evaluate((element) => {
    element.parentElement.style.width = '900px';
  });
  await page
    .waitForFunction(
      () =>
        !document
          .querySelector('[data-example="Tabs/WithPanel"] [role="tablist"]')
          .hasAttribute('data-ov-more'),
      undefined,
      { timeout: 2000 },
    )
    .catch(() => fail(named, 'a strip that holds its tabs says it has more'));
  await list.evaluate((element) => {
    element.parentElement.style.width = '200px';
  });
  // The browser tells the strip of its new width, and of a wheel, when it gets to it: each step waits for the strip, and the check after it says what did not come.
  const strip = await list.elementHandle();
  const reached = (there, at) =>
    page.waitForFunction(there, [strip, at], { timeout: 2000 }).catch(() => {});
  await reached(([element]) => element.getAttribute('data-ov-more') === 'end');
  let now = await read();
  if (now.more !== 'end' || now.mask === 'none')
    fail(named, `a strip with more after it says ${now.more}, mask ${now.mask}`);
  for (let presses = 0; presses < 12 && now.faces.at(-1).right > now.width + 1; presses += 1) {
    const cut = now.faces.find((face) => face.right > now.width + 1);
    await list.click({
      position: { x: Math.max(1, Math.min(cut.left + 4, now.width - 2)), y: 20 },
    });
    await reached(([element, at]) => element.scrollLeft > at, now.at);
    const then = await read();
    if (then.at <= now.at) {
      fail(
        named,
        `pressing the face at the edge stopped at ${now.at} px, with faces still out of sight`,
      );
      break;
    }
    now = then;
  }
  if (now.faces.at(-1).right > now.width + 1)
    fail(named, 'pressing the faces at the edge did not reach the last one');
  // The mark follows the scroll a frame later.
  await reached(([element]) => element.getAttribute('data-ov-more') === 'start');
  now = await read();
  if (now.more !== 'start') fail(named, `at the end the strip says ${now.more}, not start`);
  await list.hover({ position: { x: 100, y: 20 } });
  await page.mouse.wheel(0, -2000);
  await reached(([element]) => element.scrollLeft === 0);
  if ((await read()).at !== 0)
    fail(named, 'a plain wheel did not move the strip back to its start');
  await context.close();

  // A strip that opens on a face out of sight shows it.
  const opened = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  // The box is narrow before the strip is first drawn: the style stands before the page's scripts run.
  await opened.addInitScript(() => {
    const narrow = () => {
      const style = document.createElement('style');
      style.textContent =
        '[data-example="Tabs/SelectedMiddleTab"] [role="tablist"] { width: 150px !important; }';
      document.documentElement.append(style);
    };
    if (document.documentElement) narrow();
    else
      new MutationObserver(
        (_, watch) => document.documentElement && (watch.disconnect(), narrow()),
      ).observe(document, { childList: true });
  });
  const narrow = await opened.newPage();
  await narrow.goto(`${url}&part=Tabs`, { waitUntil: 'load' });
  await narrow.waitForSelector(
    '[data-example="Tabs/SelectedMiddleTab"] [role="tab"][aria-selected="true"]',
  );
  await awaitFonts(narrow);
  const shown = await narrow
    .locator('[data-example="Tabs/SelectedMiddleTab"] [role="tablist"]')
    .evaluate((element) => {
      const box = element.getBoundingClientRect();
      const face = element.querySelector('[aria-selected="true"]').getBoundingClientRect();
      return {
        inside: face.left >= box.left - 1 && face.right <= box.right + 1,
        width: box.width,
        at: element.scrollLeft,
        left: face.left - box.left,
        face: face.width,
      };
    });
  if (shown.width > 151 || !shown.inside)
    fail(
      named,
      `a strip ${shown.width} px wide opens with its selected face out of sight: scrolled ${shown.at}, the face ${shown.face} px wide at ${shown.left}`,
    );
  await opened.close();
}

// ---- the filters in force: removing a chip by keyboard never drops the focus to the document; with no toolbar it goes to the region of the rows --------
async function applied(browser, url, where) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  const active = () =>
    page.evaluate(() => {
      const element = document.activeElement;
      if (element?.matches('input[type="search"]')) return 'the search';
      if (element?.matches('[role="region"][tabindex]'))
        return `the region of ${element.closest('[data-example]')?.getAttribute('data-example')}`;
      return element?.getAttribute('aria-label') ?? element?.tagName;
    });
  const load = async () => {
    await page.goto(`${url}&part=DataView`, { waitUntil: 'load' });
    await page.waitForSelector('[data-example="DataView/AppliedFilters"]');
  };
  const example = page.locator('[data-example="DataView/AppliedFilters"]');
  const expectFocus = async (named, want) => {
    const got = await active();
    if (got !== want)
      fail(`${where} applied`, `${named}: the focus is on ${got}, expected ${want}`);
  };
  await load();
  await example.getByRole('button', { name: 'Remove Search: api' }).focus();
  await page.keyboard.press('Enter');
  await expectFocus('after the first chip was removed', 'Remove Group: checkout');
  await page.keyboard.press('Enter');
  await expectFocus('after the last chip was removed', 'the search');
  await load();
  await example.getByRole('button', { name: 'Clear filters' }).focus();
  await page.keyboard.press('Enter');
  await expectFocus('after Clear filters', 'the search');
  const bare = page.locator('[data-example="DataView/AppliedFiltersNoToolbar"]');
  const rows = 'the region of DataView/AppliedFiltersNoToolbar';
  await load();
  await bare.getByRole('button', { name: 'Remove Search: api' }).focus();
  await page.keyboard.press('Enter');
  await expectFocus('with no toolbar, after the first chip was removed', 'Remove Group: checkout');
  await page.keyboard.press('Enter');
  await expectFocus('with no toolbar, after the last chip was removed', rows);
  await load();
  await bare.getByRole('button', { name: 'Clear filters' }).focus();
  await page.keyboard.press('Enter');
  await expectFocus('with no toolbar, after Clear filters', rows);
  report.notes.push(
    `${where} applied: the focus follows a removed chip and a cleared row, to the rows with no toolbar`,
  );
  await context.close();
}

// ---- the commands that end a row stay in reach while the table scrolls sideways ---------------------------------------------------------------------
// DataTable/CommandsInReach is wider than its two cells at every width of the page: four columns, the identity pinned at the start and the last one, the row's commands, at the end. In both engines the commands are whole inside the region at
// the start of the scroll, the pinned edge has its line, the region's scroll padding is what the pinned columns cover, and both pinned columns are at their edges of the region once it has scrolled to the middle (measured again after the scroll: a pin
// that keeps its attribute and loses its stickiness is in place only at the start). The scroll stays where it is when the region takes the focus, and a control of the Group column that the keyboard focuses is moved clear of both.
async function commands(browser, url, where) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  await page.goto(`${url}&part=DataTable`, { waitUntil: 'load' });
  const region = page.locator('[data-example="DataTable/CommandsInReach"] [role="region"]');
  await region.waitFor();
  for (const width of [1440, 1280, 1024]) {
    await page.setViewportSize({ width, height: 900 });
    await awaitFonts(page);
    const at = await region.evaluate((box) => {
      const [start, end] = ['0', 'end'].map((pin) =>
        box.querySelector(`tbody td[data-ov-pin="${pin}"]`),
      );
      if (start === null || end === null)
        return {
          pinned: false,
          width: box.clientWidth,
          scrolls: box.scrollWidth,
          pins: [...box.querySelectorAll('tbody tr:first-child td')]
            .map((cell) => cell.dataset.ovPin ?? '-')
            .join(),
        };
      const edges = (element) => ({
        left: element.getBoundingClientRect().left,
        right: element.getBoundingClientRect().right,
      });
      // The room the region shows, inside its scrollbar: WebKit's takes 8 px of it.
      const shown = () => {
        const left = box.getBoundingClientRect().left + box.clientLeft;
        return { left, right: left + box.clientWidth };
      };
      const pins = () => ({ region: shown(), start: edges(start), end: edges(end) });
      const style = getComputedStyle(box);
      const rest = { region: shown(), commands: edges(end.querySelector('button')) };
      box.scrollLeft = (box.scrollWidth - box.clientWidth) / 2;
      const midway = box.scrollLeft;
      const scrolled = pins();
      box.focus();
      const byRegion = box.scrollLeft;
      const control = box.querySelector('tbody tr td:nth-child(3) button');
      control.blur();
      box.scrollLeft = 0;
      control.focus();
      return {
        pinned: true,
        overflows: box.scrollWidth > box.clientWidth,
        rest,
        midway,
        scrolled,
        byRegion,
        focused: pins(),
        control: edges(control),
        edge: getComputedStyle(end).boxShadow,
        padding: `${style.scrollPaddingLeft} ${style.scrollPaddingRight}`,
        covered: `${start.offsetWidth}px ${end.offsetWidth}px`,
      };
    });
    const held = (seen) =>
      Math.abs(seen.start.left - seen.region.left) < 0.5 &&
      Math.abs(seen.end.right - seen.region.right) < 0.5;
    const why = !at.pinned
      ? `the identity and the commands are not both pinned: the first row's cells have pins ${at.pins}, in a region ${at.width} wide holding a table ${at.scrolls} wide`
      : !at.overflows
        ? 'the table fits its cell, so the check proves nothing'
        : at.rest.commands.left < at.rest.region.left - 0.5 ||
            at.rest.commands.right > at.rest.region.right + 0.5
          ? 'the commands are not whole inside the region'
          : !held(at.scrolled)
            ? `a pinned column left its edge of the region when it scrolled: the identity at ${at.scrolled.start.left} and the commands ending at ${at.scrolled.end.right}, in a region from ${at.scrolled.region.left} to ${at.scrolled.region.right}`
            : at.edge === 'none'
              ? 'the pinned commands have no edge line'
              : at.padding !== at.covered
                ? `the scroll padding is ${at.padding}, and the pinned columns cover ${at.covered}`
                : at.byRegion !== at.midway
                  ? `the scroll moved from ${at.midway} to ${at.byRegion} when the region took the focus`
                  : at.control.right > at.focused.end.left + 0.5 ||
                      at.control.left < at.focused.start.right - 0.5
                    ? `the focused control (${at.control.left} to ${at.control.right}) is under a pinned column (${at.focused.start.right} and ${at.focused.end.left})`
                    : '';
    if (why) fail(`${where} commands at ${width}`, why);
  }

  // The button a table ends each row in (`rowMenuLabel`) is drawn at rest, on every row: with no pointer on the table and no focus in it, a person can see that a row has actions.
  await page.mouse.move(0, 0);
  const buttons = await page
    .locator('[data-example="DataTable/RowMenu"] tbody button[data-ov-menu]')
    .evaluateAll((elements) =>
      elements.map((button) => {
        const style = getComputedStyle(button);
        return (
          style.opacity === '1' &&
          style.visibility === 'visible' &&
          button.getBoundingClientRect().width > 0
        );
      }),
    );
  if (buttons.length === 0 || buttons.includes(false))
    fail(
      `${where} commands`,
      `the row's button is not drawn at rest: ${buttons.filter(Boolean).length} of ${buttons.length} rows show it`,
    );

  // Buttons before the menu's (`rowButtons`) leave the rows as tall as a table without them: the windowed rows are placed by that one height.
  const [plain, buttoned] = await Promise.all(
    ['RowMenu', 'RowButtons'].map((name) =>
      page
        .locator(`[data-example="DataTable/${name}"] tbody tr[data-ov-index]`)
        .first()
        .evaluate((row) => row.getBoundingClientRect().height),
    ),
  );
  if (plain !== buttoned)
    fail(
      `${where} commands`,
      `a row with row buttons is ${buttoned} px tall, a row without them ${plain} px`,
    );

  report.notes.push(
    `${where} commands: both pins whole, edged, padded and held at their edges once scrolled; the scroll left alone by the region; the focus clear of them; at 1440, 1280 and 1024 wide`,
  );
  await context.close();
}

// ---- the rail of the timeline lists: the ink of every sign is at the centre of its ring ---------------------------------------------
// The rail of a HistoryList and a ChangeList draws a sign in a ring for every row: `+`, `−`, `≠` and `↔` (shapes of the list, on a 12 px artboard), and the glyphs of a gap and of the start of the history (registry
// glyphs). The ink of each (the geometry of its paths and half a stroke round them, in page pixels) must be at the centre of its ring in both directions, within the registry's own tolerance for the ink of a glyph (0.5 px
// at this size), and every ring of a list must stand on one vertical: the line of the rail. The text characters the signs were drawn with before sat 1.4 to 1.9 px under the centre, whatever the engine.
// Also here: the line layout of Field, whose label and switch are centred on one line and whose switch ends where the line does.
const INK_OFF_CENTRE_RAIL = 0.5;
async function railGeometry(page, where) {
  const marks = await page
    .locator(
      '[data-example^="HistoryList/"] [data-ov-part="mark"], [data-example^="ChangeList/"] [data-ov-part="mark"]',
    )
    .evaluateAll((elements) =>
      elements.map((mark) => {
        const ring = mark.getBoundingClientRect();
        const svg = mark.querySelector('svg');
        if (svg === null) return { drawn: `text ${mark.textContent}` };
        const box = svg.viewBox.baseVal.width;
        const scale = svg.getBoundingClientRect().width / box;
        let minX = Infinity,
          minY = Infinity,
          maxX = -Infinity,
          maxY = -Infinity;
        for (const path of svg.querySelectorAll('path')) {
          const b = path.getBBox();
          const stroked =
            path.getAttribute('stroke') !== null ||
            path.getAttribute('data-ov-stroke') !== null ||
            getComputedStyle(path).stroke !== 'none';
          const pad = stroked
            ? Number.parseFloat(
                getComputedStyle(path).strokeWidth || path.getAttribute('stroke-width') || '1',
              ) / 2
            : 0;
          minX = Math.min(minX, b.x - pad);
          minY = Math.min(minY, b.y - pad);
          maxX = Math.max(maxX, b.x + b.width + pad);
          maxY = Math.max(maxY, b.y + b.height + pad);
        }

        const at = svg.getBoundingClientRect();
        return {
          drawn:
            svg.getAttribute('data-ov-sign') === null
              ? `glyph ${svg.getAttribute('data-ov-glyph')}`
              : `sign ${svg.getAttribute('data-ov-sign')}`,
          ringW: ring.width,
          list: mark.closest('[data-example]')?.getAttribute('data-example'),
          centreX: ring.left + ring.width / 2,
          offX: at.left + ((minX + maxX) / 2) * scale - (ring.left + ring.width / 2),
          offY: at.top + ((minY + maxY) / 2) * scale - (ring.top + ring.height / 2),
        };
      }),
    );
  const text = marks.filter((mark) => mark.drawn.startsWith('text '));
  if (text.length > 0)
    fail(
      where,
      `the rail draws a sign as text: ${[...new Set(text.map((mark) => mark.drawn))].join(', ')}`,
    );
  const drawn = marks.filter((mark) => !mark.drawn.startsWith('text '));
  const kinds = new Set(drawn.map((mark) => mark.drawn));
  for (const want of [
    'sign plus',
    'sign minus',
    'sign not-equal',
    'sign both-ways',
    'glyph eye-off',
    'glyph history',
  ]) {
    if (!kinds.has(want))
      fail(
        where,
        `no ring of the rail draws ${want} on the parts page: the check of its centring proves nothing for it`,
      );
  }

  for (const mark of drawn) {
    if (
      Math.abs(mark.offX) > INK_OFF_CENTRE_RAIL + 0.01 ||
      Math.abs(mark.offY) > INK_OFF_CENTRE_RAIL + 0.01
    )
      fail(
        where,
        `${mark.list}: ${mark.drawn} has its ink ${mark.offX.toFixed(2)}, ${mark.offY.toFixed(2)} px from the centre of its ring (at most ${INK_OFF_CENTRE_RAIL})`,
      );
  }

  const byList = Map.groupBy(drawn, (mark) => mark.list);
  for (const [list, rings] of byList) {
    const xs = rings.map((mark) => mark.centreX);
    if (Math.max(...xs) - Math.min(...xs) > 0.5)
      fail(
        where,
        `${list}: the rings of the rail stand ${(Math.max(...xs) - Math.min(...xs)).toFixed(2)} px apart sideways`,
      );
  }

  const worstOf = (marks) =>
    Math.max(...marks.map((mark) => Math.max(Math.abs(mark.offX), Math.abs(mark.offY))));
  const perKind = [...kinds]
    .sort()
    .map((kind) => `${kind} ${worstOf(drawn.filter((mark) => mark.drawn === kind)).toFixed(2)}`)
    .join(', ');
  report.notes.push(
    `${where} rail: ${drawn.length} rings, ink off centre in px at most: ${perKind}`,
  );

  const line = await page
    .locator('[data-example="Field/LineWithToggle"] [data-ov-layout="line"]')
    .evaluate((root) => {
      const label = root.querySelector('label').getBoundingClientRect();
      const toggle = root.querySelector('[role="switch"]').getBoundingClientRect();
      const row = root.getBoundingClientRect();
      const place = root.parentElement;
      const style = getComputedStyle(place);
      const widthGap =
        place.clientWidth -
        Number.parseFloat(style.paddingLeft) -
        Number.parseFloat(style.paddingRight) -
        row.width;
      return {
        centreOff: toggle.top + toggle.height / 2 - (label.top + label.height / 2),
        endGap: row.right - toggle.right,
        startGap: label.left - row.left,
        widthGap,
        height: row.height,
      };
    });
  if (Math.abs(line.centreOff) > 0.5)
    fail(
      where,
      `Field line: the switch is ${line.centreOff.toFixed(2)} px from the centre of its label`,
    );
  if (Math.abs(line.endGap) > 0.5)
    fail(
      where,
      `Field line: the switch ends ${line.endGap.toFixed(2)} px short of the end of the line`,
    );
  if (Math.abs(line.startGap) > 0.5)
    fail(
      where,
      `Field line: the label starts ${line.startGap.toFixed(2)} px in from the start of the line`,
    );
  if (line.height < 23.99) fail(where, `Field line: ${line.height} px high, 24 at least`);
  if (Math.abs(line.widthGap) > 0.5)
    fail(where, `Field line: ${line.widthGap.toFixed(2)} px narrower than its place`);
  report.notes.push(
    `${where} field line: switch ${line.centreOff.toFixed(2)} px off its label's centre, ${line.endGap.toFixed(2)} px short of the end of the line, ${line.height} px high`,
  );
}

// ---- MiddleEllipsis: a cut name is announced and copied once, whole -----------------------------------------------------------
// Head and tail are two boxes of a flex row, which both engines read as two words (`alertmanager-5d5bcf5596 -qxv45`) and copy with a line
// break between. The name is the single string `data-ov-full` holds: the accessibility tree (Playwright's aria snapshot, both engines) of
// the example must be that one text, and selecting the whole box and copying must yield it unchanged. At least one example is cut, or the
// check proves nothing.
async function ellipsisName(page, where) {
  const examples = await page
    .locator('[data-example^="MiddleEllipsis/"]')
    .evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-example')));
  if (examples.length === 0) fail(where, 'no MiddleEllipsis example on the parts page');
  let cutOnes = 0;
  const rows = {};
  for (const example of examples) {
    const root = page.locator(`[data-example="${example}"] [data-ov-clip]`);
    const read = await root.evaluate((box) => {
      // The window's chrome takes no selection (base.css): a name is copied where it is drawn as text a person may select.
      box.closest('[data-example]').setAttribute('data-ov-selectable', '');
      const selection = getSelection();
      selection.selectAllChildren(box);
      const copied = selection.toString();
      selection.removeAllRanges();
      return {
        name: box.getAttribute('data-ov-full') ?? box.textContent,
        cut: box.scrollWidth > box.clientWidth + 1,
        copied,
      };
    });
    const snapshot = (await root.ariaSnapshot()).replace(/\n\s*/g, ' ').trim();
    if (read.cut) cutOnes += 1;
    rows[example] = { ...read, snapshot };
    if (snapshot !== `- text: ${read.name}`)
      fail(
        where,
        `${example}: the accessibility tree reads ${JSON.stringify(snapshot)}, expected the one text ${JSON.stringify(read.name)}`,
      );
    if (read.copied.trim() !== read.name)
      fail(
        where,
        `${example}: selecting the name copies ${JSON.stringify(read.copied)}, expected ${JSON.stringify(read.name)}`,
      );
  }

  if (cutOnes === 0)
    fail(
      where,
      'no MiddleEllipsis example is cut on the parts page: the check of a cut name proves nothing',
    );
  report.a11y[where].ellipsis = rows;
}

// Built-ins share several initial data and severity colours. Give the stories distinct roles so a fallback to generic paint cannot pass.
async function chartPaint(page, where, onlyPart) {
  const hues = ['blue', 'green', 'amber', 'red', 'purple', 'cyan', 'gray'];
  const roles = [
    ...hues.map((hue) => `data-${hue}`),
    'chart-grid',
    'chart-axis',
    'border-control',
    'accent',
    'icon',
    'fg-muted',
    'fg-on-data',
    'progress-track',
    'tint-blue',
    'link',
    'success-fg',
    'warning-fg',
    'error-fg',
  ];
  const inks = Object.fromEntries(
    roles.map((role, index) => [role, `rgb(${17 + index * 11}, 50, 145)`]),
  );
  const part = (name) => `[data-ov-part="${name}"]`;
  const tone = (value) => `[data-ov-tone="${value}"]`;
  const filled = `${part('pip')}[data-ov-filled="true"]`;
  const checks = [
    ...hues.flatMap((hue) => [
      [
        'Sparkline/Series',
        `${part('sparkline')}${tone(hue)} ${part('line')}:not([d=""])`,
        'stroke',
        `data-${hue}`,
      ],
      [
        'Sparkline/Series',
        `${part('sparkline')}${tone(hue)} ${part('point')}`,
        'fill',
        `data-${hue}`,
      ],
      [
        'Meter/Tones',
        `${part('part')}${tone(hue)}:not([data-ov-empty])`,
        'background-color',
        `data-${hue}`,
      ],
      [
        'LevelMeter/Series',
        `${part('level-meter')}${tone(hue)} ${filled}`,
        'background-color',
        `data-${hue}`,
      ],
      ['Timeline/Series', `${part('span')}${tone(hue)}`, 'background-color', `data-${hue}`],
    ]),
    ['Sparkline/Load', part('line'), 'stroke', 'icon'],
    [
      'Sparkline/SparseData',
      '[aria-label="No samples"] ' + part('baseline'),
      'stroke',
      'border-control',
    ],
    ['Meter/Micro', `${part('part')}:not([data-ov-tone])`, 'background-color', 'accent'],
    ['Meter/Stacked', part('text'), 'color', 'fg-on-data'],
    [
      'Meter/Stacked',
      `${part('part')}${tone('gray')}[data-ov-hatch]`,
      'background-image',
      'data-gray',
    ],
    ['LevelMeter/Default', filled, 'background-color', 'accent'],
    [
      'LevelMeter/Default',
      `${part('pip')}:not([data-ov-filled])`,
      'background-color',
      'progress-track',
    ],
    ['LevelMeter/Default', part('caption'), 'color', 'fg-muted'],
    ['Timeline/Series', part('grid-line'), 'background-color', 'chart-grid'],
    ['Timeline/Series', part('tick'), 'color', 'chart-axis'],
    ['Timeline/SeveralAxes', part('caption'), 'color', 'fg-muted'],
    [
      'Timeline/Default',
      `${part('span')}[data-ov-shape="bar"]:not([data-ov-tone])`,
      'background-color',
      'accent',
    ],
    ['Timeline/NowAndOpen', `${part('tail')}${tone('cyan')}`, 'background-image', 'data-cyan'],
    ['Timeline/DenseCadence', part('cadence'), 'background-image', 'data-gray'],
    ['TimeAxis/TimeStripAllLayers', `${part('time-ticks')} > text`, 'fill', 'chart-axis'],
    ['TimeAxis/TimeStripAllLayers', `${part('time-ticks')} > path`, 'stroke', 'chart-axis'],
    [
      'TimeAxis/TimeStripAllLayers',
      `${part('change-density')} > path:not([fill]):not([d=""])`,
      'fill',
      'data-blue',
    ],
    [
      'TimeAxis/TimeStripAllLayers',
      `${part('change-density')} > path[fill]:not([d=""])`,
      'stroke',
      'data-blue',
    ],
    ['TimeAxis/TimeStripAllLayers', 'pattern[id$="-undated"] line', 'stroke', 'data-blue'],
    [
      'TimeAxis/PartlyObserved',
      `${part('coverage-track')} > path:last-of-type:not([d=""])`,
      'fill',
      'tint-blue',
    ],
    [
      'TimeAxis/PartlyObserved',
      '[data-ov-band="partial"], pattern[id$="-partial"] line',
      'stroke',
      'data-blue',
    ],
    [
      'TimeAxis/CoverageLegendWithPartlyObserved',
      'li:nth-last-child(2) svg > rect',
      'fill',
      'data-blue',
    ],
    [
      'TimeAxis/CoverageLegendWithPartlyObserved',
      'li:last-child svg > rect',
      'stroke',
      'data-blue',
    ],
    ['TimeAxis/PastInstant', '[data-ov-handle] > span', 'background-color', 'accent'],
    ...Object.entries({
      created: 'green',
      removed: 'red',
      updated: 'amber',
      relationship: 'blue',
    }).map(([kind, hue]) => [
      'ChangeList/Changes',
      `[data-ov-kind="${kind}"] ${part('mark')}`,
      'border-top-color',
      `data-${hue}`,
    ]),
    ...Object.entries({ a: 'blue', b: 'purple' }).flatMap(([end, hue]) => [
      [
        'TimeAxis/Compare',
        `[data-ov-handle]${tone(end)} > span`,
        'background-color',
        `data-${hue}`,
      ],
      [
        'TimeAxis/HandleLabelPair',
        `${part('handle-label')}${tone(end)}`,
        'background-color',
        `data-${hue}`,
      ],
      [
        'HistoryList/CompareMarks',
        `[data-ov-ab="${end.toUpperCase()}"]`,
        'background-color',
        `data-${hue}`,
      ],
    ]),
    ['TimeAxis/HandleLabelPair', part('handle-label'), 'color', 'fg-on-data'],
    ['HistoryList/CompareMarks', '[data-ov-ab]', 'color', 'fg-on-data'],
    ...['success', 'warning', 'error'].flatMap((state) => [
      [
        'Sparkline/Tones',
        `${part('sparkline')}${tone(state)} ${part('line')}`,
        'stroke',
        `${state}-fg`,
      ],
      ['Meter/Tones', `${part('part')}${tone(state)}`, 'background-color', `${state}-fg`],
      [
        'LevelMeter/Tones',
        `${part('level-meter')}${tone(state)} ${filled}`,
        'background-color',
        `${state}-fg`,
      ],
    ]),
    ['Timeline/NowAndOpen', `${part('span')}${tone('error')}`, 'background-color', 'error-fg'],
    ['Timeline/NowAndOpen', part('now'), 'color', 'link'],
    // Kit wave B: a donut's arcs and a gauge's arc take their tone's paint over the progress track; a line chart's lines, grid and axis; a heatmap's states and ramp; a wizard's current step.
    ['Donut/Default', `${part('arc')}${tone('success')}`, 'stroke', 'success-fg'],
    ['Donut/Default', `${part('arc')}${tone('error')}`, 'stroke', 'error-fg'],
    ['Donut/Default', part('track'), 'stroke', 'progress-track'],
    ['Donut/KeyUnder', `${part('arc')}${tone('blue')}`, 'stroke', 'data-blue'],
    ['Gauge/Default', `${part('fill')}:not([data-ov-tone])`, 'stroke', 'accent'],
    ['Gauge/Default', part('track'), 'stroke', 'progress-track'],
    ['Gauge/Levels', `${part('fill')}${tone('warning')}`, 'stroke', 'warning-fg'],
    [
      'LineChart/Default',
      `${part('series')}${tone('blue')} ${part('line')}`,
      'stroke',
      'data-blue',
    ],
    ['LineChart/Default', `${part('series')}${tone('blue')} ${part('area')}`, 'fill', 'data-blue'],
    ['LineChart/Default', part('grid-line'), 'stroke', 'chart-grid'],
    ['LineChart/Default', part('baseline'), 'stroke', 'chart-axis'],
    ['LineChart/Default', part('value-tick'), 'color', 'chart-axis'],
    ['LineChart/Threshold', `${tone('error')} ${part('threshold')}`, 'stroke', 'error-fg'],
    ['Heatmap/History', `${part('cell')}${tone('success')}`, 'background-color', 'success-fg'],
    ['Heatmap/History', `${part('cell')}${tone('error')}`, 'background-color', 'error-fg'],
    ['Heatmap/Blocks', `${part('cell')}[data-ov-step="0"]`, 'background-color', 'progress-track'],
    ['Heatmap/Blocks', `${part('cell')}[data-ov-step="5"]`, 'background-color', 'data-green'],
    [
      'WizardSteps/Default',
      `[data-ov-state="current"] ${part('marker')}`,
      'background-color',
      'accent',
    ],
  ];
  const selected =
    onlyPart === undefined ? checks : checks.filter(([story]) => story.startsWith(`${onlyPart}/`));
  const scopes = [...new Set(selected.map(([story]) => `[data-example="${story}"]`))];
  const variables = Object.entries(inks).map(([role, color]) => `--ov-${role}: ${color};`);
  const sheet = await page.addStyleTag({
    content: `${scopes.join(',')} { ${variables.join(' ')} }`,
  });
  try {
    for (const error of await page.evaluate(
      ({ checks, inks }) => {
        const errors = [];
        for (const [story, selector, property, role] of checks) {
          const nodes = document
            .querySelector(`[data-example="${story}"]`)
            ?.querySelectorAll(selector);
          if (!nodes?.length) {
            errors.push(`${story}: no ${selector}`);
            continue;
          }

          const expected = inks[role];
          for (const node of nodes) {
            const actual = getComputedStyle(node).getPropertyValue(property);
            if (
              property === 'background-image' ? !actual.includes(expected) : actual !== expected
            ) {
              errors.push(
                `${story} ${selector}: ${property} is ${actual}; expected --ov-${role} (${expected})`,
              );
            }
          }
        }

        return errors;
      },
      { checks: selected, inks },
    ))
      fail(where, error);
  } finally {
    await sheet.evaluate((style) => style.remove());
  }
}

// The layout of NavList, Meter and Timeline is geometry that jsdom cannot see: a layer that collapsed to the height of the axis row passed every
// unit test (review of PR 1022, P1-1). Measured on the parts page: the `now` line and the grid lines reach the last row; a cadence runs to the
// end of its lane; stacked timelines share their lane edges; the tracks of meters on one scale end at one x.
async function containerParts(page, where) {
  const read = await page.evaluate(() => {
    const rect = (el) => {
      const b = el.getBoundingClientRect();
      return {
        left: b.left,
        right: b.right,
        top: b.top,
        bottom: b.bottom,
        height: b.height,
        width: b.width,
      };
    };
    const within = (name, selector) => [
      ...document.querySelectorAll(`[data-example="${name}"] ${selector}`),
    ];
    const timeline = within('Timeline/NowAndOpen', '[data-ov-part="timeline"]')[0];
    const rows = timeline ? [...timeline.querySelectorAll('[data-ov-part="row"]')].map(rect) : [];
    const dense = within('Timeline/DenseCadence', '[data-ov-part="timeline"]')[0];
    const stacked = within('Timeline/SeveralAxes', '[data-ov-part="timeline"]');
    const tracks = (name) => within(name, '[data-ov-part="track"]').map(rect);
    return {
      rows,
      now: within('Timeline/NowAndOpen', '[data-ov-part="now"]').map(rect),
      lines: within('Timeline/NowAndOpen', '[data-ov-part="grid-line"]').map(rect),
      cadence: dense ? rect(dense.querySelector('[data-ov-part="cadence"]')) : undefined,
      plot: dense ? rect(dense.querySelector('[data-ov-part="plot"]')) : undefined,
      stacked: stacked.map((node) => rect(node.querySelector('[data-ov-part="plot"]'))),
      shared: tracks('Meter/SharedScale'),
      pair: tracks('Meter/Default'),
    };
  });
  const last = read.rows.at(-1);
  if (
    read.rows.length === 0 ||
    read.now.length !== 1 ||
    read.lines.length === 0 ||
    last === undefined
  ) {
    fail(
      where,
      `Timeline/NowAndOpen: expected rows, one now line and grid lines, got ${read.rows.length}, ${read.now.length}, ${read.lines.length}`,
    );
  } else {
    const [now] = read.now;
    if (now.bottom < last.bottom - 1)
      fail(
        where,
        `Timeline/NowAndOpen: the now line ends at ${now.bottom} and the last row at ${last.bottom}: it crosses only the axis`,
      );
    for (const line of read.lines) {
      if (line.height < last.bottom - read.rows[0].top - 1)
        fail(
          where,
          `Timeline/NowAndOpen: a grid line is ${line.height} px high, less than the rows it stands behind (${last.bottom - read.rows[0].top} px)`,
        );
    }
  }

  if (read.cadence === undefined || read.plot === undefined)
    fail(where, 'Timeline/DenseCadence: no cadence');
  else if (Math.abs(read.cadence.right - (read.plot.right - 8)) > 1)
    fail(
      where,
      `Timeline/DenseCadence: the ticks end at ${read.cadence.right}, the lane at ${read.plot.right - 8}`,
    );

  const [first, ...others] = read.stacked;
  if (first === undefined || others.length === 0)
    fail(where, 'Timeline/SeveralAxes: expected two timelines');
  else
    for (const plot of others)
      if (Math.abs(plot.left - first.left) > 0.5 || Math.abs(plot.right - first.right) > 0.5)
        fail(
          where,
          `Timeline/SeveralAxes: lanes ${first.left}..${first.right} and ${plot.left}..${plot.right} differ`,
        );

  for (const [example, boxes] of [
    ['Meter/SharedScale', read.shared],
    ['Meter/Default', read.pair],
  ]) {
    if (boxes.length < 2) fail(where, `${example}: expected two or more tracks`);
    else if (
      boxes.some(
        (box) =>
          Math.abs(box.right - boxes[0].right) > 0.5 || Math.abs(box.width - boxes[0].width) > 0.5,
      )
    )
      fail(
        where,
        `${example}: the tracks of one scale are ${boxes.map((box) => `${box.left}..${box.right}`).join(', ')}`,
      );
  }

  await chartPaint(page, where);
}

// Measure one table across viewport sizes, with and without a group column. Check the actual row headings, not only their corners.
function matrixDimensions(region) {
  const table = region.querySelector('table');
  const heads = [...table.querySelectorAll('thead [data-ov-part="column"]')];
  const last = heads.at(-1).querySelector('[data-ov-part="heading-text"]');
  const bounds = region.getBoundingClientRect();
  const clipped = [];
  for (const cell of table.querySelectorAll('th[data-ov-part="column"], td')) {
    const content = cell.firstElementChild?.getBoundingClientRect();
    const box = cell.getBoundingClientRect();
    if (
      content &&
      (content.left < box.left - 1 ||
        content.right > box.right + 1 ||
        content.top < box.top - 1 ||
        content.bottom > box.bottom + 1)
    )
      clipped.push(cell.textContent || cell.getAttribute('aria-label'));
  }
  const tableBox = table.getBoundingClientRect();
  const data = Object.fromEntries(
    heads.map((head) => [head.textContent, head.getBoundingClientRect().width]),
  );
  const names = [...table.tBodies[0].rows[0].querySelectorAll('th')].map(
    (name) => name.getBoundingClientRect().width,
  );
  region.scrollLeft = region.scrollWidth;
  const distance = region.scrollLeft;
  const end = last.getBoundingClientRect();
  const pinnedEnd = table.querySelector('th[scope="row"]').getBoundingClientRect().right;
  region.scrollLeft = 0;
  return {
    viewport: bounds.width,
    fillsFrame: Math.abs(region.parentElement.getBoundingClientRect().width - bounds.width) < 1,
    table: tableBox.width,
    left: tableBox.left - bounds.left,
    data,
    names,
    clipped,
    distance,
    endVisible: end.left >= pinnedEnd - 1 && end.right <= bounds.right + 1,
  };
}

// Horizontal geometry belongs to the axes, not the vertical window. Exercise undersized and roomy panes with a
// long group/name and two different multi-mark cells that exist only in the middle window.
async function matrixWindowTracks(page, list, where) {
  const peek = (el) => {
    const rect = el.getBoundingClientRect();
    const box = (node) => node.getBoundingClientRect();
    return {
      x: el.scrollLeft,
      w: el.scrollWidth,
      h: el.scrollHeight,
      frame: rect.height,
      next: box(el.nextElementSibling).top - rect.top,
      tracks: [...el.querySelectorAll('thead th')].map((th) => [
        box(th).left - rect.left,
        box(th).width,
      ]),
      rows: [...el.querySelectorAll('tr[data-ov-part="row"]')].map((tr) => [
        tr.rowIndex,
        box(tr).top - rect.top,
        box(tr).height,
      ]),
    };
  };
  const preview = page.getByRole('radiogroup', { name: 'Activity preview' });
  for (const width of [420, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await list.evaluate((el) => {
      el.scrollTop = 0;
      el.scrollLeft = el.scrollWidth;
    });
    await list.getByRole('rowheader', { name: 'Source 1', exact: true }).waitFor({ timeout: 3000 });
    const top = await list.evaluate(peek);
    if ((width === 420) !== top.x > 0)
      fail(
        where,
        `Matrix: expected only the narrow window to overflow horizontally (${width}: ${top.x})`,
      );
    await list.evaluate((el) => {
      el.scrollTop = 65 * el.querySelector('tr[data-ov-part="row"]').getBoundingClientRect().height;
    });
    const varied = list.locator('tr[aria-rowindex="67"]');
    await varied.getByRole('img', { name: '256 deliveries' }).waitFor({ timeout: 3000 });
    const middle = await list.evaluate(peek);
    const faces = await varied.evaluate((tr) => {
      const [sampled, free] = tr.querySelectorAll('[data-ov-part="window-face"]');
      free.scrollLeft = free.scrollWidth;
      // The marks of a Matrix are one Tab stop and the arrows move between them (#2160), so a face that scrolls is focusable, not a stop of its own.
      return {
        sampledFits: sampled.scrollWidth <= sampled.clientWidth + 1,
        reachable:
          free.scrollLeft > 0 &&
          free.hasAttribute('tabindex') &&
          free.querySelector('[aria-label="Retryable"]').getBoundingClientRect().right <=
            free.getBoundingClientRect().right + 1,
      };
    });
    if (!faces.sampledFits || !faces.reachable)
      fail(
        where,
        `Matrix: representative marks must fit; wider unhinted marks must remain reachable (${JSON.stringify(faces)})`,
      );
    await list.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    await list
      .getByRole('rowheader', { name: 'Source 180', exact: true })
      .waitFor({ timeout: 3000 });
    await list.focus();
    const tail = await list.evaluate(peek);
    for (const at of [middle, tail])
      if (
        at.w !== top.w ||
        at.x !== top.x ||
        at.tracks.some((track, i) => track.some((v, p) => Math.abs(top.tracks[i][p] - v) > 1))
      ) {
        fail(
          where,
          `Matrix: tracks or horizontal position changed when the mounted rows changed at ${width}px: ${JSON.stringify([top.tracks, at.tracks, top.x, at.x])}`,
        );
      }
    for (const [placement, name] of [
      ['Header', 'Updating sources'],
      ['Tail', 'Loading more sources'],
      ['None', null],
    ]) {
      // A network notification does not take focus: dispatch the real example control's activation without focusing it.
      await preview.getByRole('radio', { name: placement }).dispatchEvent('click');
      if (name === null)
        await list.getByRole('status').waitFor({ state: 'detached', timeout: 3000 });
      else {
        const cue = list.getByRole('status', { name });
        await cue.waitFor({ state: 'attached', timeout: 3000 });
        const seen = await cue.evaluate((status) => {
          const el = status.closest('[data-ov-windowed]'),
            frame = el.getBoundingClientRect(),
            line = status.firstElementChild.getBoundingClientRect();
          // The visible palette ends above a classic horizontal scrollbar, not at the outer border of the scroller.
          const top = frame.top + el.clientTop,
            left = frame.left + el.clientLeft;
          return {
            edge:
              status.dataset.ovPlacement === 'header'
                ? line.top - top
                : line.bottom - (top + el.clientHeight),
            x: line.left - left,
            right: line.right - left,
            width: line.width,
            height: line.height,
            available: el.clientWidth,
          };
        });
        if (!(
          seen.width >= 16 &&
          seen.height >= 1 &&
          Math.abs(seen.edge) <= 1 &&
          seen.x >= -1 &&
          seen.right <= seen.available + 1
        ))
          fail(
            where,
            `Matrix: ${placement} cue is outside the visible viewport edge (${width}px): ${JSON.stringify(seen)}`,
          );
      }
      const after = await list.evaluate(peek);
      if (
        JSON.stringify(after) !== JSON.stringify(tail) ||
        !(await list.evaluate((el) => document.activeElement === el))
      )
        fail(
          where,
          `Matrix: ${placement} activity changed rows, scroll extent/position, focus, or the following table (${width}px)`,
        );
    }
    report.notes.push(
      `${where} Matrix/ScrollableGroups: ${width}px viewport; stable tracks ${top.tracks.map(([, w]) => Math.round(w)).join('/')} px, horizontal offset ${top.x}; status swaps preserve rows, focus and following view`,
    );
  }
}

// Sample the actual rendered perimeter, including the pixels beside the sticky heading and the platform scrollbar.
// The hairline is the same with and without the focus: a scroll region draws no ring.
async function matrixFramePaint(region, focused, where) {
  const shot = await region.screenshot({ scale: 'device', animations: 'disabled' });
  const result = await region.evaluate(
    async (el, { focused, base64 }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      const w = (canvas.width = image.width),
        h = (canvas.height = image.height);
      const ctx = canvas.getContext('2d');
      ctx.drawImage(image, 0, 0);
      const data = ctx.getImageData(0, 0, w, h).data;
      const style = getComputedStyle(el);
      const radius = parseFloat(style.getPropertyValue('--ov-radius-control'));
      const scale = window.devicePixelRatio;
      ctx.fillStyle = style.backgroundColor;
      ctx.fillRect(0, 0, 1, 1);
      ctx.fillStyle = style.getPropertyValue('--ov-border-subtle').trim();
      ctx.fillRect(0, 0, 1, 1);
      const wanted = ctx.getImageData(0, 0, 1, 1).data.slice(0, 3);
      const rgb = (x, y) => {
        const i = (y * w + x) * 4;
        return [data[i], data[i + 1], data[i + 2]];
      };
      const matches = (x, y) => {
        const i = (y * w + x) * 4;
        return (
          Math.abs(wanted[0] - data[i]) <= 5 &&
          Math.abs(wanted[1] - data[i + 1]) <= 5 &&
          Math.abs(wanted[2] - data[i + 2]) <= 5
        );
      };
      // The diagonal crosses the circular perimeter, while the screenshot's extreme corner lies outside the curve.
      // One device pixel of slack covers a fractional screenshot origin and antialiasing at the boundary.
      const diagonal = radius * (1 - Math.SQRT1_2) * scale;
      const stroke = Math.SQRT2 * scale;
      const corners = [
        ['top left', 0, 0, 1, 1, style.borderTopLeftRadius],
        ['top right', w - 1, 0, -1, 1, style.borderTopRightRadius],
        ['bottom left', 0, h - 1, 1, -1, style.borderBottomLeftRadius],
        ['bottom right', w - 1, h - 1, -1, -1, style.borderBottomRightRadius],
      ].map(([name, x, y, dx, dy, cornerRadius]) => {
        const apex = rgb(x, y);
        for (
          let i = Math.max(1, Math.floor(diagonal) - 1);
          i <= Math.ceil(diagonal + stroke);
          i++
        ) {
          if (matches(x + i * dx, y + i * dy))
            return {
              name,
              radius: parseFloat(cornerRadius),
              apex,
              paintedApex: matches(x, y),
              arc: i / scale,
            };
        }
        return {
          name,
          radius: parseFloat(cornerRadius),
          apex,
          paintedApex: matches(x, y),
          arc: null,
        };
      });
      const inset = Math.ceil((radius + 2) * scale);
      const strip = Array.from({ length: Math.ceil(2 * scale) + 1 }, (_, i) => i);
      const missing = { top: 0, left: 0, right: 0, bottom: 0 };
      for (let x = inset; x < w - inset; x++) {
        if (!strip.some((y) => matches(x, y))) missing.top++;
        if (!strip.some((y) => matches(x, h - y - 1))) missing.bottom++;
      }
      for (let y = inset; y < h - inset; y++) {
        if (!strip.some((x) => matches(x, y))) missing.left++;
        if (!strip.some((x) => matches(w - x - 1, y))) missing.right++;
      }
      return {
        missing,
        focusVisible: el.matches(':focus-visible'),
        wanted: [...wanted],
        radius,
        corners,
        scale,
        width: w / scale,
        height: h / scale,
      };
    },
    { focused, base64: shot.toString('base64') },
  );
  const label = await region.getAttribute('aria-label');
  report.matrixFrames.push({ engine: where, label, focused, ...result });
  if (SHOTS)
    writeFileSync(path.join(SHOTS, `matrix-${where}-${report.matrixFrames.length}.png`), shot);
  if (result.focusVisible !== focused || Object.values(result.missing).some((pixels) => pixels > 0))
    fail(
      where,
      `Matrix: ${focused ? 'focused' : 'neutral'} perimeter not continuous: ${JSON.stringify(result)}`,
    );
  if (
    !(result.radius > 0) ||
    result.corners.some(
      (corner) => corner.radius !== result.radius || corner.paintedApex || corner.arc === null,
    )
  ) {
    fail(
      where,
      `Matrix: ${focused ? 'focused' : 'neutral'} perimeter did not round all four ${result.radius}px corners: ${JSON.stringify(result.corners)}`,
    );
  }
}

async function matrixFillHeight(page, where) {
  const region = page.getByRole('region', { name: 'Inventory in the available space' });
  const options = page.getByRole('radiogroup', { name: 'Fill inventory' });
  const peek = (el) => {
    const rect = el.getBoundingClientRect(),
      parent = el.parentElement.getBoundingClientRect();
    const rows = [...el.querySelectorAll('tr[data-ov-part="row"]')],
      heights = rows.map((r) => r.getBoundingClientRect().height);
    const body = el.querySelector('th[scope="row"]').getBoundingClientRect(),
      head = el.querySelector('thead [data-ov-part="corner"]');
    const corner = head.getBoundingClientRect(),
      end = el.querySelector('thead th:last-child').getBoundingClientRect(),
      value = rows.at(-1).lastElementChild.getBoundingClientRect();
    return {
      height: rect.height,
      bottom: parent.bottom - rect.bottom,
      w: el.clientWidth,
      y: el.scrollTop,
      x: el.scrollLeft,
      available: el.clientHeight - corner.height,
      h: heights[0],
      sameHeight: heights.every((h) => Math.abs(h - heights[0]) < 1),
      mounted: rows.length,
      scrolls: el.scrollHeight > el.clientHeight + 1,
      space: rect.bottom - el.querySelector('table').getBoundingClientRect().bottom,
      aligned:
        Math.abs(corner.left - body.left) < 1 &&
        Math.abs(corner.width - body.width) < 1 &&
        Math.abs(end.right - value.right) < 1,
      seam:
        Math.abs(corner.top - (rect.top + el.clientTop)) < 1 &&
        getComputedStyle(head).borderBottomWidth === '1px',
      cornerOnTop: head.contains(document.elementFromPoint(corner.left + 4, corner.top + 4)),
    };
  };
  const samples = [];
  for (const [width, height] of [
    [420, 440],
    [1440, 960],
    [420, 440],
  ]) {
    await page.setViewportSize({ width, height });
    await region.scrollIntoViewIfNeeded();
    await region.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
      el.scrollLeft = el.scrollWidth;
    });
    await region
      .getByRole('rowheader', { name: 'Source 180', exact: true })
      .waitFor({ timeout: 3000 });
    const mounted = region.locator('tr[data-ov-part="row"]');
    // A resize delivers asynchronously. Wait for the actual larger/smaller mounted range, not an arbitrary timer.
    if (samples.length === 1)
      await mounted.nth(samples[0].mounted).waitFor({ state: 'attached', timeout: 3000 });
    if (samples.length === 2)
      await mounted.nth(samples[1].mounted - 1).waitFor({ state: 'detached', timeout: 3000 });
    const at = await region.evaluate(peek);
    if (!(
      Math.abs(at.bottom) <= 1 &&
      at.sameHeight &&
      at.aligned &&
      at.seam &&
      at.cornerOnTop &&
      at.y > 0 &&
      (width === 420 ? at.x > 0 : at.x === 0) &&
      at.mounted >= Math.floor(at.available / at.h) &&
      at.mounted <= Math.ceil(at.available / at.h) + 24
    ))
      fail(
        where,
        `Matrix: allocated track, attached header, or body window is wrong at ${width}x${height}: ${JSON.stringify(at)}`,
      );
    samples.push(at);
    await options.getByRole('radio', { name: 'All sources' }).focus();
    await matrixFramePaint(region, false, where);
    await page.keyboard.press('Tab');
    await matrixFramePaint(region, true, where);
  }
  if (!(
    samples[1].height > samples[0].height + 180 &&
    samples[1].mounted > samples[0].mounted &&
    samples[2].mounted === samples[0].mounted &&
    samples[2].height === samples[0].height
  ))
    fail(where, 'Matrix: the window did not gain and lose real rows with its parent');
  await options.getByRole('radio', { name: 'Two sources' }).click();
  await region.getByRole('rowheader', { name: 'Source 1', exact: true }).waitFor({ timeout: 3000 });
  const few = await region.evaluate(peek);
  if (
    few.height !== samples[2].height ||
    few.mounted !== 2 ||
    few.h !== samples[2].h ||
    few.scrolls ||
    few.space < few.h ||
    !few.seam
  )
    fail(
      where,
      `Matrix: short data stretched or collapsed the fill viewport: ${JSON.stringify(few)}`,
    );
  report.notes.push(
    `${where} Matrix/FillViewport: short/tall/short frames ${samples.map((s) => s.height).join('/')} px with ${samples.map((s) => s.mounted).join('/')} mounted rows of 180; two rows stayed ${few.h}px high; neutral and focused perimeter and corner pixels checked`,
  );
}

async function matrixColumnSizing(browser, url, where) {
  const selector = '[data-example="Matrix/ContentColumns"] [data-ov-part="matrix"]';
  const { page, context, errors } = await open(
    browser,
    `${url}&part=Matrix`,
    { width: 420, height: 900 },
    { reducedMotion: 'reduce', deviceScaleFactor: 2 },
    selector,
  );
  await awaitFonts(page);
  const region = page.locator(selector);
  for (const grouped of [true, false]) {
    await region.getByRole('checkbox', { name: 'Group units' }).setChecked(grouped);
    const label = `${where} Matrix/ContentColumns (${grouped ? 'grouped' : 'ungrouped'})`;
    const sizes = [];
    for (const width of [420, 1000, 1440, 2000]) {
      await page.setViewportSize({ width, height: 900 });
      const at = await region.evaluate(matrixDimensions);
      if (!at.fillsFrame || Math.abs(at.left) > 1 || !at.endVisible || at.clipped.length > 0)
        fail(`${label} at ${width}`, `the region clips or shifts: ${JSON.stringify(at)}`);
      if (!(at.data.get < at.data.deletecollection && at.data.list < at.data.deletecollection))
        fail(
          label,
          `the short operations are not narrower than deletecollection: ${JSON.stringify(at.data)}`,
        );
      sizes.push(at);
    }
    const [narrow, medium, wide, widest] = sizes;
    if (
      narrow.distance <= 0 ||
      sizes.slice(1).some((at) => at.distance !== 0 || Math.abs(at.table - at.viewport) > 1)
    )
      fail(
        label,
        'expected a scrollable narrow table and full-width wider tables without scrolling',
      );
    for (const verb of ['get', 'list']) {
      const tracks = sizes.map((at) => at.data[verb]);
      if (!(
        narrow.data[verb] >= 39 &&
        medium.data[verb] > narrow.data[verb] + 2 &&
        wide.data[verb] > medium.data[verb] + 2 &&
        wide.data[verb] <= 60 &&
        Math.abs(widest.data[verb] - wide.data[verb]) <= 1
      ))
        fail(
          label,
          `"${verb}" needs bounded breathing room as the pane grows: ${tracks.join(', ')}`,
        );
    }
    for (const verb of Object.keys(wide.data))
      if (Math.abs(widest.data[verb] - wide.data[verb]) > 1)
        fail(label, `"${verb}" continues to stretch after its breathing room reaches the cap`);
    if (
      wide.names.length !== (grouped ? 2 : 1) ||
      wide.names.some((width, i) => !(width > medium.names[i] + 1))
    )
      fail(label, `not every identity column grew: ${medium.names} to ${wide.names}`);
    const rounded = (widths) => widths.map(Math.round).join('/');
    report.notes.push(
      `${label}: panes ${rounded(sizes.map((at) => at.viewport))} px; short tracks ${rounded(sizes.map((at) => at.data.get))} px; names ${rounded(medium.names)} to ${rounded(wide.names)} px; wide get/list/deletecollection ${rounded([wide.data.get, wide.data.list, wide.data.deletecollection])} px`,
    );
  }
  const scope = page.locator('[data-example="Matrix/Expanded"] [data-ov-part="corner-control"]');
  const inBand = await scope.evaluate((control) => {
    const corner = control.closest('th');
    const rect = corner.getBoundingClientRect();
    const inside = control.getBoundingClientRect();
    const style = getComputedStyle(corner);
    return (
      corner.cellIndex === 0 &&
      inside.left >= rect.left + 4 &&
      inside.top >= rect.top + 3 &&
      inside.bottom <= rect.bottom - 3 &&
      style.backgroundColor ===
        getComputedStyle(corner.parentElement.lastElementChild).backgroundColor &&
      parseFloat(style.borderBottomWidth) >= 1
    );
  });
  if (!inBand)
    fail(where, 'Matrix: the scope is not inset in a continuous header band at its leading edge');
  const list = page.locator('[data-example="Matrix/ScrollableGroups"] [data-ov-windowed]');
  // No disclosure or parent rerender first: the initial viewport must already observe this scroll element.
  await list.evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await list.getByRole('rowheader', { name: 'Source 180' }).waitFor({ timeout: 3000 });
  await matrixWindowTracks(page, list, where);
  await list.evaluate((el) => {
    el.scrollTop = 0;
  });
  const toggle = list.getByRole('button', { name: 'Collection 1' });
  await toggle.focus();
  await page.keyboard.press('Space');
  if (
    (await toggle.getAttribute('aria-expanded')) !== 'false' ||
    (await list.getByRole('rowheader', { name: 'Source 1', exact: true }).count())
  )
    fail(where, 'Matrix: Space did not fold the focused group');
  await page.keyboard.press('Enter');
  if ((await toggle.getAttribute('aria-expanded')) !== 'true')
    fail(where, 'Matrix: Enter did not reopen the same group');
  await list.evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await list.getByRole('rowheader', { name: 'Source 180' }).waitFor({ timeout: 3000 });
  const tail = await list.evaluate((el) => ({
    offset: el.scrollTop,
    mounted: el.querySelectorAll('tr[data-ov-part="row"]').length,
    headerOffset:
      el.querySelector('thead th').getBoundingClientRect().top -
      (el.getBoundingClientRect().top + el.clientTop),
  }));
  if (!(tail.offset > 0 && tail.mounted < 32 && Math.abs(tail.headerOffset) <= 1))
    fail(
      where,
      `Matrix: last row should be in a bounded window under its sticky header: ${JSON.stringify(tail)}`,
    );
  const tailToggle = list.getByRole('button', { name: 'Collection 6' });
  await tailToggle.focus();
  await page.keyboard.press('Space');
  const foldedInView = await tailToggle.evaluate((button) => {
    const frame = button.closest('[data-ov-windowed]').getBoundingClientRect();
    const rect = button.getBoundingClientRect();
    return (
      button === document.activeElement &&
      button.getAttribute('aria-expanded') === 'false' &&
      rect.top >= frame.top &&
      rect.bottom <= frame.bottom + 1
    );
  });
  if (!foldedInView)
    fail(where, 'Matrix: collapsing a sticky tail group lost the visible keyboard focus');
  const active = list.getByRole('radio', { name: 'Active' });
  await active.focus();
  const priorOffset = await list.evaluate((el) => el.scrollTop);
  await page.keyboard.press('Space');
  await list.getByRole('rowheader', { name: 'Source 1', exact: true }).waitFor({ timeout: 3000 });
  if (
    !(priorOffset > 0) ||
    (await list.evaluate((el) => el.scrollTop !== 0)) ||
    !(await active.evaluate((option) => option === document.activeElement))
  )
    fail(
      where,
      'Matrix: an accepted scope did not return to the first row with its control still focused',
    );
  report.notes.push(
    `${where} Matrix/ScrollableGroups: ${tail.mounted} of 180 rows mounted at the tail; first scroll, keyboard group toggle, sticky header and focused scope reset checked`,
  );
  await page
    .getByRole('radiogroup', { name: 'Activity preview' })
    .getByRole('radio', { checked: true })
    .focus();
  await matrixFramePaint(list, false, where);
  await page.keyboard.press('Tab');
  await matrixFramePaint(list, true, where);
  await matrixFillHeight(page, where);
  if (errors.length) fail(where, `matrix page errors: ${errors.join(' | ')}`);
  await context.close();
}

// Container views v2: the Timeline's caption and windows, LevelMeter, PathTree, Matrix and SensitiveValue. jsdom has no layout, so what these parts promise in
// pixels is read here, on the parts page: boxes that tile, centres that agree, edges that meet, words on one baseline, and a button that stays where the pointer found it.
async function containerPartsV2(page, url, where) {
  await awaitFonts(page);
  const read = await page.evaluate(() => {
    const rect = (el) => {
      const b = el.getBoundingClientRect();
      return {
        left: b.left,
        right: b.right,
        top: b.top,
        bottom: b.bottom,
        width: b.width,
        height: b.height,
      };
    };
    const within = (name, selector) => [
      ...document.querySelectorAll(`[data-example="${name}"] ${selector}`),
    ];
    const among = (prefix, selector) => [
      ...document.querySelectorAll(`[data-example^="${prefix}"] ${selector}`),
    ];
    // Where the first line of the first words of an element stands: a box of no size placed before them has its bottom on the baseline.
    const baselineOf = (el) => {
      const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
      let text = walker.nextNode();
      while (text !== null && (text.nodeValue ?? '').trim() === '') text = walker.nextNode();
      if (text === null || text.parentNode === null) return undefined;
      const marker = document.createElement('span');
      marker.style.cssText = 'display:inline-block;width:0;height:0';
      text.parentNode.insertBefore(marker, text);
      const bottom = marker.getBoundingClientRect().bottom;
      marker.remove();
      return bottom;
    };
    const custom = (el, name) => parseFloat(el.style.getPropertyValue(name));

    const windows = within('Timeline/Windows', '[data-ov-part="row"]').map((row) => ({
      id: row.getAttribute('data-ov-row'),
      row: rect(row),
      capped: [...row.querySelectorAll('[data-ov-capped]')].map((span) => ({
        cap: span.getAttribute('data-ov-capped'),
        box: rect(span),
      })),
      ends: [...row.querySelectorAll('[data-ov-edge="end"]')].map((mark) => rect(mark)),
      boxes: [...row.querySelectorAll('[data-ov-part="span"]')].map((span) => rect(span)),
    }));
    const captions = ['Timeline/Windows', 'Timeline/SeveralAxes'].flatMap((name) =>
      within(name, '[data-ov-part="timeline"]').map((timeline) => {
        const caption = timeline.querySelector('[data-ov-part="caption"]');
        const tick = timeline.querySelector('[data-ov-part="tick"]');
        const label = timeline.querySelector('[data-ov-part="row"] [data-ov-part="label"]');
        const style = caption === null ? null : getComputedStyle(caption);
        return {
          name,
          caption: caption === null ? null : rect(caption),
          tick: tick === null ? null : rect(tick),
          label: label === null ? null : rect(label),
          captionBaseline: caption === null ? undefined : baselineOf(caption),
          tickBaseline: tick === null ? undefined : baselineOf(tick),
          size: style === null ? undefined : style.fontSize,
          weight: style === null ? undefined : style.fontWeight,
        };
      }),
    );

    const meters = among('LevelMeter/', '[data-ov-part="level-meter"]').map((meter) => ({
      example: meter.closest('[data-example]').getAttribute('data-example'),
      pips: [...meter.querySelectorAll('[data-ov-part="pip"]')].map((pip) => rect(pip)),
      colors: [...meter.querySelectorAll('[data-ov-part="pip"]')].map(
        (pip) => getComputedStyle(pip).backgroundColor,
      ),
      caption: rect(meter.querySelector('[data-ov-part="caption"]')),
    }));

    const trees = among('PathTree/', '[data-ov-part="path-tree"]').map((tree) => ({
      example: tree.closest('[data-example]').getAttribute('data-example'),
      rows: [...tree.querySelectorAll('[data-ov-part="row"]')].map((row) => {
        const label = row.querySelector('[data-ov-part="label"]');
        const type = row.querySelector('[data-ov-part="type"]');
        return {
          box: rect(row),
          depth: custom(row.closest('[data-ov-part="item"]'), '--_depth'),
          label: rect(label),
          type: type === null ? null : rect(type),
          cells: [...row.querySelectorAll('[data-ov-part="cell"]')].map((cell) => ({
            column: cell.getAttribute('data-ov-column'),
            box: rect(cell),
            baseline: baselineOf(cell),
          })),
          labelBaseline: baselineOf(label),
        };
      }),
    }));

    const matrices = among('Matrix/', '[data-ov-part="matrix"]').map((region) => {
      const table = region.querySelector('table');
      const head = [...table.querySelectorAll('thead [data-ov-part="column"]')];
      const expanded = region.getAttribute('data-ov-layout') === 'expanded';
      const scope = region.querySelector('[data-ov-part="corner-control"] [role="radiogroup"]');
      const unavailable = table.querySelector('td[data-ov-state="not-applicable"]');
      const dash = [...table.querySelectorAll('td')].find((td) => td.textContent === '—');
      const paint = (cell) =>
        [getComputedStyle(cell).backgroundColor, getComputedStyle(cell).backgroundImage].join(' ');
      return {
        example: region.closest('[data-example]').getAttribute('data-example'),
        frame: rect(region.parentElement),
        region: rect(region),
        table: rect(table),
        scrolls: region.scrollWidth > region.clientWidth + 1,
        upright: table.getAttribute('data-ov-vertical') === 'true',
        startAligned:
          region.closest('[data-ov-mark-align="start"]') !== null ||
          region.querySelector('[data-ov-mark-align="start"]') !== null,
        scope:
          scope === null
            ? null
            : {
                box: rect(scope),
                corner: rect(scope.closest('th')),
                options: [...scope.querySelectorAll('[role="radio"]')].map(rect),
              },
        distinguishesUnavailable:
          unavailable !== null && dash !== undefined && paint(unavailable) !== paint(dash),
        rows: [...table.querySelectorAll('tr[data-ov-part="row"]:has(th[scope="row"])')].map(
          (tr) => {
            const target = tr.querySelector('[scope="row"]');
            const group = tr.querySelector('[scope="rowgroup"]');
            const divider = (el) => parseFloat(getComputedStyle(el).borderBlockEndWidth);
            return {
              box: rect(tr),
              target: rect(target),
              targetLine: divider(target),
              cellsLined: [...tr.querySelectorAll('td')].every((td) => divider(td) > 0),
              withinGroup:
                tr.parentElement.hasAttribute('data-ov-group') && tr.nextElementSibling !== null,
              group: group && { box: rect(group), span: group.rowSpan, line: divider(group) },
            };
          },
        ),
        cells: [...table.querySelectorAll('td[data-ov-part="cell"]')].map((td) => ({
          cell: rect(td),
          content: td.firstElementChild === null ? null : rect(td.firstElementChild),
        })),
        headings: head.map((th) => {
          const piece = (part) =>
            th.querySelector(`[data-ov-part="${part}"]`) === null
              ? null
              : rect(th.querySelector(`[data-ov-part="${part}"]`));
          // The middle cut of the name, when the kit drew the name with it: the root, its two halves (the start gives way, the end stays) and whether the start is cut.
          const root = th.querySelector('[data-ov-part="heading-text"] [data-ov-clip]');
          const [start, end] = root === null ? [] : [...root.querySelectorAll('[data-ov-text]')];
          const cut =
            root === null
              ? null
              : {
                  shape: root.getAttribute('data-ov-shape'),
                  full: root.getAttribute('data-ov-full'),
                  root: rect(root),
                  scrolls: root.scrollHeight > root.clientHeight + 1,
                  start:
                    start === undefined
                      ? null
                      : {
                          box: rect(start),
                          text: start.getAttribute('data-ov-text'),
                          cut: start.scrollHeight > start.clientHeight + 1,
                          overflow: getComputedStyle(start).textOverflow,
                        },
                  end:
                    end === undefined
                      ? null
                      : { box: rect(end), text: end.getAttribute('data-ov-text') },
                };
          // Measure the first and last letters as actually drawn, including long names that would turn upright by default.
          let advance = null;
          if (expanded) {
            const node = document
              .createTreeWalker(
                th.querySelector('[data-ov-part="heading-text"]'),
                NodeFilter.SHOW_TEXT,
              )
              .nextNode();
            if (node !== null && node.length > 1) {
              const range = document.createRange();
              const letter = (at) => {
                range.setStart(node, at);
                range.setEnd(node, at + 1);
                return range.getBoundingClientRect();
              };
              const first = letter(0);
              const last = letter(node.length - 1);
              advance = {
                x: (last.left + last.right - first.left - first.right) / 2,
                y: (last.top + last.bottom - first.top - first.bottom) / 2,
              };
            }
          }
          return {
            cell: rect(th),
            label: th.textContent,
            heading: piece('heading'),
            glyph: piece('glyph'),
            text: piece('heading-text'),
            link: piece('link'),
            cut,
            advance,
          };
        }),
      };
    });

    return { windows, captions, meters, trees, matrices };
  });

  const near = (a, b, within) => Math.abs(a - b) <= within;
  const centre = (box, axis) =>
    axis === 'x' ? (box.left + box.right) / 2 : (box.top + box.bottom) / 2;

  // Timeline: a window is on the line of the row, a mark at its end caps it, a caption is on the line of the ticks.
  if (read.windows.length === 0) fail(where, 'Timeline/Windows: no row');
  for (const row of read.windows) {
    for (const { cap, box } of row.capped) {
      const [mark] = row.ends;
      if (mark === undefined) {
        fail(where, `Timeline/Windows ${row.id}: a capped window has no mark at its end`);
        continue;
      }
      if (!near(centre(mark, 'y'), box.top + 3.5, 1))
        fail(
          where,
          `Timeline/Windows ${row.id}: the cap is centred at ${centre(mark, 'y')}, the line of the window is at ${box.top + 3.5}`,
        );
      const half = cap === 'glyph' ? 6 : 5;
      if (!near(box.right, centre(mark, 'x') - half, 1))
        fail(
          where,
          `Timeline/Windows ${row.id}: the line ends at ${box.right}, the cap starts at ${centre(mark, 'x') - half}`,
        );
    }
    const [first, ...others] = row.boxes;
    if (first !== undefined)
      for (const box of others)
        if (!near(box.top, first.top, 0.5) || !near(box.height, first.height, 0.5))
          fail(
            where,
            `Timeline/Windows ${row.id}: the spans of a row are not as high as one another, ${JSON.stringify(first)} and ${JSON.stringify(box)}`,
          );
  }
  if (!read.windows.some((row) => row.capped.length > 0))
    fail(where, 'Timeline/Windows: no capped window: the check of a cap proves nothing');

  if (read.captions.length === 0) fail(where, 'Timeline: no caption on the parts page');
  for (const entry of read.captions) {
    if (entry.caption === null || entry.tick === null || entry.label === null) {
      fail(where, `${entry.name}: a timeline without a caption, a tick or a label`);
      continue;
    }
    if (!near(entry.caption.top, entry.tick.top, 0.5))
      fail(
        where,
        `${entry.name}: the caption is at ${entry.caption.top}, the ticks at ${entry.tick.top}`,
      );
    if (!near(entry.captionBaseline, entry.tickBaseline, 0.1))
      fail(
        where,
        `${entry.name}: the caption's baseline is ${entry.captionBaseline}, the ticks' ${entry.tickBaseline}`,
      );
    if (!near(entry.caption.left, entry.label.left, 0.5))
      fail(
        where,
        `${entry.name}: the caption starts at ${entry.caption.left}, the labels at ${entry.label.left}`,
      );
    if (entry.caption.right > entry.label.right + 0.5)
      fail(
        where,
        `${entry.name}: the caption ends at ${entry.caption.right}, past the label column's ${entry.label.right}`,
      );
    if (entry.size !== '12px' || entry.weight !== '600')
      fail(
        where,
        `${entry.name}: the caption is ${entry.size} at weight ${entry.weight}, expected 12px at 600`,
      );
  }

  // LevelMeter: 8 px pips, 2 px apart, on one line, the caption 8 px after them and centred on them; the filled ones are painted, the empty ones are not.
  if (read.meters.length === 0) fail(where, 'LevelMeter: no meter on the parts page');
  for (const meter of read.meters) {
    const [first, ...others] = meter.pips;
    if (first === undefined) {
      fail(where, `${meter.example}: a meter without a pip`);
      continue;
    }
    for (const pip of meter.pips)
      if (!near(pip.width, 8, 0.5) || !near(pip.height, 8, 0.5))
        fail(where, `${meter.example}: a pip is ${pip.width} x ${pip.height}, expected 8 x 8`);
    others.forEach((pip, index) => {
      const before = meter.pips[index];
      if (!near(pip.top, first.top, 0.5))
        fail(where, `${meter.example}: the pips are not on one line`);
      if (before !== undefined && !near(pip.left - before.right, 2, 0.5))
        fail(where, `${meter.example}: pips are ${pip.left - before.right} px apart, expected 2`);
    });
    const last = meter.pips.at(-1);
    if (!near(meter.caption.left - last.right, 8, 0.5))
      fail(
        where,
        `${meter.example}: the caption starts ${meter.caption.left - last.right} px after the pips, expected 8`,
      );
    if (!near(centre(meter.caption, 'y'), centre(first, 'y'), 1))
      fail(
        where,
        `${meter.example}: the caption is centred at ${centre(meter.caption, 'y')}, the pips at ${centre(first, 'y')}`,
      );
  }
  const filledLevel = read.meters.find((meter) => meter.example === 'LevelMeter/Default');
  if (filledLevel === undefined || filledLevel.colors.length < 3)
    fail(where, 'LevelMeter/Default: no meter with at least three pips');
  else if (
    filledLevel.colors[0] === filledLevel.colors.at(-1) ||
    filledLevel.colors[0] !== filledLevel.colors[1]
  )
    fail(
      where,
      `LevelMeter/Default: the pips are painted ${filledLevel.colors.join(' | ')}: the filled ones must differ from the empty ones`,
    );
  const rowsOfMeters = read.meters.filter((meter) => meter.example === 'LevelMeter/InRows');
  if (rowsOfMeters.length < 2) fail(where, 'LevelMeter/InRows: expected two or more meters');
  else if (
    rowsOfMeters.some((meter) => !near(meter.pips[0].left, rowsOfMeters[0].pips[0].left, 0.5))
  )
    fail(where, 'LevelMeter/InRows: the pips of the rows do not start at one place');

  // PathTree: a line for each segment (rows that tile), the name first and the type after it, cells that line up in their columns whatever the depth, words on one baseline.
  if (read.trees.length === 0) fail(where, 'PathTree: no tree on the parts page');
  for (const tree of read.trees) {
    const stacked = tree.example === 'PathTree/Narrow' || tree.example === 'PathTree/LongNames';
    const lefts = new Map();
    tree.rows.forEach((row, index) => {
      const at = `${tree.example} row ${index}`;
      if (!stacked && !near(row.box.height, 24, 0.5))
        fail(where, `${at}: ${row.box.height} px high, expected the 24 px of a row`);
      const above = tree.rows[index - 1];
      if (!stacked && above !== undefined && !near(row.box.top, above.box.bottom, 0.5))
        fail(
          where,
          `${at}: starts at ${row.box.top}, the row above ends at ${above.box.bottom}: the guides are not one line`,
        );
      const wanted = row.box.left + 8 + 20 * row.depth + 16 + 4;
      if (
        row.type !== null &&
        row.type.top < row.label.bottom - 0.5 &&
        row.type.left < row.label.right - 0.5
      )
        fail(
          where,
          `${at}: the type starts at ${row.type.left}, before the name ends at ${row.label.right}`,
        );
      for (const cell of row.cells) {
        if (!stacked) {
          if (!lefts.has(cell.column)) lefts.set(cell.column, []);
          lefts.get(cell.column).push(cell.box.left);
          if (cell.baseline !== undefined && !near(cell.baseline, row.labelBaseline, 1))
            fail(
              where,
              `${at}: the name's baseline is ${row.labelBaseline}, the cell ${cell.column}'s ${cell.baseline}`,
            );
          if (cell.box.top < row.box.top - 0.5 || cell.box.bottom > row.box.bottom + 0.5)
            fail(
              where,
              `${at}: the cell ${cell.column} (${cell.box.top} to ${cell.box.bottom}) is not inside its line (${row.box.top} to ${row.box.bottom})`,
            );
        }
        if (row.label.right > cell.box.left + 0.5 && !stacked)
          fail(
            where,
            `${at}: the name (to ${row.label.right}) runs into the cell ${cell.column} (from ${cell.box.left})`,
          );
      }
    });
    for (const [column, xs] of lefts)
      if (xs.some((x) => !near(x, xs[0], 0.5)))
        fail(
          where,
          `${tree.example}: the cells of column ${column} start at ${xs.join(', ')}: they do not line up`,
        );
    if (tree.example === 'PathTree/Default' && lefts.size !== 4)
      fail(where, `PathTree/Default: ${lefts.size} columns of cells, expected 4`);
  }
  if (!read.trees.some((tree) => tree.rows.some((row) => row.depth >= 3)))
    fail(where, 'PathTree: no row at depth 3 on the parts page');

  // Matrix: marks centred in their cells, names centred over their columns, rows as high as a row, content-sized, and the row names kept in view.
  if (read.matrices.length === 0) fail(where, 'Matrix: no matrix on the parts page');
  for (const matrix of read.matrices) {
    for (const { box, group, target, withinGroup, cellsLined, targetLine } of matrix.rows) {
      if (!near(box.height, 24, 0.5))
        fail(where, `${matrix.example}: a row is ${box.height} px high, expected 24`);
      if (!near(target.left, matrix.rows[0].target.left, 1))
        fail(where, `${matrix.example}: target columns are not aligned`);
      if (!cellsLined || (targetLine === 0) !== withinGroup)
        fail(where, `${matrix.example}: missing grid divider or incorrect divider within a group`);
      if (group !== null && (!near(group.box.height, group.span * 24, 1) || group.line === 0))
        fail(where, `${matrix.example}: a group cell doesn't span its rows with a final divider`);
    }
    // With `markAlign="start"` marks and names begin at one side of their column: near its start, past a gutter of 16 px at most.
    const atStart = (inner, cell) => inner.left - cell.left >= -0.5 && inner.left - cell.left <= 16;
    if (matrix.startAligned) {
      for (const { cell, content } of matrix.cells)
        if (content !== null && !atStart(content, cell))
          fail(
            where,
            `${matrix.example}: a mark starts ${content.left - cell.left} px into its cell, expected it at the start`,
          );
      if (!matrix.upright)
        for (const { cell, heading } of matrix.headings)
          if (heading !== null && !atStart(heading, cell))
            fail(
              where,
              `${matrix.example}: a column name starts ${heading.left - cell.left} px into its column, expected it at the start`,
            );
    }
    for (const { cell, content } of matrix.startAligned ? [] : matrix.cells)
      if (content !== null && !near(centre(content, 'x'), centre(cell, 'x'), 1))
        fail(
          where,
          `${matrix.example}: a mark is centred at ${centre(content, 'x')}, its cell at ${centre(cell, 'x')}`,
        );
    if (!matrix.upright && !matrix.startAligned)
      for (const { cell, heading } of matrix.headings)
        if (heading !== null && !near(centre(heading, 'x'), centre(cell, 'x'), 1))
          fail(
            where,
            `${matrix.example}: a column name is centred at ${centre(heading, 'x')}, its column at ${centre(cell, 'x')}`,
          );
    if (matrix.upright)
      for (const { cell, label, heading, glyph, text, link, cut } of matrix.headings) {
        if (heading === null || text === null) continue;
        if (!(text.height > text.width))
          fail(
            where,
            `${matrix.example}: an upright column name is ${text.width} x ${text.height}`,
          );
        if (text.height > 161)
          fail(
            where,
            `${matrix.example}: an upright column name is ${text.height} px high, past its 160`,
          );
        if (cell.width < 31.5)
          fail(
            where,
            `${matrix.example}: a column head is ${cell.width} px wide, under the 32 that a glyph with air makes`,
          );
        if (glyph !== null) {
          if (!near(centre(glyph, 'x'), centre(text, 'x'), 0.75))
            fail(
              where,
              `${matrix.example}: the glyph is centred at ${centre(glyph, 'x')}, the text of the name at ${centre(text, 'x')}: they are not on one axis`,
            );
          if (!near(glyph.top - text.bottom, 8, 1))
            fail(
              where,
              `${matrix.example}: the glyph is ${glyph.top - text.bottom} px under the text, expected 8`,
            );
          if (!near(glyph.bottom, cell.bottom - 4, 1.5))
            fail(
              where,
              `${matrix.example}: the glyph ends at ${glyph.bottom}, its cell's padding at ${cell.bottom - 4}`,
            );
        } else if (!near(text.bottom, cell.bottom - 4, 1.5))
          fail(
            where,
            `${matrix.example}: an upright column name ends at ${text.bottom}, its cell's padding at ${cell.bottom - 4}`,
          );
        // The name is cut in the middle, not at its end: the end of a long name is drawn whole (inside the box that is shown), after the start, which gives way with an ellipsis. A link is as long as its name's box and no longer.
        if (cut === null)
          fail(
            where,
            `${matrix.example}: the upright name ${label} is not drawn with the middle cut: a name that is too long would lose its end`,
          );
        else if (cut.shape === 'split') {
          const at = `${matrix.example}: ${label}`;
          if (cut.full !== label) fail(where, `${at}: the cut says ${cut.full} as the whole name`);
          if (cut.start === null || cut.end === null)
            fail(where, `${at}: the cut has no start or no end`);
          else {
            if (!label.endsWith(cut.end.text) || Array.from(cut.end.text).length < 6)
              fail(
                where,
                `${at}: the end that stays is "${cut.end.text}", expected the last six characters or more`,
              );
            // A name that fits is its own text, and its halves are not drawn.
            if (cut.scrolls) {
              if (
                cut.end.box.top < cut.root.top - 0.5 ||
                cut.end.box.bottom > cut.root.bottom + 0.5 ||
                cut.end.box.top < text.top - 0.5 ||
                cut.end.box.bottom > text.bottom + 0.5
              )
                fail(
                  where,
                  `${at}: the end (${cut.end.box.top} to ${cut.end.box.bottom}) is cut off, the name's box is ${text.top} to ${text.bottom}`,
                );
              if (cut.end.box.bottom > cut.start.box.top + 0.75)
                fail(
                  where,
                  `${at}: the end is not above the start: the name does not read from the bottom up, start first`,
                );
            }

            if (cut.scrolls) {
              if (!cut.start.cut || cut.start.overflow !== 'ellipsis')
                fail(
                  where,
                  `${at}: the name is cut but its start is not cut with an ellipsis (${cut.start.overflow}, cut ${cut.start.cut})`,
                );
              if (cut.root.height < 159)
                fail(
                  where,
                  `${at}: the cut name is ${cut.root.height} px high: it leaves room unused under its 160`,
                );
              if (cut.start.box.height < 12)
                fail(
                  where,
                  `${at}: only ${cut.start.box.height} px of the start of the name stays`,
                );
            }
          }
        }
        if (link !== null && (link.height > text.height + 1 || link.top < text.top - 1))
          fail(
            where,
            `${matrix.example}: the link of ${label} is ${link.top} to ${link.bottom}, longer than the name's box ${text.top} to ${text.bottom}`,
          );
      }
    if (matrix.upright && /^Matrix\/Upright(Siblings|Links)$/u.test(matrix.example)) {
      const ends = matrix.headings.map(({ cut }) => cut?.end?.text);
      if (!matrix.headings.every(({ cut }) => cut !== null && cut.scrolls))
        fail(
          where,
          `${matrix.example}: the names are not all cut: the check that their ends tell them apart proves nothing`,
        );
      if (new Set(ends).size !== ends.length || ends.includes(undefined))
        fail(
          where,
          `${matrix.example}: the ends of the names that stay are ${ends.join(', ')}: they do not tell the columns apart`,
        );
    }
    if (
      matrix.example === 'Matrix/Expanded' ||
      matrix.example === 'Matrix/ExpandedWide' ||
      matrix.example === 'Matrix/ContentColumns'
    ) {
      if (!near(matrix.region.width, matrix.frame.width, 1))
        fail(where, `${matrix.example}: the region does not fill its frame`);
      for (const { cell, label, text, advance } of matrix.headings) {
        if (advance === null || advance.x <= 0 || !near(advance.y, 0, 0.5))
          fail(where, `${matrix.example}: "${label}" does not read horizontally`);
        if (
          text === null ||
          text.left < cell.left - 1 ||
          text.right > cell.right + 1 ||
          text.top < cell.top - 1 ||
          text.bottom > cell.bottom + 1
        )
          fail(where, `${matrix.example}: "${label}" is not wholly over its own column`);
      }
      if (matrix.example === 'Matrix/Expanded') {
        if (matrix.scrolls || !near(matrix.table.width, matrix.region.width, 1))
          fail(where, `${matrix.example}: the table should fill the region without scrolling`);
        if (!matrix.rows.some((row) => row.withinGroup))
          fail(where, `${matrix.example}: no multi-row group exercises the row dividers`);
        if (matrix.headings.some(({ cell }) => cell.height > 42))
          fail(
            where,
            `${matrix.example}: the scoped header is taller than one inset line of controls`,
          );
        if (!matrix.distinguishesUnavailable)
          fail(
            where,
            `${matrix.example}: an impossible relation has the same fill as an unmarked one`,
          );
        const scope = matrix.scope;
        if (
          scope === null ||
          scope.options.length !== 2 ||
          scope.options.some(
            (box) =>
              box.left < Math.max(scope.box.left, scope.corner.left) - 1 ||
              box.right > Math.min(scope.box.right, scope.corner.right) + 1 ||
              box.top < scope.corner.top - 1 ||
              box.bottom > scope.corner.bottom + 1,
          )
        )
          fail(where, `${matrix.example}: the scope choices do not fit inside the corner`);
      }
    }
    if (
      matrix.example === 'Matrix/Default' &&
      (!near(matrix.region.width, matrix.table.width, 1) || matrix.scrolls)
    )
      fail(
        where,
        `${matrix.example}: the region is ${matrix.region.width} wide, its table ${matrix.table.width}, and it ${matrix.scrolls ? 'scrolls' : 'does not scroll'}: a matrix is as wide as its content`,
      );
  }
  // Opening, reading and dismissing one mark must not move a single row or column. On the Matrix part alone: on the whole parts page one move of the pointer takes seconds of an engine's time (WebKit on Linux).
  const alone = await page.context().newPage();
  alone.on('pageerror', (error) => fail(where, `Matrix page error: ${error.message}`));
  await alone.goto(`${url}&part=Matrix`, { waitUntil: 'load' });
  await awaitFonts(alone);
  const example = alone.locator('[data-example="Matrix/Expanded"]');
  const trigger = example.locator('[data-ov-detail-trigger]');
  await trigger.scrollIntoViewIfNeeded();
  const layout = () =>
    example
      .locator('table')
      .evaluate((table) =>
        [...table.querySelectorAll('tr,th,td')]
          .map((el) => [el.offsetLeft, el.offsetTop, el.offsetWidth, el.offsetHeight].join(':'))
          .join(';'),
      );
  const closed = await layout();
  await trigger.hover();
  const popup = example.getByRole('dialog', { name: 'Profiles' });
  await popup.hover({ timeout: 3000 }).catch(async (error) => {
    console.log(
      `Matrix/Expanded on failure: ${JSON.stringify(await alone.evaluate(() => [...document.querySelectorAll('[data-example="Matrix/Expanded"] :is([data-ov-detail-trigger], [role="dialog"])')].map((el) => ({ what: el.getAttribute('role') ?? 'trigger', hovered: el.matches(':hover'), box: el.getBoundingClientRect().toJSON() }))).catch(() => 'page gone'))}`,
    );
    throw error;
  });
  if ((await layout()) !== closed)
    fail(where, 'Matrix/Expanded: previewing a mark moved the table');
  await alone.keyboard.press('Escape');
  await popup.waitFor({ state: 'hidden', timeout: 3000 });
  if ((await layout()) !== closed)
    fail(where, 'Matrix/Expanded: closing the preview moved the table');
  await alone.close();

  for (const example of ['Matrix/Wide', 'Matrix/ExpandedWide']) {
    const wide = read.matrices.find((matrix) => matrix.example === example);
    if (!wide?.scrolls) {
      fail(
        where,
        `${example}: the matrix does not scroll: the check of its pinned names proves nothing`,
      );
      continue;
    }
    const kept = await page.evaluate((name) => {
      const region = document.querySelector(`[data-example="${name}"] [data-ov-part="matrix"]`);
      region.scrollLeft = region.scrollWidth;
      const left = region.getBoundingClientRect().left;
      const first = region.querySelector('[data-ov-part="row-header"]').getBoundingClientRect();
      const corner = region.querySelector('[data-ov-part="corner"]').getBoundingClientRect();
      const last = region
        .querySelector('tbody tr:first-child td:last-child')
        .getBoundingClientRect();
      const text = region
        .querySelector('thead th:last-child [data-ov-part="heading-text"]')
        .getBoundingClientRect();
      const result = {
        left,
        first: first.left,
        corner: corner.left,
        edge: region.getBoundingClientRect().right,
        last: last.right,
        pinnedEnd: first.right,
        textStart: text.left,
        textEnd: text.right,
        scrolled: region.scrollLeft,
      };
      region.scrollLeft = 0;
      return result;
    }, example);
    if (kept.scrolled === 0) fail(where, `${example}: the region would not scroll`);
    if (!near(kept.first, kept.left, 1) || !near(kept.corner, kept.left, 1))
      fail(where, `${example}: the row names and corner did not stay at the start edge`);
    if (
      kept.last > kept.edge + 1 ||
      kept.textEnd > kept.edge + 1 ||
      kept.textStart < kept.pinnedEnd - 1
    )
      fail(where, `${example}: the last column is not fully in view when scrolled to the end`);
  }

  // SensitiveValue: the button leads and stays where it was when the value is shown; the value stays in its place; one row is one row high.
  const spots = async (example) => {
    const root = page
      .locator(`[data-example="${example}"] [data-ov-part="sensitive-value"]`)
      .first();
    const toggle = root.getByRole('button').first();
    const box = async (locator) => {
      const b = await locator.boundingBox();
      return b === null
        ? undefined
        : {
            left: b.x,
            right: b.x + b.width,
            top: b.y,
            bottom: b.y + b.height,
            width: b.width,
            height: b.height,
          };
    };
    await toggle.scrollIntoViewIfNeeded();
    const before = { root: await box(root), toggle: await box(toggle) };
    await toggle.click();
    await page
      .locator(
        `[data-example="${example}"] [data-ov-part="sensitive-value"][data-ov-state="revealed"]`,
      )
      .first()
      .waitFor({ timeout: 4000 });
    const field = root.getByRole('textbox').first();
    const stage = page.locator(`[data-example="${example}"]`).first();
    const after = {
      root: await box(root),
      toggle: await box(toggle),
      field: await box(field),
      stage: await box(stage),
    };
    const scroll = await field.evaluate((el) => ({
      scrolls: el.scrollHeight > el.clientHeight + 1,
    }));
    await toggle.click();
    return { before, after, scroll };
  };
  const covered = await page.evaluate(() => {
    const rect = (el) => {
      const b = el.getBoundingClientRect();
      return {
        left: b.left,
        right: b.right,
        top: b.top,
        bottom: b.bottom,
        width: b.width,
        height: b.height,
      };
    };
    const root = document.querySelector(
      '[data-example="SensitiveValue/Default"] [data-ov-part="sensitive-value"]',
    );
    const baselineOf = (el) => {
      const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
      const text = walker.nextNode();
      const marker = document.createElement('span');
      marker.style.cssText = 'display:inline-block;width:0;height:0';
      text.parentNode.insertBefore(marker, text);
      const bottom = marker.getBoundingClientRect().bottom;
      marker.remove();
      return bottom;
    };
    return {
      root: rect(root),
      toggle: rect(root.querySelector('button')),
      mask: baselineOf(root.querySelector('[data-ov-part="mask"]')),
      size: baselineOf(root.querySelector('[data-ov-part="size"]')),
    };
  });
  if (!near(covered.toggle.left, covered.root.left, 0.5))
    fail(
      where,
      `SensitiveValue/Default: the button is at ${covered.toggle.left}, the part starts at ${covered.root.left}: the button must lead`,
    );
  if (!near(covered.root.height, 24, 0.5) || !near(covered.toggle.height, 24, 0.5))
    fail(
      where,
      `SensitiveValue/Default: the part is ${covered.root.height} px high and its button ${covered.toggle.height}, expected 24`,
    );
  if (!near(covered.mask, covered.size, 0.1))
    fail(
      where,
      `SensitiveValue/Default: the mask's baseline is ${covered.mask}, the size's ${covered.size}`,
    );
  for (const example of [
    'SensitiveValue/Default',
    'SensitiveValue/Document',
    'SensitiveValue/InRows',
  ]) {
    const { before, after, scroll } = await spots(example);
    if (
      before.toggle === undefined ||
      after.toggle === undefined ||
      after.field === undefined ||
      after.stage === undefined
    ) {
      fail(where, `${example}: no button, field or stage`);
      continue;
    }
    // The part's place in the page may move (a figure centres what it holds, and the value is taller); where the button stands in the part may not.
    const was = {
      left: before.toggle.left - before.root.left,
      top: before.toggle.top - before.root.top,
    };
    const now = {
      left: after.toggle.left - after.root.left,
      top: after.toggle.top - after.root.top,
    };
    if (!near(now.left, was.left, 0.5) || !near(now.top, was.top, 0.5))
      fail(
        where,
        `${example}: the button stood ${was.left},${was.top} from the part's corner and stands ${now.left},${now.top} when the value is shown`,
      );
    if (!near(now.left, 0, 0.5) || !near(now.top, 0, 0.5))
      fail(
        where,
        `${example}: the button is ${now.left},${now.top} from the part's corner, expected the corner (it leads, at the top)`,
      );
    if (after.field.right > after.stage.right + 0.5)
      fail(
        where,
        `${example}: the value ends at ${after.field.right}, past its place's ${after.stage.right}`,
      );
    if (example === 'SensitiveValue/Document') {
      if (!scroll.scrolls) fail(where, `${example}: a value of many lines does not scroll`);
      if (after.field.height > 121)
        fail(where, `${example}: the value is ${after.field.height} px high, past its 7 lines`);
    } else if (!near(after.field.height, 24, 0.5) && example === 'SensitiveValue/Default')
      fail(where, `${example}: a value of one line is ${after.field.height} px high, expected 24`);
  }
}

// Container views round 2: the count box is one size, one paint and on the line of its words wherever it stands; the heading lane of a section holds a search and a filter on its line and wraps them under the title where it is narrow;
// a grid of sections shares the width in equal columns and stacks where it is narrow.
async function containerPartsV3(page, where) {
  await awaitFonts(page);
  const read = await page.evaluate(() => {
    const rect = (el) => {
      const b = el.getBoundingClientRect();
      return {
        left: b.left,
        right: b.right,
        top: b.top,
        bottom: b.bottom,
        width: b.width,
        height: b.height,
      };
    };
    const exampleOf = (el) => el.closest('[data-example]')?.getAttribute('data-example') ?? '';
    const boxes = [...document.querySelectorAll('[data-ov-part="count-box"]')]
      .filter((box) => box.getBoundingClientRect().width > 0)
      .map((box) => {
        const style = getComputedStyle(box);
        let before = null;
        const walker = document.createTreeWalker(box.parentElement, NodeFilter.SHOW_TEXT);
        for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
          if (box.contains(node)) break;
          if ((node.nodeValue ?? '').trim() !== '') before = node;
        }

        let words = null;
        if (before !== null) {
          const range = document.createRange();
          range.selectNodeContents(before);
          words = rect(range);
        }

        return {
          example: exampleOf(box),
          box: rect(box),
          text: box.textContent,
          words,
          paint: [
            style.backgroundColor,
            style.color,
            style.borderRadius,
            style.borderTopWidth,
            style.fontSize,
            style.fontVariantNumeric,
            style.paddingLeft,
          ].join(' | '),
        };
      });
    const lanes = ['SectionCard/WithSearchAndFilter', 'SectionCard/WithSearchAndFilterNarrow'].map(
      (name) => {
        const card = document.querySelector(
          `[data-example="${name}"] [data-ov-part="section-card"]`,
        );
        if (card === null) return { name };
        return {
          name,
          lane: rect(card.querySelector('[data-ov-part="lane"]')),
          group: rect(card.querySelector('[data-ov-part="group"]')),
          heading: rect(card.querySelector('[data-ov-part="heading"]')),
          actions: rect(card.querySelector('[data-ov-part="actions"]')),
          input: rect(card.querySelector('input[type="search"]')),
          face: rect(card.querySelector('[data-ov-part="select"] select')),
        };
      },
    );
    const grids = ['Default', 'Medium', 'Narrow'].map((name) => {
      const grid = document.querySelector(
        `[data-example="SectionGrid/${name}"] [data-ov-part="section-grid"]`,
      );
      if (grid === null) return { name };
      const sections = Object.fromEntries(
        [...grid.querySelectorAll('[data-ov-part="section"]')].map((section) => [
          section.getAttribute('data-ov-section'),
          rect(section),
        ]),
      );
      return { name, grid: rect(grid), sections };
    });
    return { boxes, lanes, grids };
  });
  const near = (a, b, within) => Math.abs(a - b) <= within;

  // Count: every box of the page has one paint and one height, is at least as wide as it is high, a single figure is a square, and a box that follows words is centred on their line.
  if (read.boxes.length < 20)
    fail(where, `Count: only ${read.boxes.length} count boxes on the parts page`);
  const [first] = read.boxes;
  for (const entry of read.boxes) {
    if (entry.paint !== first.paint)
      fail(
        where,
        `${entry.example}: a count box is painted ${entry.paint}, the first one ${first.paint}: counts are not one box`,
      );
    if (!near(entry.box.height, first.box.height, 0.5))
      fail(
        where,
        `${entry.example}: a count box is ${entry.box.height} px high, the first one ${first.box.height}`,
      );
    if (entry.box.width < entry.box.height - 0.5)
      fail(
        where,
        `${entry.example}: a count box is ${entry.box.width} wide and ${entry.box.height} high`,
      );
    if (entry.text.length === 1 && !near(entry.box.width, entry.box.height, 0.5))
      fail(
        where,
        `${entry.example}: the box of the figure ${entry.text} is ${entry.box.width} x ${entry.box.height}, not a square`,
      );
    if (
      entry.words !== null &&
      !near((entry.box.top + entry.box.bottom) / 2, (entry.words.top + entry.words.bottom) / 2, 1.5)
    )
      fail(
        where,
        `${entry.example}: the box of ${entry.text} is centred at ${(entry.box.top + entry.box.bottom) / 2}, the words before it at ${(entry.words.top + entry.words.bottom) / 2}`,
      );
  }
  for (const example of ['Tabs/', 'Chip/', 'SectionCard/', 'FilterList/', 'Count/'])
    if (!read.boxes.some((entry) => entry.example.startsWith(example)))
      fail(where, `${example}: no count box on the parts page`);

  // The heading lane: the search and the choice are the row target high, both on the line of the title, and the lane keeps its height; in a narrow lane they go under the title, at its end.
  const [wide, narrow] = read.lanes;
  if (wide.lane === undefined) fail(where, 'SectionCard/WithSearchAndFilter: no card');
  else {
    const middle = (wide.heading.top + wide.heading.bottom) / 2;
    if (wide.lane.height > 29.5)
      fail(
        where,
        `SectionCard/WithSearchAndFilter: the lane is ${wide.lane.height} px high, more than 29 with a search and a choice of the row size`,
      );
    for (const [name, box, height] of [
      ['search', wide.input, 24],
      ['filter', wide.face, 24],
    ]) {
      if (!near(box.height, height, 0.5))
        fail(
          where,
          `SectionCard/WithSearchAndFilter: the ${name} is ${box.height} px high, expected ${height}`,
        );
      if (!near((box.top + box.bottom) / 2, middle, 1.5))
        fail(
          where,
          `SectionCard/WithSearchAndFilter: the ${name} is centred at ${(box.top + box.bottom) / 2}, the title at ${middle}`,
        );
    }
    if (!(wide.face.left > wide.input.right - 0.5))
      fail(where, 'SectionCard/WithSearchAndFilter: the filter does not follow the search');
    if (!near(wide.actions.right, wide.lane.right - 12, 1))
      fail(
        where,
        `SectionCard/WithSearchAndFilter: the controls end at ${wide.actions.right}, expected 12 px inside the lane's end at ${wide.lane.right}`,
      );
  }
  if (narrow.lane === undefined) fail(where, 'SectionCard/WithSearchAndFilterNarrow: no card');
  else {
    if (narrow.actions.top < narrow.group.bottom - 0.5)
      fail(
        where,
        `SectionCard/WithSearchAndFilterNarrow: the controls (from ${narrow.actions.top}) are not under the title (to ${narrow.group.bottom})`,
      );
    if (!near(narrow.actions.right, narrow.lane.right - 12, 1))
      fail(
        where,
        `SectionCard/WithSearchAndFilterNarrow: the controls end at ${narrow.actions.right}, expected 12 px inside the lane's end at ${narrow.lane.right}`,
      );
    for (const [name, box] of [
      ['search', narrow.input],
      ['filter', narrow.face],
    ])
      if (box.left < narrow.lane.left + 11.5 || box.right > narrow.lane.right - 11.5)
        fail(
          where,
          `SectionCard/WithSearchAndFilterNarrow: the ${name} (${box.left} to ${box.right}) runs out of the lane's inset (${narrow.lane.left + 12} to ${narrow.lane.right - 12})`,
        );
  }

  // A letter in the search of a heading brings its count and moves nothing: the commands ask of the lane what they asked before.
  const search = page.locator('[data-example="SectionCard/WithSearchAndFilter"]');
  const commandsWidth = () =>
    search
      .locator('[data-ov-part="actions"]')
      .evaluate((actions) => actions.getBoundingClientRect().width);
  const resting = await commandsWidth();
  await search.locator('input[type="search"]').fill('r');
  const typed = await commandsWidth();
  await search.locator('input[type="search"]').fill('');
  if (!near(typed, resting, 0.5))
    fail(
      where,
      `SectionCard/WithSearchAndFilter: the commands are ${typed} wide with a letter typed, ${resting} without`,
    );

  // A part's heading keeps its height with a choice of the row size, which is as wide as its words.
  const part = await page
    .locator('[data-example="SectionCard/WithPart"] [data-ov-part="section-part"]')
    .evaluate((section) => ({
      lane: section.querySelector('[data-ov-part="lane"]').getBoundingClientRect().height,
      choice: section.querySelector('select').getBoundingClientRect().width,
    }));
  if (part.lane > 29.5 || part.choice >= 200)
    fail(
      where,
      `SectionCard/WithPart: the part's lane is ${part.lane} px high and its choice ${part.choice} wide, expected 29 at the most and the width of its words`,
    );

  // The grid of sections: equal columns for the sections of a run, a section of a whole row as wide as the grid, and a stack where it is narrow.
  const [wideGrid, middleGrid, narrowGrid] = read.grids;
  if (wideGrid.grid === undefined) fail(where, 'SectionGrid/Default: no grid');
  else {
    const s = wideGrid.sections;
    if (!near(s.usage.top, s.limits.top, 0.5) || !near(s.usage.width, s.limits.width, 1))
      fail(
        where,
        `SectionGrid/Default: the first two sections are ${s.usage.width} and ${s.limits.width} wide, at ${s.usage.top} and ${s.limits.top}`,
      );
    if (!near(s.usage.width * 2 + 12, wideGrid.grid.width, 1))
      fail(
        where,
        `SectionGrid/Default: two sections of ${s.usage.width} and a 12 px gap do not fill the ${wideGrid.grid.width} wide grid`,
      );
    if (
      !near(s.schedule.width, wideGrid.grid.width, 0.5) ||
      !near(s.schedule.left, wideGrid.grid.left, 0.5)
    )
      fail(where, 'SectionGrid/Default: the section of a whole row is not as wide as the grid');
    if (
      !near(s.placement.top, s.security.top, 0.5) ||
      !near(s.placement.width, s.security.width, 1) ||
      !(s.labels.top > s.placement.bottom - 0.5) ||
      !near(s.labels.width, wideGrid.grid.width, 0.5)
    )
      fail(
        where,
        'SectionGrid/Default: the last run of three is not two side by side, equal, and the third across the row under them',
      );
    if (!(s.schedule.top > s.usage.bottom && s.placement.top > s.schedule.bottom))
      fail(where, 'SectionGrid/Default: the sections are not one over the other in order');
  }
  if (middleGrid.grid === undefined || narrowGrid.grid === undefined)
    fail(where, 'SectionGrid: the medium or the narrow example is missing');
  else {
    const m = middleGrid.sections;
    if (!near(m.usage.top, m.limits.top, 0.5))
      fail(where, 'SectionGrid/Medium: the first two sections are not side by side');
    if (!near(m.placement.top, m.security.top, 0.5) || !(m.labels.top > m.placement.bottom - 0.5))
      fail(
        where,
        'SectionGrid/Medium: the last run of three should be two side by side and the third under them (columns of 30 rem hold two in 860 px)',
      );
    const n = Object.values(narrowGrid.sections);
    if (
      n.some(
        (box, index) =>
          !near(box.left, n[0].left, 0.5) || (index > 0 && box.top < n[index - 1].bottom - 0.5),
      )
    )
      fail(where, 'SectionGrid/Narrow: the sections do not stack in one column');
  }
}

// SensitiveValue in the rows of a DataTable: a row is as high as the table says whatever a cell holds, because the virtualizer places the rows by that height and a row that is taller drifts out of place (review of
// plugin #370, P2: a covered part was 24 px and the cell's padding made the row 32; a shown value of several lines grew the row to ~120). Read on a table of thirty rows that scrolls, scrolled to the start, the middle
// and the end, with values covered and then shown: every mounted row is exactly the table's row height (the one of DataTable/Default), the row of index i stands at the header and i rows from the table's top, the table is
// as tall as its rows say, and a shown value is one line that ends inside its cell.
async function sensitiveInTable(page, where) {
  const near = (a, b, within) => Math.abs(a - b) <= within;
  const example = 'SensitiveValue/InTable';
  const reference = await page
    .locator('[data-example="DataTable/Default"] tbody > tr:not([aria-hidden])')
    .first()
    .evaluate((row) => row.getBoundingClientRect().height);
  if (!near(reference, 24, 0.5))
    fail(where, `DataTable/Default: a row is ${reference} px high, expected 24`);
  const region = page.locator(`[data-example="${example}"] [role="region"]`);
  await region.waitFor({ timeout: 4000 });
  await region.scrollIntoViewIfNeeded();
  const read = () =>
    region.evaluate((el) => {
      const table = el.querySelector('table').getBoundingClientRect();
      const head = el.querySelector('thead').getBoundingClientRect().height;
      const rows = [...el.querySelectorAll('tbody > tr:not([aria-hidden])')].map((row) => {
        const box = row.getBoundingClientRect();
        const cell = row.lastElementChild.getBoundingClientRect();
        const value = row.querySelector('[data-ov-part="sensitive-value"]');
        const field = row.querySelector('[data-ov-part="value"]');
        const fieldBox = field === null ? undefined : field.getBoundingClientRect();
        return {
          index: Number(row.dataset.ovIndex),
          offset: box.top - table.top,
          height: box.height,
          cell: cell.height,
          value: value === null ? undefined : value.getBoundingClientRect().height,
          shown: value !== null && value.dataset.ovState === 'revealed',
          field:
            fieldBox === undefined
              ? undefined
              : {
                  height: fieldBox.height,
                  right: fieldBox.right,
                  cellRight: cell.right,
                  wraps: field.scrollHeight > field.clientHeight + 1,
                },
        };
      });
      return { scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, head, rows };
    });
  const check = (state, at) => async () => {
    const seen = await read();
    const label = `${example}, ${state}, scrolled to ${at}`;
    if (seen.rows.length === 0) return fail(where, `${label}: no row is mounted`);
    for (const row of seen.rows) {
      if (!near(row.height, reference, 0.5))
        fail(
          where,
          `${label}: row ${row.index} is ${row.height} px high, the table's row is ${reference}`,
        );
      if (!near(row.offset, seen.head + row.index * reference, 0.5))
        fail(
          where,
          `${label}: row ${row.index} stands ${row.offset} px under the table's top, its place is ${seen.head + row.index * reference}`,
        );
      if (row.value === undefined)
        fail(where, `${label}: row ${row.index} holds no SensitiveValue`);
      else if (row.value > reference + 0.5)
        fail(
          where,
          `${label}: the value of row ${row.index} is ${row.value} px high, past the row's ${reference}`,
        );
    }
    if (!near(seen.scrollHeight, seen.head + 30 * reference, 1))
      fail(
        where,
        `${label}: the table is ${seen.scrollHeight} px tall, its 30 rows and header make ${seen.head + 30 * reference}`,
      );
    for (const row of seen.rows.filter((one) => one.shown)) {
      if (row.field === undefined) fail(where, `${label}: row ${row.index} is shown with no field`);
      else {
        if (!near(row.field.height, reference, 0.5))
          fail(
            where,
            `${label}: the value of row ${row.index} is ${row.field.height} px high, expected one line (${reference})`,
          );
        if (row.field.wraps)
          fail(
            where,
            `${label}: the value of row ${row.index} wraps or scrolls: a table shows one line`,
          );
        if (row.field.right > row.field.cellRight + 0.5)
          fail(
            where,
            `${label}: the value of row ${row.index} ends at ${row.field.right}, past its cell's ${row.field.cellRight}`,
          );
      }
    }
    return undefined;
  };
  const scrollTo = async (top) => {
    await region.evaluate((el, to) => {
      el.scrollTop = to;
    }, top);
    await page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
    );
    await page.waitForTimeout(100);
  };
  const reveal = async (state) => {
    const { rows, scrollTop } = await read();
    const first = Math.floor(scrollTop / reference) + 2;
    for (const index of [first, first + 1]) {
      const row = region.locator(`tbody > tr[data-ov-index="${index}"]`);
      if ((await row.count()) === 0) {
        fail(
          where,
          `${example}, ${state}: row ${index} is not mounted (rows ${rows.map((one) => one.index).join(',')})`,
        );
        continue;
      }
      await row.getByRole('button', { name: /^Reveal / }).click();
      await row
        .locator('[data-ov-part="sensitive-value"][data-ov-state="revealed"]')
        .waitFor({ timeout: 4000 });
    }
  };
  const { scrollHeight } = await read();
  const bottom = scrollHeight - (await region.evaluate((el) => el.clientHeight));
  const places = [
    ['the start', 0],
    ['the middle', 15 * reference + 7],
    ['the end', bottom],
  ];
  for (const [at, top] of places) {
    await scrollTo(top);
    await check('covered', at)();
  }
  for (const [at, top] of places) {
    await scrollTo(top);
    await reveal(at);
    await check('shown', at)();
  }

  // The focus ring of the part's controls is whole in a row: a cell of a flexible column clips (`overflow: hidden`), and in a row as tall as its button the ring (2 px, 2 px off the button) was cut to two vertical bars (WebKit, plugin #370).
  // The controls are reached by the keyboard, so that the ring is the one `:focus-visible` draws; the ring's box must lie inside every ancestor of the control, up to the region, that clips what it overflows.
  await scrollTo(0);
  const row = region.locator('tbody > tr[data-ov-index="4"]');
  await row.getByRole('button', { name: /^Reveal / }).click();
  await row
    .locator('[data-ov-part="sensitive-value"][data-ov-state="revealed"]')
    .waitFor({ timeout: 4000 });
  // The controls of a table's rows are one Tab stop (#2009) and the arrows move between them: down from the row above to this row's first button, then along the row.
  await region.locator('tbody > tr[data-ov-index="3"]').getByRole('button').first().focus();
  const rings = [];
  for (const key of ['ArrowDown', 'ArrowRight', 'ArrowRight']) {
    await page.keyboard.press(key);
    const ring = await page.evaluate(() => {
      const el = document.activeElement;
      const own = el.closest('tr[data-ov-index="4"]');
      if (own === null) return undefined;
      const region = el.closest('[role="region"]');
      const style = getComputedStyle(el);
      const grow = el.matches(':focus-visible')
        ? parseFloat(style.outlineOffset) + parseFloat(style.outlineWidth)
        : undefined;
      const box = el.getBoundingClientRect();
      const clipped = [];
      for (
        let node = el.parentElement;
        node !== null && node !== region;
        node = node.parentElement
      ) {
        const at = getComputedStyle(node);
        const x = at.overflowX !== 'visible';
        const y = at.overflowY !== 'visible';
        if (!x && !y) continue;
        const edge = node.getBoundingClientRect();
        clipped.push({
          node:
            node.tagName.toLowerCase() +
            (node.className ? '.' + String(node.className).split(' ')[0] : ''),
          x,
          y,
          left: edge.left + node.clientLeft,
          right: edge.left + node.clientLeft + node.clientWidth,
          top: edge.top + node.clientTop,
          bottom: edge.top + node.clientTop + node.clientHeight,
        });
      }
      return {
        name: el.getAttribute('aria-label') ?? el.tagName,
        grow,
        box: { left: box.left, right: box.right, top: box.top, bottom: box.bottom },
        clipped,
        inside: el.closest('[data-ov-part="sensitive-value"]') !== null,
      };
    });
    if (ring === undefined) break;
    rings.push(ring);
  }
  if (new Set(rings.map((ring) => ring.name)).size !== 3)
    fail(
      where,
      `${example}: the keyboard reached ${new Set(rings.map((ring) => ring.name)).size} of the 3 controls of a shown value (Hide, the field, Copy)`,
    );
  for (const ring of rings) {
    if (ring.grow === undefined) {
      fail(
        where,
        `${example}: ${ring.name} has the focus from the keyboard and not :focus-visible`,
      );
      continue;
    }
    if (ring.name.startsWith('Hide') || ring.name.startsWith('Copy')) {
      for (const clip of ring.clipped) {
        const cut = [
          clip.x && ring.box.left - ring.grow < clip.left - 0.5 ? 'start' : '',
          clip.x && ring.box.right + ring.grow > clip.right + 0.5 ? 'end' : '',
          clip.y && ring.box.top - ring.grow < clip.top - 0.5 ? 'top' : '',
          clip.y && ring.box.bottom + ring.grow > clip.bottom + 0.5 ? 'bottom' : '',
        ].filter(Boolean);
        if (cut.length > 0)
          fail(
            where,
            `${example}: the focus ring of ${ring.name} is cut at its ${cut.join(', ')} by ${clip.node}`,
          );
      }
    }
  }
}

// ---- the toolbar of a list with a docked filter inspector: open, it is one line whatever is ticked; closed, one filter is always named --------------
async function dockedFilters(browser, url, where) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  await page.goto(`${url}&part=ListFilterBar`, { waitUntil: 'load' });
  const example = page.locator('[data-example="ListFilterBar/Inspector"]');
  const bar = example.locator('[data-ov-part="list-filter-bar"]');
  const inspector = example.getByRole('dialog', { name: 'Filter fields' });
  await inspector.waitFor();
  await awaitFonts(page);
  for (const name of [/^State/, /^Node/, /^Zone/])
    await inspector.getByRole('button', { name }).first().click();
  // At every width the bar may have: its height and the width of its search, which only the width may change.
  const sweep = () =>
    bar.evaluate((element) => {
      const seen = [];
      for (let width = 320; width <= 900; width += 1) {
        element.style.width = `${width}px`;
        seen.push(
          `${element.getBoundingClientRect().height} high, search ${element.querySelector('[data-ov-search-lane]').getBoundingClientRect().width.toFixed(1)}`,
        );
      }
      element.style.width = '';
      return seen;
    });
  const drawn = (width) =>
    bar.evaluate(async (element, boxWidth) => {
      element.style.width = `${boxWidth}px`;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      return {
        chips: element.querySelectorAll('[data-ov-chip]').length,
        more: element.querySelector('[data-ov-overflow]') !== null,
      };
    }, width);
  const named = `${where} filter toolbar`;
  let first;
  for (const [what, value, ticked] of [
    ['one filter', null, true],
    ['none', 'Failed', false],
    ['one again', 'Failed', true],
    ['two', 'worker-01', true],
    ['three', 'east', true],
  ]) {
    if (value !== null) await inspector.getByRole('checkbox', { name: value }).setChecked(ticked);
    const now = await sweep();
    first ??= now;
    const moved = now.findIndex((entry, index) => entry !== first[index]);
    if (moved >= 0)
      fail(
        named,
        `inspector open, ${what} applied, ${320 + moved} wide: the bar is ${now[moved]}, and was ${first[moved]} with the one filter it opened with`,
      );
    const tall = now.findIndex((entry) => entry.split(' ')[0] !== now.at(-1).split(' ')[0]);
    if (tall >= 0)
      fail(
        named,
        `inspector open, ${what} applied: two lines at ${320 + tall} wide (${now[tall]})`,
      );
    for (const width of [320, 480, 640, 900]) {
      const at = await drawn(width);
      if (at.more && at.chips === 0)
        fail(
          named,
          `inspector open, ${what} applied, ${width} wide: a "+n" with no filter beside it`,
        );
    }
  }

  await bar.evaluate((element) => {
    element.style.width = '';
  });
  await example.getByRole('button', { name: 'Close filter fields' }).click();
  if ((await drawn(320)).chips < 1) fail(named, 'inspector closed, 320 wide: no filter is named');
  // A focused chip that a narrower bar folds away leaves the focus on Filter.
  if ((await drawn(900)).chips < 2)
    fail(
      named,
      'inspector closed, 900 wide: fewer than two filters named, so the focus check says nothing',
    );
  await bar.locator('button[data-ov-filter-field]').nth(1).focus();
  await drawn(320);
  const focused = await page.evaluate(
    () => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.tagName,
  );
  if (focused !== 'Add filter')
    fail(named, `the focused chip folded away and the focus is on ${focused}, not on Filter`);
  report.notes.push(
    `${named}: inspector open, ${[...new Set(first.map((entry) => entry.split(' ')[0]))].join(' and ')} px high from 320 to 900 wide`,
  );
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
const dist = buildUiNext();
const { server, partsUrl } = await serve(dist);
try {
  for (const engineName of engineNames) {
    const browser = await launch(engineName);
    if (ONLY === undefined || ONLY === 'container' || ONLY === 'matrix')
      await matrixColumnSizing(browser, partsUrl, engineName);
    if (ONLY === undefined || ONLY === 'strip') await strip(browser, partsUrl, engineName);
    if (ONLY === undefined || ONLY === 'filters')
      await dockedFilters(browser, partsUrl, engineName);
    if (ONLY === undefined || ONLY === 'frame') await frame(browser, partsUrl, engineName);
    if (ONLY === undefined || ONLY === 'header') await headerFacts(browser, partsUrl, engineName);
    if (ONLY === undefined || ONLY === 'tiles') await tileLines(browser, partsUrl, engineName);
    if (ONLY === undefined || ONLY === 'cells') await tableWords(browser, partsUrl, engineName);
    if (['matrix', 'strip', 'filters', 'frame', 'header', 'tiles', 'cells'].includes(ONLY)) {
      await browser.close();
      continue;
    }
    for (const viewportName of viewportNames) {
      const viewport = ALL_VIEWPORTS[viewportName];
      const where = `${engineName} ${viewportName}`;
      if (ONLY === 'busy' || ONLY === 'commands') {
        await (ONLY === 'busy'
          ? busy(browser, partsUrl, viewport, where)
          : commands(browser, partsUrl, engineName));
        continue;
      }

      if (ONLY === 'chart-paint') {
        for (const part of [
          'Sparkline',
          'Meter',
          'LevelMeter',
          'Timeline',
          'TimeAxis',
          'ChangeList',
          'HistoryList',
          'Donut',
          'Gauge',
          'LineChart',
          'Heatmap',
          'WizardSteps',
        ]) {
          const { page, context, errors } = await open(
            browser,
            `${partsUrl}&part=${part}`,
            viewport,
            {},
            `[data-example^="${part}/"]`,
          );
          await chartPaint(page, where, part);
          if (errors.length) fail(where, `${part} page errors: ${errors.join(' | ')}`);
          await context.close();
        }
        continue;
      }

      // The keyboard walk opens a page of its own, and goes first: two pages of every part at once take a runner longer to show than the wait for one lasts.
      if (ONLY !== 'glyphs' && ONLY !== 'rail' && ONLY !== 'container') {
        await keyboard(browser, partsUrl, viewport, engineName, where);
      }
      const { page, context, errors } = await open(browser, partsUrl, viewport);
      if (ONLY === 'glyphs' || ONLY === 'rail' || ONLY === 'container') {
        if (ONLY === 'container') {
          await containerParts(page, where);
          await containerPartsV2(page, partsUrl, where);
          await containerPartsV3(page, where);
          await sensitiveInTable(page, where);
        } else {
          await (ONLY === 'glyphs' ? glyphGeometry(page, where) : railGeometry(page, where));
        }
        if (errors.length) fail(where, `page errors: ${errors.join(' | ')}`);
        await context.close();
        continue;
      }

      report.glyphs[where] = await glyphGeometry(page, where);
      await countsAndRootWrites(page, where);
      await a11y(page, engineName, where);
      await ellipsisName(page, where);
      await railGeometry(page, where);
      await containerParts(page, where);
      await containerPartsV2(page, partsUrl, where);
      await containerPartsV3(page, where);
      await sensitiveInTable(page, where);
      if (viewportName === viewportNames[0]) {
        await lane(browser, partsUrl, engineName);
        await applied(browser, partsUrl, engineName);
        await commands(browser, partsUrl, engineName);
      }
      if (SHOTS) {
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.screenshot({ path: path.join(SHOTS, `${engineName}-${viewportName}-top.png`) });
        await page.locator('[data-example="Button/Secondary"]').scrollIntoViewIfNeeded();
        await page.screenshot({
          path: path.join(SHOTS, `${engineName}-${viewportName}-parts.png`),
          fullPage: true,
        });
      }

      report.themes[where] = {
        states: viewportName === viewportNames[0] ? await themes(page, where) : 0,
      };
      await busy(browser, partsUrl, viewport, where);
      if (errors.length) fail(where, `page errors: ${errors.join(' | ')}`);
      await context.close();
    }

    await browser.close();
  }
} finally {
  server.close();
}

const lines = Object.entries(report.themes).map(
  ([where, { states }]) => `${where}: themes ${states} state checks`,
);
lines.push(...report.notes);
lines.push(
  failures.length ? `\nFAILURES (${failures.length}):\n  ${failures.join('\n  ')}` : '\nno failure',
);
console.log(lines.join('\n'));
if (process.env.REPORT) writeFileSync(process.env.REPORT, JSON.stringify(report, null, 1));
// A control passes where every engine saw its fault: what one engine saw says nothing of another.
const clean =
  CONTROL === ''
    ? failures.length === 0
    : engineNames.every((engine) => failures.some((line) => line.startsWith(engine)));
if (!clean) process.exitCode = 1;
