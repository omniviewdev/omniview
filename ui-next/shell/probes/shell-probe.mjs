// Probes the shell frame on the fixture (fixture.tsx: the real `Shell` around invented, neutral registrations and invented tabs), in WebKit and Chromium at 1440 x 900 and 1030 x 720
// (the reference of the frame is measured there; the tab strip's own probe, strip-probe.mjs, runs at 1440 x 900 and 1280 x 800).
// The shell is plugin-agnostic and so is its probe: the mock's reference screen is named once, in packages/kit/probes/mock-screen.mjs.
//
//   node ui-next/shell/probes/shell-probe.mjs           builds the fixture into a temp dir, serves it, probes it
//
//   FIXTURE_DIST=<dir>         probe an existing fixture build instead of building       FONT_DELAY_MS=40   hold every font file back, as a runner does (packages/kit/probes/serve.mjs)
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1030x720   (defaults: both of each)
//   MATERIALS_ONLY=1          probe just the real host's surface paints and accessibility override
//   AXE=<path to axe.min.js>   also run axe-core over every case (default: the kit's own axe-core)
//   SHOTS=<dir>                write a screenshot per engine and viewport
//   ONLY=inspector             run just the section of the right region      ONLY=panes   just the section of a sidebar with more trees      NEGATIVE_CONTROL=<inspector-overlay|inspector-unfocused>   run that section alone at 1440 x 900, clean and with one fault planted, in EACH engine of ENGINES (both by
//                              default: AGENTS rule 25), which the assertion the control is named for must see and no other (exit 0 detected in every engine; else the first engine's 1 NOT DETECTED, 2 another assertion trips, 3 the clean run trips it);
//                              ASSERTION_OFF=says takes that assertion out: NOT DETECTED in every engine
//   REPORT=<file>              write the full report as JSON
//
// What it checks, per engine and viewport (the mock's reference is mock-shell.json, made by mock-measure.mjs):
//   parity      every target of targets.mjs against the mock: rectangles within 1 px, colours, radius and type exactly, under text size 100 and
//               125 and compact density; then each theme's colours against the mock's, in the nine themes, and the paint of rows and tab by state
//   load        on the production build, no region moves from its first frame to the end of the load (a sampler of every region's rectangle at
//               every frame; the layout-shift observer where the engine has one), every region is there in the first frame, the DOM node count
//   keyboard    F6 and Shift+F6 through the regions, Escape back to the page, the tree's keys, Tab in reading order, with real key presses
//   variants    the fixture's cases: a frame with no optional region, text longer than its room, a tree that scrolls, a page that scrolls,
//               the smallest window (960 x 640)
//   a11y        axe-core, when AXE is given, on every case
//   inspector   the right region (LH4b; inspector-checks.mjs names each assertion) with the kit's InspectorPanel in it, at 1440 x 900 and 1280 x 800 whatever VIEWPORTS says (decision A15): the landmark, beside the page and fixed, the focus
//               and the keys with real key presses, the least window, axe
//   panes       a sidebar with more trees (panes-checks.mjs names each assertion), at the same two viewports: the division, the drag, the keys, closing, F6, the collapsed column, a low window, axe
// Exit code 1 when anything outside KNOWN differs.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  ENGINES,
  VIEWPORTS,
  launch,
  normalizeFont,
  setContext,
} from '../../../packages/kit/probes/probe-lib.mjs';
import { AXE, buildFixtures, open as openPage, SAMPLER, serveFixtures, sleep } from './harness.mjs';
import { compare, compareStates, readSide, readStates, railChrome } from './lib.mjs';
import { CONTROLS, inspectorSection, runControl } from './inspector-checks.mjs';
import { panesSection } from './panes-checks.mjs';
import { CONTEXTS, THEME_MAP } from './targets.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const reference = JSON.parse(readFileSync(path.join(here, 'mock-shell.json'), 'utf8'));
/** The app's window is native: its page has the web view's bridges and a screen larger than the page, and the shell draws the safe area for the window controls, as the mock's references do. */
const open = (browser, url, viewport, options = {}) =>
  openPage(browser, url, viewport, { native: true, ...options });

const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(VIEWPORTS).join(',')).split(',');
const materialsOnly = process.env.MATERIALS_ONLY === '1';
const SHOTS = process.env.SHOTS;
if (SHOTS) mkdirSync(SHOTS, { recursive: true });
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
if (CONTROL !== '' && CONTROLS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);

const failures = [];
const report = {
  parity: {},
  themes: {},
  states: {},
  load: {},
  keyboard: {},
  variants: {},
  inspector: {},
  panes: {},
  a11y: {},
  notes: [],
};
const fail = (where, what) => failures.push(`${where}: ${what}`);

/** The frame with every region, in the words of the mock's reference screen (`?case=injected`: `open` injects them): the shell's one subject, compared with the mock. */
const full = (origins) => `${origins.fixture}/shell/probes/fixture.html?case=injected`;

const normalized = async (page, context = 'default') => {
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  await setContext(page, { ...CONTEXTS[context], flavour: 'kit' });
  await sleep(200);
};

/**
 * The faces against the scope track. While the mock's faces fit it (their widths less the chevrons the shell's read-only faces do not have, and the 8 px between them) every comparison stands and no value is cut.
 * Past the track, the faces end inside it and give their values up with an ellipsis: only then are the faces' and the labels' own widths and places not the mock's to judge.
 */
async function scopeProblems(page, mock, problems, where) {
  const scope = await page.evaluate(() => {
    const lane = document.querySelector('[data-shell-part="lane"]');
    if (lane === null) return null;
    // A name is two parts that shrink inside it: the beginning is cut with an ellipsis, and the end after it is what tells two names apart.
    const values = [...lane.querySelectorAll('[data-shell-part="cutHead"]')];
    return {
      track: document.querySelector('[data-shell-part="scopeTrack"]').getBoundingClientRect().width,
      overflow: lane.scrollWidth - lane.clientWidth,
      cut: values
        .filter((value) => value.scrollWidth > value.clientWidth)
        .map((value) => getComputedStyle(value).textOverflow),
      // An end is cut on its left, which counts for no scroll width.
      ends: [...lane.querySelectorAll('[data-shell-part="cutTail"]')].filter(
        (end) =>
          end.firstElementChild.getBoundingClientRect().width >
          end.getBoundingClientRect().width + 1,
      ).length,
    };
  });
  if (scope === null) return problems;
  const faces = mock.face1.rect[2] - 16 + 8 + mock.face2.rect[2] - 16;
  if (faces <= scope.track + 1) {
    if (scope.cut.length + scope.ends > 0)
      fail(
        where,
        `a scope value is cut though the faces (${faces} px) fit their ${scope.track} px track`,
      );
    return problems;
  }
  if (scope.overflow > 1)
    fail(where, `the faces do not fit their ${scope.track} px track: ${scope.overflow} px over`);
  if (scope.cut.length === 0 || scope.cut.some((overflow) => overflow !== 'ellipsis'))
    fail(
      where,
      `faces of ${faces} px in a ${scope.track} px track are not cut with an ellipsis: ${JSON.stringify(scope.cut)}`,
    );
  return problems.filter((problem) => !/^face[12](Label)?\.[xw]:/.test(problem));
}

// ---------------------------------------------------------------------------------------------------------------------------
async function parity(browser, engine, viewportName, viewport, origins) {
  for (const contextName of Object.keys(CONTEXTS)) {
    const where = `${engine} ${viewportName} ${contextName}`;
    const { page, context, errors } = await open(browser, full(origins), viewport);
    await normalized(page, contextName);
    const got = await readSide(page, 'shell');
    const mock = reference.data[engine][viewportName][contextName];
    const result = compare(mock, got, { chrome: await railChrome(page) });
    // Scope takes the width of its faces, up to its track, immediately before the window actions' 178 px. Its first face and the gap are checked relative to the group by TARGETS.
    if (got.lane && got.face2) {
      const [x, , w] = got.lane.rect;
      const [lastX, , lastW] = got.face2.rect;
      if (Math.abs(x + w - (viewport.width - 178)) > 1 || Math.abs(x + w - (lastX + lastW)) > 1)
        fail(
          `parity ${where}`,
          `scope does not fit its faces before the window actions: ${got.lane.rect}, last face ${got.face2.rect}`,
        );
    }
    result.problems = await scopeProblems(page, mock, result.problems, `parity ${where}`);
    report.parity[where] = { worst: result.worst, problems: result.problems.length, errors };
    for (const problem of result.problems) fail(`parity ${where}`, problem);
    for (const error of errors) fail(`errors ${where}`, error);
    if (SHOTS && contextName === 'default')
      await page.screenshot({ path: path.join(SHOTS, `shell-${engine}-${viewportName}.png`) });
    await context.close();
  }
}

/** The roles whose colour is no longer the mock's, by theme, and where the mock's reading has that role: the text of the audited palettes (#1078: muted in Obsidian and Carbon, plain in Solarized) and Obsidian's lighter window (#1816). */
const MUTED = { '--ov-fg-muted': ['statusBar', 'color'] };
const TEXT = { '--ov-fg': ['tabTitle', 'color'] };
const OWN_ROLES = {
  obsidian: { ...MUTED, '--ov-bg-window': ['window', 'backgroundColor'] },
  carbon: MUTED,
  'solarized-dark': TEXT,
  'solarized-light': TEXT,
};

async function themes(browser, engine, origins) {
  const { page, context } = await open(browser, full(origins), VIEWPORTS['1440x900']);
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  const token = (name) =>
    page.evaluate((property) => {
      const el = document.createElement('i');
      el.style.color = `var(${property})`;
      document.body.append(el);
      const color = getComputedStyle(el).color;
      el.remove();
      return color;
    }, name);
  for (const themeId of Object.keys(THEME_MAP)) {
    await page.evaluate(
      (id) => document.documentElement.setAttribute('data-ov-theme', id),
      themeId,
    );
    await sleep(150);
    let mock = reference.themes[engine][themeId];
    if (OWN_ROLES[themeId] !== undefined) {
      // Where the shipped palette left the mock's, the mock's colour is read as the shell's token of the same role: a part painted with another role still differs.
      const swaps = new Map(
        await Promise.all(
          Object.entries(OWN_ROLES[themeId]).map(async ([property, [part, prop]]) => [
            mock[part].style[prop],
            await token(property),
          ]),
        ),
      );
      mock = JSON.parse(JSON.stringify(mock), (key, value) => swaps.get(value) ?? value);
    }
    const result = compare(mock, await readSide(page, 'shell'), { stylesOnly: true });
    report.themes[`${engine} ${themeId}`] = result.problems.length;
    for (const problem of result.problems) fail(`theme ${engine} ${themeId}`, problem);
  }
  await context.close();
}

/** Exercise the document's committed paint contract on real surfaces, including a portaled menu and a top-layer dialog.
 * The root's paint is the WebView canvas, not proof of what the OS composited behind it. */
async function materialPaints(browser, engine, origins) {
  const url = `${origins.fixture}/shell/probes/host-fixture.html?rows=3&inventoryMs=0&loadMs=0&nodesMs=0&dataMs=0`;
  const { page, context } = await open(browser, url, VIEWPORTS['1440x900']);
  try {
    const root = page.locator('html');
    const chrome = page.locator('[data-shell-part="window"]');
    const island = page.locator('[data-shell-region="island"]');
    const header = page.getByRole('columnheader').first();
    await header.waitFor();
    const bg = (element) => element.evaluate((el) => getComputedStyle(el).backgroundColor);
    const check = async (name, element, opacity) => {
      const fill = await bg(element);
      // An opaque mix of two colours reads as `color(srgb r g b)`, with no alpha (#796).
      const percent = /^(?:rgb\([^)]*|color\(srgb [^/)]*)\)$/.test(fill)
        ? 100
        : Math.round(
            100 * Number(/^(?:rgba\([^()]+,|color\(srgb [^/]+\/)\s*([\d.]+)\)$/.exec(fill)?.[1]),
          );
      if (percent !== opacity) fail(`material ${engine}`, `${name}: ${fill}, expected ${opacity}%`);
    };
    const setMode = (mode) =>
      root.evaluate((el, value) => {
        el.dataset.ovMaterial = value;
      }, mode);
    const original = await bg(chrome);
    const text = await island.evaluate((el) => getComputedStyle(el).color);
    await root.evaluate((el) => {
      el.dataset.ovChromeOpacity = '62';
      el.dataset.ovContentOpacity = '0';
      el.dataset.ovMenuOpacity = '73';
      el.dataset.ovSheetOpacity = '96';
    });
    await check('unset mode', island, 100);
    await setMode('in-page');
    await check('browser backing', root, 100);
    if ((await bg(root)) === original)
      fail(
        `material ${engine}`,
        'the browser backing matches the chrome; changing its alpha would have no effect',
      );
    await check('chrome', chrome, 62);
    await check('top row', page.locator('[data-shell-region="topRow"]'), 0);
    await check('status bar', page.locator('[data-shell-region="statusBar"]'), 0);
    await check('content', island, 0);
    await check('sidebar', page.locator('[data-shell-region="sidebar"]'), 0);
    await check('sticky header', header, 100);
    if ((await island.evaluate((el) => getComputedStyle(el).color)) !== text)
      fail(`material ${engine}`, 'tint changed the foreground');

    await page.locator('[data-shell-part="tab"] [role="tab"]').first().click({ button: 'right' });
    await check('menu', page.getByRole('menu').first(), 73);
    await page.keyboard.press('Escape');
    await page.locator('[data-shell-part="search"]').click();
    const sheet = page.locator('[data-palette-part="frame"]');
    await check('dialog', sheet, 96);
    for (const mode of ['glass', 'translucent']) {
      await setMode(mode);
      await check(`${mode} canvas`, root, 0);
      await check(`${mode} dialog`, sheet, 96);
    }
    await root.evaluate((el) => {
      el.dataset.ovTheme = 'high-contrast-dark';
    });
    await check('high contrast backing', root, 100);
    await check('high contrast content', island, 100);
    await check('high contrast dialog', sheet, 100);
    await root.evaluate((el) => {
      el.dataset.ovTheme = 'light';
    });
    await check('restored request', sheet, 96);
    await setMode('opaque');
    await check('opaque backing', root, 100);
    await check('opaque content', island, 100);
    await check('opaque dialog', sheet, 100);
  } finally {
    await context.close();
  }
}

async function states(browser, engine, origins) {
  const { page, context } = await open(browser, full(origins), VIEWPORTS['1440x900']);
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  const got = await readStates(page, 'shell');
  report.states[engine] = got;
  for (const problem of compareStates(reference.states[engine], got))
    fail(`states ${engine}`, problem);
  await context.close();
}

async function load(browser, engine, viewportName, viewport, origins) {
  const where = `${engine} ${viewportName}`;
  const { page, context } = await open(browser, full(origins), viewport, { init: SAMPLER });
  await page.waitForTimeout(3000);
  const result = await page.evaluate(() => {
    const state = window.__probe;
    const count = (selector) =>
      (document.querySelector(selector)?.querySelectorAll('*').length ?? 0) + 1;
    const window_ = document.querySelector('[data-shell-part="window"]');
    return {
      frames: state.frames,
      layoutShift: state.layoutShift,
      shiftSources: state.shiftSources,
      moves: state.moves,
      firstFrames: [...new Set(Object.values(state.first))],
      nodes: {
        root: document.getElementById('root')?.querySelectorAll('*').length ?? 0,
        window: window_ ? window_.querySelectorAll('*').length + 1 : 0,
        topRow: count('[data-shell-region="topRow"]'),
        rail: count('[data-shell-part="rail"]'),
        sidebar: count('[data-shell-region="sidebar"]'),
        island: count('[data-shell-region="island"]'),
        lane: count('[data-shell-part="lane"]'),
        page: count('[data-shell-part="page"]'),
        statusBar: count('[data-shell-region="statusBar"]'),
      },
      scrolls: {
        x: document.documentElement.scrollWidth > innerWidth,
        y: document.documentElement.scrollHeight > innerHeight,
      },
    };
  });
  report.load[`${where} frame`] = result;
  if (result.moves.length > 0)
    fail(
      `load ${where}`,
      `${result.moves.length} regions moved after their first frame: ${JSON.stringify(result.moves.slice(0, 3))}`,
    );
  if (result.layoutShift !== null && result.layoutShift > 0)
    fail(
      `load ${where}`,
      `layout shift ${result.layoutShift} from ${result.shiftSources.join(', ')}`,
    );
  if (result.firstFrames.length !== 1)
    fail(
      `load ${where}`,
      `the frame was not complete in its first frame: parts first seen at frames ${result.firstFrames.join(', ')}`,
    );
  if (result.scrolls.x || result.scrolls.y) fail(`load ${where}`, 'the document scrolls');
  await context.close();
}

/** Real key presses, in the engine. The Tab key in WebKit on macOS skips buttons (Alt+Tab reaches them), so tab order is read from the DOM. */
async function keyboard(browser, engine, origins) {
  const { page, context } = await open(
    browser,
    `${origins.fixture}/shell/probes/fixture.html?case=full`,
    VIEWPORTS['1440x900'],
  );
  const active = () =>
    page.evaluate(() => {
      const el = document.activeElement;
      return el === null || el === document.body
        ? 'body'
        : `${el.getAttribute('role') ?? el.tagName.toLowerCase()}${el.getAttribute('aria-level') ? `-${el.getAttribute('aria-level')}` : ''}`;
    });
  const steps = [];
  await page.evaluate(() => document.body.focus());
  for (const key of ['F6', 'F6', 'F6', 'F6', 'Shift+F6', 'Shift+F6']) {
    await page.keyboard.press(key);
    steps.push(`${key}: ${await active()}`);
  }
  await page.keyboard.press('Escape');
  steps.push(`Escape from the rail: ${await active()}`);
  await page.keyboard.press('Escape');
  steps.push(`Escape in the page: ${await active()}`);
  await page.keyboard.press('Shift+F6');
  steps.push(`Shift+F6 after Escape: ${await active()}`);
  await page.evaluate(() => document.querySelector('[role=treeitem][aria-level="2"]').focus());
  const names = [];
  for (const key of ['ArrowLeft', 'ArrowLeft', 'ArrowRight', 'ArrowRight', 'End', 'Home']) {
    await page.keyboard.press(key);
    names.push(
      `${key}: ${await page.evaluate(() => `${document.activeElement.getAttribute('aria-level')}${document.activeElement.getAttribute('aria-expanded') ?? ''}`)}`,
    );
  }
  const order = await page.evaluate(() =>
    [...document.querySelectorAll('[tabindex], button, a[href], input')]
      .filter((el) => el.tabIndex >= 0)
      .map((el) => el.getAttribute('role') ?? el.tagName.toLowerCase()),
  );
  report.keyboard[engine] = { steps, tree: names, tabOrder: order };
  // The regions in reading order: the top row (the tab on screen), the rail (its current entry), the sidebar (the tree's stop), the page island.
  const wanted = [
    'F6: tab',
    'F6: button',
    'F6: treeitem-2',
    'F6: main',
    'Shift+F6: treeitem-2',
    'Shift+F6: button',
    'Escape from the rail: main',
    'Escape in the page: main',
    'Shift+F6 after Escape: treeitem-2',
  ];
  for (const [index, step] of wanted.entries())
    if (steps[index] !== step)
      fail(`keyboard ${engine}`, `step ${index + 1}: wanted "${step}", got "${steps[index]}"`);
  // Back and Forward are controls that cannot act yet (aria-disabled, never natively disabled), so they are stops, then the tab: the strip's one stop; its close control is not a stop (Delete closes). The rail is one stop.
  if (order.join() !== 'button,button,tab,button,treeitem,tabpanel')
    fail(
      `keyboard ${engine}`,
      `tab order is ${order.join()}, wanted button,button,tab,button,treeitem,tabpanel`,
    );
  await context.close();
}

async function variants(browser, engine, origins) {
  const page = async (name, viewport = VIEWPORTS['1440x900']) => {
    const opened = await open(
      browser,
      `${origins.fixture}/shell/probes/fixture.html?case=${name}`,
      viewport,
    );
    await normalized(opened.page);
    return opened;
  };
  const rects = (p) =>
    p.evaluate(() =>
      Object.fromEntries(
        [...document.querySelectorAll('[data-shell-part], [data-shell-region]')].map((el) => [
          el.getAttribute('data-shell-part') ?? el.getAttribute('data-shell-region'),
          [...Object.values(el.getBoundingClientRect().toJSON()).slice(0, 4)].map(
            (n) => Math.round(n * 100) / 100,
          ),
        ]),
      ),
    );
  const full = await page('full');
  const fullRects = await rects(full.page);
  await full.context.close();

  // No optional region: no rail, no sidebar, no lane. The island takes the frame, the page starts under the top row.
  const bare = await page('bare');
  const bareRects = await rects(bare.page);
  const bareNames = await bare.page.evaluate(() => ({
    lane: document.querySelector('[data-shell-part="lane"]') !== null,
    sidebar: document.querySelector('[data-shell-region="sidebar"]') !== null,
    rail: document.querySelector('[data-shell-part="rail"]') !== null,
  }));
  report.variants[`${engine} bare`] = { rects: bareRects, ...bareNames };
  if (bareNames.lane || bareNames.sidebar || bareNames.rail)
    fail(`variants ${engine} bare`, `an undeclared region was drawn: ${JSON.stringify(bareNames)}`);
  const wantIsland = [5, 40, 1430, 823];
  const wantPage = [5, 40, 1430, 823];
  if (bareRects.island.join() !== wantIsland.join())
    fail(`variants ${engine} bare`, `island ${bareRects.island}, wanted ${wantIsland}`);
  if (bareRects.page.join() !== wantPage.join())
    fail(`variants ${engine} bare`, `page ${bareRects.page}, wanted ${wantPage} (no lane: 0 px)`);
  await bare.context.close();

  // Text longer than its room: nothing moves, nothing overflows, the ellipsis is there and the chevrons keep their 12 px.
  const long = await page('long');
  const longRects = await rects(long.page);
  for (const name of ['window', 'topRow', 'sidebar', 'island', 'page', 'statusBar']) {
    if (longRects[name].join() !== fullRects[name].join())
      fail(`variants ${engine} long`, `${name} moved: ${fullRects[name]} -> ${longRects[name]}`);
  }
  const clip = await long.page.evaluate(() => {
    const clipped = (el) => el !== null && el.scrollWidth > el.clientWidth;
    const tab = document.querySelector('[role=tab]');
    const chevrons = [...document.querySelectorAll('[data-shell-region="statusBar"] nav svg')].map(
      (el) => Math.round(el.getBoundingClientRect().width),
    );
    return {
      tabWidth: tab.getBoundingClientRect().width,
      tabTitleClipped: clipped(tab.querySelector('[data-ov-variant]').parentElement),
      treeLabelsClipped: [
        ...document.querySelectorAll('[role=treeitem] [data-ov-part="label"]'),
      ].map(clipped),
      faceClipped: [...document.querySelectorAll('[data-shell-part="scopeFace"]')].map((face) =>
        clipped(face.querySelector('[data-shell-part="cutHead"]')),
      ),
      chevrons,
      windowOverflows:
        document.querySelector('[data-shell-part="window"]').scrollWidth > innerWidth,
    };
  });
  report.variants[`${engine} long`] = clip;
  if (clip.tabWidth !== 208)
    fail(`variants ${engine} long`, `tab width ${clip.tabWidth}, wanted 208`);
  if (!clip.tabTitleClipped) fail(`variants ${engine} long`, 'the long tab title is not clipped');
  if (clip.windowOverflows) fail(`variants ${engine} long`, 'the window overflows sideways');
  if (!clip.treeLabelsClipped.every(Boolean))
    fail(`variants ${engine} long`, 'a long tree label is not clipped');
  if (clip.faceClipped.length !== 2 || !clip.faceClipped.every(Boolean))
    fail(
      `variants ${engine} long`,
      'long scope values are missing or not clipped within their header budget',
    );
  if (!clip.chevrons.every((w) => w === 12))
    fail(`variants ${engine} long`, `a chevron of the path was squeezed: ${clip.chevrons}`);
  await long.context.close();

  // A tree of 3 levels that scrolls, and a deeper row's indent: the kit Tree's row inset, chevron slot and step.
  const deep = await page('deep');
  const tree = await deep.page.evaluate(() => {
    const el = document.querySelector('[role=tree]');
    const before = document
      .querySelector('[data-shell-region="sidebar"]')
      .getBoundingClientRect()
      .toJSON();
    el.scrollTop = 400;
    const leaf = [...document.querySelectorAll('[role=treeitem][aria-level="3"]')][0];
    const row = leaf.getBoundingClientRect();
    const glyph = leaf.querySelector('[data-ov-part="glyph"]').getBoundingClientRect();
    const after = document
      .querySelector('[data-shell-region="sidebar"]')
      .getBoundingClientRect()
      .toJSON();
    return {
      scrolls: el.scrollHeight > el.clientHeight,
      scrolled: el.scrollTop,
      glyphIndent: Math.round((glyph.x - row.x) * 100) / 100,
      sidebarMoved: before.y !== after.y || before.height !== after.height,
    };
  });
  report.variants[`${engine} deep`] = tree;
  if (!tree.scrolls || tree.scrolled === 0)
    fail(`variants ${engine} deep`, 'the tree is not its own scroll owner');
  if (tree.glyphIndent !== 68)
    fail(
      `variants ${engine} deep`,
      `a level-3 row's glyph sits ${tree.glyphIndent} px in, wanted 68`,
    );
  if (tree.sidebarMoved) fail(`variants ${engine} deep`, 'scrolling the tree moved the sidebar');
  await deep.context.close();

  // A tall document scrolls inside the island without moving the scope controls in the window header.
  const scroll = await page('scroll');
  const before = await rects(scroll.page);
  const scrolled = await scroll.page.evaluate(() => {
    const el = document.querySelector('[data-shell-part="page"]');
    const lane = document
      .querySelector('[data-shell-part="lane"]')
      .getBoundingClientRect()
      .toJSON();
    el.scrollTop = 600;
    return {
      scrolls: el.scrollHeight > el.clientHeight,
      top: el.scrollTop,
      laneMoved:
        lane.y !== document.querySelector('[data-shell-part="lane"]').getBoundingClientRect().y,
      documentScrolls: document.documentElement.scrollHeight > innerHeight,
    };
  });
  const after = await rects(scroll.page);
  report.variants[`${engine} scroll`] = scrolled;
  if (!scrolled.scrolls || scrolled.top === 0)
    fail(`variants ${engine} scroll`, 'the page does not scroll inside the island');
  if (scrolled.laneMoved || scrolled.documentScrolls)
    fail(`variants ${engine} scroll`, 'the lane or the document moved with the page');
  for (const name of Object.keys(before))
    if (before[name].join() !== after[name].join())
      fail(`variants ${engine} scroll`, `${name} moved while the page scrolled`);
  await scroll.context.close();

  // The smallest window (ch16 R1: 960 x 640): the island keeps 661 px and nothing overflows.
  const small = await page('full', { width: 960, height: 640 });
  const smallRects = await rects(small.page);
  report.variants[`${engine} 960x640`] = smallRects;
  // The mock's 661 px, less what the rail's track takes beyond the mock's rail (#1013).
  const island = 661 - (await railChrome(small.page));
  if (smallRects.island[2] !== island)
    fail(`variants ${engine} 960x640`, `island width ${smallRects.island[2]}, wanted ${island}`);
  if (smallRects.statusBar.join() !== '0,608,960,32')
    fail(`variants ${engine} 960x640`, `status bar ${smallRects.statusBar}`);
  await small.context.close();
}

async function a11y(browser, engine, origins, axe) {
  for (const [label, url] of ['injected', 'full', 'bare', 'long', 'deep', 'scroll'].map((name) => [
    name,
    `${origins.fixture}/shell/probes/fixture.html?case=${name}`,
  ])) {
    for (const [viewportName, viewport] of Object.entries(VIEWPORTS)) {
      const { page, context } = await open(browser, url, viewport);
      await page.addScriptTag({ content: axe });
      const result = await page.evaluate(() =>
        axe
          .run(document, { resultTypes: ['violations'] })
          .then((r) =>
            r.violations.map((v) => ({
              id: v.id,
              impact: v.impact,
              nodes: v.nodes.length,
              first: v.nodes[0]?.html.slice(0, 120),
            })),
          ),
      );
      report.a11y[`${engine} ${label} ${viewportName}`] = result;
      for (const violation of result) {
        const text = `${violation.id} (${violation.impact}, ${violation.nodes}): ${violation.first}`;
        if (violation.impact === 'serious' || violation.impact === 'critical')
          fail(`a11y ${engine} ${label} ${viewportName}`, text);
        else report.notes.push(`a11y ${engine} ${label} ${viewportName}: ${text}`);
      }
      await context.close();
    }
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
const fixture = await serveFixtures(buildFixtures());
const origins = { fixture: fixture.origin };
const axe = materialsOnly ? null : readFileSync(AXE, 'utf8');
/** What the section of the right region is given: it reads with real keys and says what it read, which is also in the report. */
const inspecting = (browser, engine) => ({
  browser,
  engine,
  origin: origins.fixture,
  axe: axe ?? undefined,
  shots: SHOTS,
  fail,
  record: (key, value) => {
    report.inspector[key] = value;
    console.log(`inspector ${key}: ${JSON.stringify(value)}`);
  },
});

/** What the section of a sidebar with more trees needs (panes-checks.mjs); ONLY=panes runs it alone. */
const stacked = (browser, engine) => ({
  ...inspecting(browser, engine),
  record: (key, value) => {
    report.panes[key] = value;
    console.log(`panes ${key}: ${value}`);
  },
});

// A negative control runs the section of the right region alone, clean and planted, in each engine asked for, and ends the run (inspector-checks.mjs). Every engine says its verdict; the exit code is the first that is not 0.
if (CONTROL !== '') {
  let code = 0;
  for (const engineName of engineNames) {
    const verdict = await runControl({
      name: CONTROL,
      engine: engineName,
      launch,
      origin: origins.fixture,
    });
    code = code === 0 ? verdict : code;
  }

  fixture.server.close();
  process.exit(code);
}

for (const engineName of engineNames) {
  const browser = await launch(engineName);
  if (process.env.ONLY === 'panes') {
    await panesSection(stacked(browser, engineName));
    await browser.close();
    continue;
  }

  if (process.env.ONLY === 'inspector') {
    await inspectorSection(inspecting(browser, engineName));
    await browser.close();
    continue;
  }

  await materialPaints(browser, engineName, origins);
  if (materialsOnly) {
    await browser.close();
    continue;
  }
  for (const viewportName of viewportNames) {
    await parity(browser, engineName, viewportName, VIEWPORTS[viewportName], origins);
    await load(browser, engineName, viewportName, VIEWPORTS[viewportName], origins);
    console.log(engineName, viewportName, 'parity and load done');
  }
  await themes(browser, engineName, origins);
  await states(browser, engineName, origins);
  await keyboard(browser, engineName, origins);
  await variants(browser, engineName, origins);
  await inspectorSection(inspecting(browser, engineName));
  await panesSection(stacked(browser, engineName));
  if (axe) await a11y(browser, engineName, origins, axe);
  await browser.close();
  console.log(engineName, 'done');
}

fixture.server.close();
if (process.env.REPORT) writeFileSync(process.env.REPORT, `${JSON.stringify(report, null, 2)}\n`);
console.log(
  JSON.stringify(
    {
      parity: report.parity,
      nodes: Object.fromEntries(
        Object.entries(report.load).map(([key, value]) => [key, value.nodes]),
      ),
      notes: report.notes.slice(0, 10),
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
console.log('\nshell probe: no failures');
