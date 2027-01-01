// Probes the shell's tab strip, its page host and the window's load, in WebKit and Chromium at 1440 x 900 and 1280 x 800 (decision A15; 1030 x 720 is retired).
// The strip is read on the fixture (fixture.tsx `?case=tabs`: the real `Shell` over the real tab model with invented pages); the page host and the load on the host fixture
// (host-fixture.tsx: the product's own `PluginHost` with invented plugins whose loader the probe controls). The mock's reference is mock-strip.json, made by mock-strip-measure.mjs.
//
//   node ui-next/shell/probes/strip-probe.mjs        builds the fixtures into temp dirs, serves them, probes them
//
//   FIXTURE_DIST=<dir> FIXTURE_DIST_DEV=<dir>   probe existing builds (production, and development for the commit counts)     FONT_DELAY_MS=40   as a runner serves fonts
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   (defaults: both of each)      AXE=<axe.min.js>      REPORT=<file>   the full report as JSON      SHOTS=<dir>   a screenshot per engine and viewport
//
// What it checks, per engine and viewport:
//   parity     without scope, for 1, 2, 5, 6, 8, 12 and 30 tabs, every rectangle of the top row against the mock within 1 px, where the mock's tabs end before what the shell reserves (the scope track and the wider window actions: the mock's
//              drag lane, less what is reserved, still at its 48 px; elsewhere the rules and not the mock judge the strip, every tab's width included, and the notes say which readings need a new reference); with long scope values and 30 tabs, the scope track at the window's size, the space left for the tabs, the selected tab in view, and the drag lane;
//   lane       the tabs, the strip, the new-tab control, the drag lane, the scope track and the actions are the same rectangles on a page with scope faces and on one without, for 1, 5, 12 and 30 tabs
//              the scroll state of the strip, and the paint (fill, edge,
//              outline, colour, radius) of the tab on screen, a tab at rest, the close control, the new-tab control and Back, at rest, hovered and focused
//   keyboard   with real key presses: Tab lands on the tab on screen, the arrows move the focus and select nothing, Home and End, Enter and Space select, Delete closes and moves the focus to the neighbour,
//              the chords (close, jump to a tab, the last tab), a middle click and the close control close, the new-tab control opens a tab, the page region is labelled by the selected tab
//   drag       with a real pointer (S45, S56 to S59): a press moved past the threshold is a drag, the window and the face are marked and <html> is not, the tab itself goes with the pointer, as wide as it was,
//              and those that it passes make room, with no copy and no marker; out of the strip a picture of its size goes with the pointer; the order is the model's own until the release; a release on the pinned side of the separator pins, on the other side unpins; Escape and a
//              release 40 px below the row put the tab back
//   a11y       axe-core on the strip with 3 and with 30 tabs and on the host
//   counts     the DOM nodes of a tab (exact), and the commits one tab switch costs (React development build, React's profiler): exact
//   keep-alive on the host: a hidden page keeps its scroll offset, its local state and its DOM, holds no timer while it is hidden and takes it up again, tabs past the cap are unmounted, a hidden
//              page is not drawn; the time of a switch with a list of 500 rows mounted (recorded, never judged)
//   load       the window the way it opens (S3a: from the session the previous run left, the host fixture's `?session=`), with plugins that arrive after the first frame (the inventory, then each interface,
//              then the sidebar's entries, then the page's data): every region is in the first frame and not one moves for the rest of the load, and the layout-shift observer where the engine has one
//              reads 0; then with two plugins, the second of which registers 700 ms after the first and sorts after it or before it: the rail and the sidebar wait for every plugin (`held`), so no region
//              and no entry of the rail moves (0 px), a tab already open included; a session of two tabs, the plugin of the one on screen registering late; the window with no session (the empty window,
//              with no lane reserved for a tab that is not coming); a tab whose plugin is never installed (it stays and says so); and a text that cannot be used (kept aside, the window empty)
//   arrival    a count that arrives in the sidebar moves nothing (Q2a, ch12 SB1: every collection row has a count slot): the entries declare the slot in the skeleton, and when the counts come (an estimate
//              as "~25", an exact number as "1") every row's rectangle, its glyph's and its label's text are the ones they were, no label is cut that was not, the slot holds two digits and ends where it did, and
//              the layout-shift observer where the engine has one reads 0 over the arrival; the host tells the plugin's hook which groups of its tree are open on screen, and follows the user's clicks on one
//   controls   NEGATIVE_CONTROL=<name> runs only `arrival` (Chromium at 1440 x 900 unless ENGINES and VIEWPORTS say otherwise) with one perturbation, which the probe must see: the exit code is 0 when it did.
//              lane-content: the scope track takes the width of its content, as the row did before the track was reserved (`laneInvariance`; ASSERTION_OFF=tabs-lane-invariant lets it pass);
//              slot-width: the slot of a count holds no width (`min-inline-size: 0`, as a tree that does not hold it); slot-undeclared: the plugin's skeleton declares no slot (`?counts=late`). Without the
//              assertions for a label's and a slot's rectangle neither is seen: every other check agrees with the perturbed page (the layout-shift observer reads 0 for both, the row and the glyph stand, and the digits are where the mock puts them)
// Exit code 1 when anything differs.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  ENGINES,
  channels,
  launch,
  normalizeFont,
} from '../../../packages/kit/probes/probe-lib.mjs';
import {
  AXE,
  NATIVE_VIEWPORTS,
  SAMPLER,
  buildFixtures,
  open as openPage,
  serveFixtures,
  sleep,
} from './harness.mjs';
import { DRAWN, drawnFaults } from '../../../packages/kit/probes/drawn.mjs';

/** The app's window is native: its page has the web view's bridges and a screen larger than the page, and the shell draws the safe area for the window controls. */
const open = (browser, url, viewport, options = {}) =>
  openPage(browser, url, viewport, { native: true, ...options });

const here = path.dirname(fileURLToPath(import.meta.url));
const reference = JSON.parse(readFileSync(path.join(here, 'mock-strip.json'), 'utf8'));
// The negative controls: one perturbation of what the sidebar does when its counts arrive, which the probe must see. With NEGATIVE_CONTROL the exit code is 0 when it did.
const PERTURBATIONS = {
  'slot-width': { phase: 'arrival', expected: /^arrival .*: the count slot of "widgets"/ },
  'slot-undeclared': { phase: 'arrival', expected: /^arrival .*: the count slot of "widgets"/ },
  'lane-content': { phase: 'lane', expected: /^lane .*: tabs-lane-invariant: / },
};
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
if (CONTROL !== '' && PERTURBATIONS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(PERTURBATIONS).join(', ')}`);
const engineNames = (
  process.env.ENGINES ?? (CONTROL === '' ? Object.keys(ENGINES).join(',') : 'chromium')
).split(',');
const viewportNames = (
  process.env.VIEWPORTS ?? (CONTROL === '' ? Object.keys(NATIVE_VIEWPORTS).join(',') : '1440x900')
).split(',');
const SHOTS = process.env.SHOTS;
if (SHOTS) mkdirSync(SHOTS, { recursive: true });

const failures = [];
const report = {
  parity: {},
  states: {},
  keyboard: {},
  drag: {},
  a11y: {},
  counts: {},
  keepAlive: {},
  switchTimes: {},
  load: {},
  arrival: {},
  notes: [],
};
const fail = (where, what) => failures.push(`${where}: ${what}`);

const fixtureUrl = (origin, query) => `${origin}/shell/probes/fixture.html?${query}`;
const hostUrl = (origin, query = '') =>
  `${origin}/shell/probes/host-fixture.html${query === '' ? '' : `?${query}`}`;
const TAB_COUNTS = reference.tabCounts;
/** The DOM nodes of one tab of the strip: its face, the tab's button, glyph (svg and path), content, title and head, the text, the close control with its glyph (svg and path). Exact. */
const NODES_PER_TAB = 12;
// What the top row reserves (TopRow.module.css, TabStrip.module.css): the scope track and the window actions, and what a tab's width is worked out from.
const scopeTrack = (width) => Math.min(400, Math.max(240, width * 0.25));
const LANE_MIN = 48;
const NEW_TAB = 4 + 28;
const TAB_GAP = 4;
/** A face, and the strip and scroller that hold it, is 32 px high in the 40 px row, where the mock's is 28 px: the same centre line, 2 px more above and below. */
const FACE_HEIGHT = 32;
const asTall = ([x, y, w, h]) => [x, y - (FACE_HEIGHT - h) / 2, w, FACE_HEIGHT];

// ---------------------------------------------------------------------------------------------------------------------------
// The shell's side of the reference's reading: the same names, from the shell's own markup.
const READ = () => {
  const r2 = (v) => Math.round(v * 100) / 100;
  const rect = (el) => {
    if (!el) return null;
    const b = el.getBoundingClientRect();
    return [r2(b.x), r2(b.y), r2(b.width), r2(b.height)];
  };
  const q = (s, root = document) => root.querySelector(s);
  const faces = [...document.querySelectorAll('[data-shell-part="tab"]')];
  const parts = (face) =>
    face === undefined
      ? null
      : {
          tabButton: rect(q('[role=tab]', face)),
          lead: rect(q('[role=tab] svg', face)),
          title: rect(q('[data-ov-variant]', face)),
          close: rect(q('button[aria-hidden="true"]', face)),
          closeSvg: rect(q('button[aria-hidden="true"] svg', face)),
        };
  const active = faces.findIndex((f) => f.hasAttribute('data-active'));
  const strip = q('[data-shell-part="tabStrip"]');
  const scroller = strip?.firstElementChild ?? null;
  const plus = q('[aria-label="New tab"]');
  const pb = plus?.getBoundingClientRect();
  return {
    topRow: rect(q('[data-shell-region="topRow"]')),
    safe: rect(q('[data-shell-part="safeArea"]')),
    navBack: rect(q('[aria-label="Back"]')),
    navBackSvg: rect(q('[aria-label="Back"] svg')),
    navForward: rect(q('[aria-label="Forward"]')),
    navForwardSvg: rect(q('[aria-label="Forward"] svg')),
    strip: rect(strip),
    scroller: rect(scroller),
    plus: rect(plus),
    plusSvg: rect(plus === null ? null : q('svg', plus)),
    lane: rect(q('[data-shell-part="dragLane"]')),
    scope: rect(q('[data-shell-part="lane"]')),
    scopeTrack: rect(q('[data-shell-part="scopeTrack"]')),
    scopeDrag: q('[data-shell-part="lane"]')
      ? getComputedStyle(q('[data-shell-part="lane"]')).getPropertyValue('--wails-draggable').trim()
      : null,
    actions: rect(q('[data-shell-part="actions"]')),
    tabs: faces.map(rect),
    first: parts(faces[0]),
    active: parts(faces[active]),
    scroll: scroller
      ? { left: r2(scroller.scrollLeft), width: scroller.scrollWidth, client: scroller.clientWidth }
      : null,
    activeIndex: active,
    faceElements: faces[0] ? faces[0].querySelectorAll('*').length + 1 : null,
    plusInView: pb
      ? pb.left >= 0 && pb.top >= 0 && pb.right <= innerWidth && pb.bottom <= innerHeight
      : null,
  };
};

/**
 * The differences between the mock's reading and the shell's, in px: the largest, and a line for each beyond the tolerance.
 * The shell reserves a scope track and wider window actions (the mock has no track and narrower actions), so what the strip and the drag lane share is smaller than the mock's by `taken`. A reading the mock made with room to spare
 * (its drag lane, less `taken`, still at its 48 px floor) is compared whole, with the lane shortened by `taken`; a reading where the mock's tabs would reach into what the shell reserves is not the mock's to judge: it is held to the
 * rules instead (no overlap, the floor of the lane, the new-tab control in view), and listed in the notes so that the reference is re-measured with the track.
 */
function compareReading(mock, shell, where, { tolerance = 1 } = {}) {
  const problems = [];
  let worst = 0;
  const near = (name, a, b, keys = [0, 1, 2, 3]) => {
    if (a === null || a === undefined) return;
    if (b === null || b === undefined) {
      problems.push(`${name}: the shell does not draw it`);
      return;
    }
    for (const k of keys) {
      const delta = Math.round(Math.abs(a[k] - b[k]) * 100) / 100;
      worst = Math.max(worst, delta);
      if (delta > tolerance)
        problems.push(`${name}[${'xywh'[k]}]: mock ${a[k]} shell ${b[k]} (off by ${delta})`);
    }
  };
  for (const name of ['topRow', 'safe', 'navBack', 'navBackSvg', 'navForward', 'navForwardSvg'])
    near(name, mock[name], shell[name]);
  const taken = (shell.scopeTrack?.[2] ?? 0) + ((shell.actions?.[2] ?? 138) - 138);
  const fits = mock.lane !== null && mock.lane !== undefined && mock.lane[2] - taken >= 48;
  if (!fits) {
    report.notes.push(
      `parity ${where}: the mock's drag lane is ${mock.lane?.[2]} px and the shell reserves ${taken} px more, so the strip is held to the rules and not to the mock; re-measure the mock with the track`,
    );
    const right = (box) => box[0] + box[2];
    if (shell.lane[2] < 48 - tolerance)
      problems.push(`lane: ${shell.lane[2]} px, under its 48 px floor`);
    if (right(shell.lane) > shell.scopeTrack[0] + tolerance)
      problems.push(
        `lane: reaches into the scope track (${right(shell.lane)} > ${shell.scopeTrack[0]})`,
      );
    if (!shell.plusInView || right(shell.plus) > shell.lane[0] + tolerance)
      problems.push(
        `plus: ${JSON.stringify(shell.plus)} overlaps the lane ${JSON.stringify(shell.lane)}`,
      );
    // Every tab has the width the rule gives it: an equal share of what the row leaves the strip, 208 px at most and 136 px at least (decisions.md A34). `mock.strip[0]` is the safe area and Back and Forward, held to the mock above.
    const count = mock.tabs.length;
    const room =
      shell.topRow[2] -
      mock.strip[0] -
      scopeTrack(shell.topRow[2]) -
      shell.actions[2] -
      LANE_MIN -
      NEW_TAB -
      TAB_GAP * (count - 1);
    const expected = Math.min(208, Math.max(136, room / count));
    if (shell.tabs.length !== count)
      problems.push(`tabs: mock ${count} shell ${shell.tabs.length}`);
    shell.tabs.forEach((tab, index) => {
      if (Math.abs(tab[2] - expected) > tolerance)
        problems.push(`tab ${index + 1}[w]: ${tab[2]}, wanted ${Math.round(expected * 100) / 100}`);
    });
    for (const problem of problems) fail(`parity ${where}`, problem);
    return { worst, problems: problems.length };
  }
  for (const name of ['strip', 'scroller']) near(name, asTall(mock[name]), shell[name]);
  for (const name of ['plus', 'plusSvg']) near(name, mock[name], shell[name]);
  near('lane', [mock.lane[0], mock.lane[1], mock.lane[2] - taken, mock.lane[3]], shell.lane);
  if (mock.tabs.length !== shell.tabs.length)
    problems.push(`tabs: mock ${mock.tabs.length} shell ${shell.tabs.length}`);
  // For 12 tabs and more the reference keeps only the first three and last two faces when the file was too big; it keeps them all when it fits.
  const wanted =
    mock.tabs.length === shell.tabs.length
      ? mock.tabs.map((rectangle, index) => [rectangle, shell.tabs[index], index])
      : [];
  for (const [rectangle, got, index] of wanted) near(`tab ${index + 1}`, asTall(rectangle), got);
  for (const which of ['first', 'active']) {
    const a = mock[which];
    const b = shell[which];
    if (a === null || b === null) continue;
    near(`${which} lead`, a.lead, b.lead);
    near(`${which} title`, a.title, b.title, [0]);
    near(`${which} close`, a.close, b.close);
    near(`${which} closeSvg`, a.closeSvg, b.closeSvg);
  }
  if (mock.activeIndex !== shell.activeIndex)
    problems.push(`the tab on screen: mock ${mock.activeIndex} shell ${shell.activeIndex}`);
  for (const key of ['left', 'width', 'client']) {
    const delta = Math.abs(mock.scroll[key] - shell.scroll[key]);
    worst = Math.max(worst, delta);
    if (delta > tolerance)
      problems.push(`scroll.${key}: mock ${mock.scroll[key]} shell ${shell.scroll[key]}`);
  }
  if (mock.plusInView !== shell.plusInView)
    problems.push(
      `the new-tab control is ${shell.plusInView ? '' : 'not '}in view, the mock's is ${mock.plusInView ? '' : 'not '}`,
    );
  for (const problem of problems) fail(`parity ${where}`, problem);
  return { worst, problems: problems.length };
}

async function parity(browser, engine, viewportName, viewport, origin) {
  for (const count of TAB_COUNTS) {
    const where = `${engine} ${viewportName} ${count} tabs`;
    const { page, context, errors } = await open(
      browser,
      fixtureUrl(origin, `case=bare&tabs=${count}`),
      viewport,
    );
    await normalizeFont(page, { rootVar: '--ov-font-ui' });
    await sleep(250);
    const got = await page.evaluate(READ);
    const mock = reference.data[engine][viewportName][count];
    const result = compareReading(mock, got, where);
    if (got.scope !== null) fail(`parity ${where}`, 'a page without scope reserved a scope slot');
    if (got.faceElements !== NODES_PER_TAB)
      fail(
        `counts ${where}`,
        `a tab is ${got.faceElements} DOM nodes, wanted ${NODES_PER_TAB} (the mock's is ${mock.faceElements})`,
      );
    report.parity[where] = {
      worst: result.worst,
      problems: result.problems,
      faceElements: got.faceElements,
      mockFaceElements: mock.faceElements,
      scroll: got.scroll,
    };
    for (const error of errors) fail(`errors ${where}`, error);
    if (SHOTS && count === 5)
      await page.screenshot({ path: path.join(SHOTS, `strip-${engine}-${viewportName}.png`) });
    await context.close();
  }

  const where = `${engine} ${viewportName} crowded scope and strip`;
  const { page, context, errors } = await open(
    browser,
    fixtureUrl(origin, 'case=long&tabs=30'),
    viewport,
  );
  // The button of the list of all tabs comes with its code and takes room from the scroller, which brings the tab on screen into view again before the next paint. Read before that paint, the tab is cut by the button's room.
  await page.waitForSelector('[data-shell-part="tabStrip"] [data-all-tabs]');
  await page.evaluate(
    () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
  );
  const got = await page.evaluate(READ);
  const scope = got.scope;
  const active = got.tabs[got.activeIndex];
  const [left, , width] = got.scroller ?? [0, 0, 0];
  const right = (box) => box[0] + box[2];
  // The scope track is the window's: a fraction of its width, 240 px at least and 400 px at most (TopRow.module.css `.scope`); crowded faces fill it, and no more.
  const track = got.scopeTrack;
  if (
    !track ||
    Math.abs(track[2] - scopeTrack(viewport.width)) > 1 ||
    Math.abs(right(track) - got.actions[0]) > 1
  )
    fail(where, `the scope track is not the window's size: ${JSON.stringify(track)}`);
  if (
    !scope ||
    !track ||
    scope[1] !== 0 ||
    scope[3] !== 40 ||
    Math.abs(scope[2] - track[2]) > 1 ||
    Math.abs(right(scope) - right(track)) > 1
  )
    fail(where, `long scope does not fit its track: ${JSON.stringify([scope, track])}`);
  if (got.scopeDrag !== 'no-drag') fail(where, 'the scope controls would drag the native window');
  if (
    !scope ||
    got.lane[2] < 48 ||
    right(got.lane) > scope[0] + 1 ||
    !got.plusInView ||
    right(got.plus) > got.lane[0] + 1
  )
    fail(
      where,
      `overlap between tabs, drag lane and scope: ${JSON.stringify([got.plus, got.lane, scope])}`,
    );
  if (
    width < 136 ||
    !active ||
    active[2] < 136 ||
    active[0] < left - 1 ||
    right(active) > left + width + 1
  )
    fail(
      where,
      `selected tab is not fully visible: ${JSON.stringify(active)} in ${JSON.stringify(got.scroller)}`,
    );
  for (const error of errors) fail(`errors ${where}`, error);
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
// The tabs do not depend on the page's scope: the same tabs on a page with scope faces and on one without are the same rectangles, for a few tabs and for a crowded strip, and so are the drag lane and the scope track.
// The negative control `lane-content` gives the scope track the width of its content (what the row did before the track was reserved); the assertion named `tabs-lane-invariant` must see it, and ASSERTION_OFF=tabs-lane-invariant lets it pass.
const LANE_INVARIANCE_COUNTS = [1, 5, 12, 30];
async function laneInvariance(browser, engine, viewportName, viewport, origin) {
  const read = async (query) => {
    const { page, context, errors } = await open(browser, fixtureUrl(origin, query), viewport);
    await normalizeFont(page, { rootVar: '--ov-font-ui' });
    if (CONTROL === 'lane-content')
      await page.addStyleTag({
        content: '[data-shell-part="scopeTrack"] { flex: 0 1 auto !important; }',
      });
    // Where faces are out of view the button of the list of all tabs comes with its own chunk: the strip is read once it is there.
    await page.waitForFunction(() => {
      const scroller = document.querySelector('[data-shell-part="tabStrip"] > [role="tablist"]');
      return (
        scroller === null ||
        scroller.scrollWidth <= scroller.clientWidth + 1 ||
        document.querySelector('[data-all-tabs]') !== null
      );
    });
    await sleep(250);
    const got = await page.evaluate(READ);
    await context.close();
    return { got, errors };
  };
  for (const count of LANE_INVARIANCE_COUNTS) {
    const where = `lane ${engine} ${viewportName} ${count} tabs`;
    // `case=tabs` is the frame with two scope faces, `case=bare` the one with none: the same tabs ("Page 1" ...), the same window.
    const [withFaces, without] = [
      await read(`case=tabs&tabs=${count}&active=1`),
      await read(`case=bare&tabs=${count}&active=1`),
    ];
    if (withFaces.got.scope === null) fail(where, 'the page that declares scope has no lane');
    if (without.got.scope !== null) fail(where, 'the page that declares none drew a lane');
    const same = (a, b) =>
      a !== null &&
      b !== null &&
      a.length === b.length &&
      a.every((value, index) => Math.abs(value - b[index]) <= 1);
    const differences = [];
    if (
      withFaces.got.tabs.length !== without.got.tabs.length ||
      withFaces.got.tabs.some((rectangle, index) => !same(rectangle, without.got.tabs[index]))
    )
      differences.push('the tabs');
    for (const name of ['strip', 'scroller', 'plus', 'lane', 'scopeTrack', 'actions'])
      if (!same(withFaces.got[name], without.got[name])) differences.push(name);
    if (differences.length > 0 && process.env.ASSERTION_OFF !== 'tabs-lane-invariant')
      fail(
        where,
        `tabs-lane-invariant: ${differences.join(', ')} differ between a page with scope faces and one without`,
      );
    report.parity[where] = { differences, track: withFaces.got.scopeTrack?.[2] ?? null };
    for (const error of [...withFaces.errors, ...without.errors]) fail(`errors ${where}`, error);
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
// The paint of a part in its states, read as the mock's reading is (mock-strip-measure.mjs, PAINT).
const PAINT = (el) => {
  const cs = getComputedStyle(el);
  const edge =
    parseFloat(cs.borderTopWidth) > 0
      ? cs.borderTopColor
      : (cs.boxShadow.match(/rgba?\([^)]*\)/)?.[0] ?? '');
  return {
    backgroundColor: cs.backgroundColor,
    edge,
    outline: { style: cs.outlineStyle, width: cs.outlineWidth, color: cs.outlineColor },
    color: cs.color,
    borderRadius: cs.borderTopLeftRadius,
    opacity: cs.opacity,
  };
};

const PARTS = {
  activeTab: { sel: '[data-shell-part="tab"][data-active]', focus: '[role=tab]', tab: true },
  inactiveTab: { sel: '[data-shell-part="tab"]:nth-child(3)', focus: '[role=tab]', tab: true },
  activeClose: {
    sel: '[data-shell-part="tab"][data-active] button[aria-hidden="true"]',
    focus: null,
  },
  plus: { sel: '[aria-label="New tab"]', focus: null },
  back: { sel: '[aria-label="Back"]', focus: null },
};

async function states(browser, engine, viewportName, viewport, origin) {
  const { page, context } = await open(browser, fixtureUrl(origin, 'case=tabs&tabs=5'), viewport);
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  await sleep(250);
  const mine = {};
  for (const [name, part] of Object.entries(PARTS)) {
    const handle = await page.$(part.sel);
    if (handle === null) {
      fail(`states ${engine} ${viewportName}`, `${name}: the shell does not draw it`);
      continue;
    }
    mine[name] = {};
    for (const state of ['rest', 'hover', 'focus']) {
      await page.evaluate(
        () => document.activeElement instanceof HTMLElement && document.activeElement.blur(),
      );
      await page.mouse.move(1, 1);
      if (state === 'hover') {
        const box = await handle.boundingBox();
        await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 2 });
      } else if (state === 'focus') {
        await page.keyboard.press('Shift');
        await handle.evaluate(
          (el, sel) => (sel === null ? el : el.querySelector(sel)).focus(),
          part.focus,
        );
      }
      await sleep(250);
      mine[name][state] = await handle.evaluate(
        (el, [paint, focusSel]) => {
          const read = new Function(`return (${paint})`)();
          const target = focusSel === null ? el : el.querySelector(focusSel);
          const entry = {
            matches: {
              hover: el.matches(':hover'),
              focus: el.matches(':focus-within'),
              focusVisible: target.matches(':focus-visible'),
            },
            ...read(el),
          };
          if (focusSel !== null) {
            entry.button = read(target);
            const cs = getComputedStyle(el.querySelector('[data-ov-variant]'));
            entry.title = {
              color: cs.color,
              fontSize: cs.fontSize,
              fontWeight: cs.fontWeight,
              lineHeight: cs.lineHeight,
            };
          }
          return entry;
        },
        [PAINT.toString(), part.focus],
      );
    }
  }
  await page.mouse.move(1, 1);
  const token = (name) =>
    page.evaluate((property) => {
      const el = document.createElement('i');
      el.style.backgroundColor = `var(${property})`;
      document.body.append(el);
      const fill = getComputedStyle(el).backgroundColor;
      el.remove();
      return fill;
    }, name);
  // The tab on screen is a neutral raised face (decision A33), where the mock's is in the accent.
  const activeFace = {
    backgroundColor: await token('--ov-surface-content'),
    edge: await token('--ov-border-popup'),
  };
  // What stands on the frame has the frame's own inks, which are lifted for what shines through the glass: each is held to the theme where the part stands.
  const inkAt = (name, property) =>
    page.evaluate(
      ([selector, ink]) => {
        const el = document.createElement('i');
        el.style.color = `var(${ink})`;
        document.querySelector(selector).append(el);
        const { color } = getComputedStyle(el);
        el.remove();
        return color;
      },
      [PARTS[name].sel, property],
    );
  const inks = {
    inactiveTab: await inkAt('inactiveTab', '--ov-fg'),
    plus: await inkAt('plus', '--ov-icon'),
  };
  // The ring and the corner of a control are the look's: 3 px in the theme's ring colour, and the corner of its area. What is disabled has the veil of every ground.
  const off = await token('--ov-icon-disabled');
  const ring = { width: '3px', color: await token('--ov-focus-ring') };
  const look = (measured, name) =>
    Object.fromEntries(
      Object.entries(measured).map(([key, value]) => {
        if (key === 'outline') return [key, value.style === 'none' ? value : { ...value, ...ring }];
        if (key === 'color' && name in inks) return [key, inks[name]];
        if (key === 'color' && value === 'rgb(95, 98, 105)') return [key, off];
        if (key === 'borderRadius' && value === '4px' && name !== 'activeClose')
          return [key, '6px'];
        return [key, typeof value === 'object' && value !== null ? look(value, name) : value];
      }),
    );
  report.states[`${engine} ${viewportName}`] = mine;
  const mock = reference.states[engine][viewportName];
  for (const [name, byState] of Object.entries(mine)) {
    for (const [state, entry] of Object.entries(byState)) {
      const measured = mock[name]?.[state];
      if (measured === undefined || measured === null) continue;
      const wanted =
        name === 'activeTab' ? { ...look(measured, name), ...activeFace } : look(measured, name);
      const where = `states ${engine} ${viewportName} ${name} ${state}`;
      if (state === 'hover' && !entry.matches.hover) fail(where, 'not really hovered');
      if (state === 'focus' && !(entry.matches.focus && entry.matches.focusVisible))
        fail(where, 'not really focus-visible');
      const same = (a, b, path_) => {
        for (const [key, value] of Object.entries(a)) {
          if (key === 'matches') continue;
          if (typeof value === 'object' && value !== null)
            same(value, b?.[key] ?? {}, `${path_}.${key}`);
          // An outline that is not drawn has no width in some engines and 3 px in others: it is the style that says it is not there.
          else if (key === 'width' && path_.endsWith('outline') && a.style === 'none') continue;
          else if (key === 'color' && path_.endsWith('outline') && a.style === 'none') continue;
          else if (b?.[key] !== value)
            fail(where, `${path_}.${key}: mock ${value} shell ${b?.[key]}`);
        }
      };
      same(wanted, entry, 'paint');
    }
  }
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
/** The window's tabs: the strip's own. The bottom panel has tabs of its own (its tools and its sessions: the host's Logs tool is always there), so `[role=tab]` alone counts them too. Code that runs in the page writes it out. */
const STRIP_TABS = '[data-shell-part="tabStrip"] [role=tab]';

/** The selected tab and which has the focus, as the strip says it. */
const SNAPSHOT = () => {
  const tabs = [...document.querySelectorAll('[data-shell-part="tabStrip"] [role=tab]')];
  const focused = document.activeElement;
  const panel = document.querySelector('[role=tabpanel]');
  return {
    titles: tabs.map((el) => el.getAttribute('aria-label')),
    selected: tabs.findIndex((el) => el.getAttribute('aria-selected') === 'true'),
    focused: tabs.findIndex((el) => el === focused),
    stops: tabs.filter((el) => el.tabIndex === 0).length,
    panelLabelledBy: panel?.getAttribute('aria-labelledby') ?? null,
    selectedId: tabs.find((el) => el.getAttribute('aria-selected') === 'true')?.id ?? null,
    controls: tabs.flatMap((el) => el.getAttribute('aria-controls') ?? []),
    panelId: panel?.id ?? null,
  };
};

/** What a person can read of a tab, and whether a part that is to be drawn at any width is cut: its characters that are inside every box that clips them and not under an ellipsis, and an ellipsis where a box draws one. */
const VISIBLE = () => {
  const pen = document.createElement('canvas').getContext('2d');
  // The place says more than what tells it from the others, and the title beside it is not whole.
  const early = (tab) => {
    const title = tab.querySelector('[dir="auto"]');
    const cut =
      title.scrollWidth > title.clientWidth + 1 ||
      [...title.children].some((part) => part.scrollWidth > part.clientWidth + 1);
    return (
      cut &&
      [...tab.querySelectorAll('[data-tab-rest]')].some(
        (part) => part.getBoundingClientRect().width > 13,
      )
    );
  };
  const read = (tab) => {
    const root = tab.querySelector('[dir="auto"]').parentElement;
    let text = '';
    const walk = (node, clip, limit) => {
      if (node.nodeType === 3) {
        for (let at = 0; at < node.data.length; at += 1) {
          const range = document.createRange();
          range.setStart(node, at);
          range.setEnd(node, at + 1);
          const box = range.getBoundingClientRect();
          const middle = (box.top + box.bottom) / 2;
          // A letter under an ellipsis has no width in one engine, and its own place in the other.
          if (
            box.width > 0 &&
            box.left >= clip.left - 1 &&
            box.right <= Math.min(clip.right, limit) + 1 &&
            middle > clip.top &&
            middle < clip.bottom
          )
            text += node.data[at];
        }
        return;
      }
      const style = getComputedStyle(node);
      const box = node.getBoundingClientRect();
      const inner =
        style.overflowX === 'visible'
          ? clip
          : {
              left: Math.max(clip.left, box.left),
              right: Math.min(clip.right, box.right),
              top: Math.max(clip.top, box.top),
              bottom: Math.min(clip.bottom, box.bottom),
            };
      const cut = style.textOverflow === 'ellipsis' && node.scrollWidth > node.clientWidth;
      if (cut) pen.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
      const dots = cut ? pen.measureText('…').width : 0;
      const before = getComputedStyle(node, '::before');
      if (
        before.content === '"…"' &&
        parseFloat(before.width) > 6 &&
        (box.top + box.bottom) / 2 > clip.top &&
        (box.top + box.bottom) / 2 < clip.bottom
      )
        text += '…';
      for (const child of node.childNodes)
        walk(child, inner, cut ? Math.min(limit, box.right - dots) : limit);
      const middle = (box.top + box.bottom) / 2;
      if (
        cut &&
        middle > clip.top &&
        middle < clip.bottom &&
        inner.right - inner.left >= dots - 1.5
      )
        text += '…';
    };
    const box = root.getBoundingClientRect();
    walk(
      root,
      {
        left: box.left,
        right: box.right - parseFloat(getComputedStyle(root).paddingInlineEnd),
        top: box.top,
        bottom: box.bottom,
      },
      Infinity,
    );
    return {
      id: tab.dataset.tabId,
      width: Math.round(tab.getBoundingClientRect().width),
      text,
      cut: [...tab.querySelectorAll('[data-tab-place]')].some(
        (part) =>
          part.getBoundingClientRect().right >
          box.right - parseFloat(getComputedStyle(root).paddingInlineEnd) + 1,
      ),
      early: early(tab),
    };
  };
  return [...document.querySelectorAll('[data-shell-part="tab"]')].map(read);
};

/** Tabs that name different connections, from 12 to 2 of them, and 12 pinned (the least room a name has): what a person can read of no two of them is the same, and each says some of its connection. */
async function longNames(browser, engine, viewportName, viewport, origin) {
  const arn = (region, cluster) =>
    `arn:aws:eks:${region}:123456789012:cluster/${cluster}`.padEnd(56, '0');
  const regions = ['us-east-1', 'eu-west-1', 'eu-west-2', 'us-west-2'];
  const places = {
    short: [
      'eks-prod-eu',
      'eks-prod-us',
      'eks-staging-eu',
      'eks-staging-us',
      'gke-prod-eu',
      'gke-prod-us',
      'north',
      'south',
      'demo-1',
      'demo-2',
      'staging-cluster',
      'staging-cluster-2',
    ],
    arn: ['payments-a', 'orders-b', 'web'].flatMap((cluster) =>
      regions.map((region) => arn(region, cluster)),
    ),
  };
  // The everyday case, as narrow as a tab gets: the whole title and what tells the two places apart.
  const pair = ['eks-prod-eu', 'eks-prod-us'];
  const { page: everyday, context: opened } = await open(
    browser,
    fixtureUrl(
      origin,
      `case=titles&pages=${encodeURIComponent(JSON.stringify(['Services', 'Docks', 'Racks', 'Crates'].flatMap((title) => pair.map((scope) => ({ title, scope })))))}`,
    ),
    viewport,
  );
  await sleep(200);
  const said = (await everyday.evaluate(VISIBLE)).map((tab) => tab.text);
  const wanted = ['Services', 'Docks', 'Racks', 'Crates'].flatMap((title) =>
    ['eu', 'us'].map((end) => new RegExp(`^${title}.*…${end}$`)),
  );
  if (said.length !== wanted.length || !wanted.every((words, at) => words.test(said[at])))
    fail(
      `long-names ${engine} ${viewportName} everyday`,
      `eight narrow tabs read ${JSON.stringify(said)}`,
    );
  await opened.close();
  // One cluster in two groups beside another: the group is read, and the cluster's code is one.
  const joint = ['east', 'west'].flatMap((zone) =>
    ['a', 'b'].flatMap((end) =>
      ['checkout', 'back-office'].map((group) => ({
        title: 'Docks',
        group,
        scope: `cluster-${zone}-0123456789-${end}-0123456789-production`,
      })),
    ),
  );
  const { page: beside, context: joined } = await open(
    browser,
    fixtureUrl(origin, `case=titles&pages=${encodeURIComponent(JSON.stringify(joint))}`),
    viewport,
  );
  await sleep(200);
  const drawnPlaces = await beside.evaluate(VISIBLE);
  const codes = drawnPlaces.map((tab) =>
    /(checkout|back-office) · .*\(([\da-f]{4,8})\)$/.exec(tab.text),
  );
  if (
    drawnPlaces.some((tab) => tab.cut) ||
    codes.some((code) => code === null) ||
    new Set(codes.map((code) => code[2])).size !== 4
  )
    fail(
      `long-names ${engine} ${viewportName} groups`,
      `clusters in groups read ${JSON.stringify(drawnPlaces)}`,
    );
  if (SHOTS)
    await beside.screenshot({ path: path.join(SHOTS, `groups-${engine}-${viewportName}.png`) });
  await joined.close();
  const titles = {
    Docks: () => 'Docks',
    Services: () => 'Services',
    Deployments: () => 'Deployments',
    objects: (at) => `payments-worker-${['blue', 'gray'][at % 2]}-api-0 · Worker`,
  };
  for (const [title, titleOf] of Object.entries(titles)) {
    for (const [kind, scopes] of Object.entries(places)) {
      const { page, context, errors } = await open(
        browser,
        fixtureUrl(
          origin,
          `case=titles&pages=${encodeURIComponent(JSON.stringify(scopes.map((scope, at) => ({ title: titleOf(at), scope }))))}`,
        ),
        viewport,
      );
      for (const step of ['pinned', 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2]) {
        const where = `long-names ${engine} ${viewportName} ${title} ${kind} ${step}`;
        await page.evaluate((to) => {
          const tabs = window.__tabs;
          for (const id of tabs.getSnapshot().order) tabs.pin(id, to === 'pinned');
          while (tabs.getSnapshot().order.length > (to === 'pinned' ? 12 : to))
            tabs.close(tabs.getSnapshot().order.at(-1));
        }, step);
        await sleep(60);
        const read = await page.evaluate(VISIBLE);
        if (read.length !== (step === 'pinned' ? 12 : step))
          fail(where, `${read.length} tabs are drawn`);
        if (new Set(read.map((tab) => tab.text)).size !== read.length)
          fail(
            where,
            `two connections are drawn alike: ${JSON.stringify(read.map((tab) => [tab.width, tab.text]))}`,
          );
        if (read.some((tab) => tab.cut))
          fail(
            where,
            `what tells a place from the others is cut: ${JSON.stringify(read.filter((tab) => tab.cut).map((tab) => [tab.width, tab.text]))}`,
          );
        if (read.some((tab) => tab.early))
          fail(
            where,
            `a title is cut beside a place that is drawn further than it must: ${JSON.stringify(read.filter((tab) => tab.early).map((tab) => [tab.width, tab.text]))}`,
          );
        if (read.some((tab) => tab.width < 136))
          fail(where, 'a tab is squeezed under its least width');
        report.long = { ...report.long, [where]: read.map((tab) => `${tab.width} ${tab.text}`) };
        if (SHOTS && (step === 6 || step === 'pinned'))
          await page.screenshot({
            path: path.join(
              SHOTS,
              `long-names-${engine}-${viewportName}-${title}-${kind}-${step}.png`,
            ),
          });
      }
      for (const error of errors)
        fail(`errors long-names ${engine} ${viewportName} ${title} ${kind}`, error);
      await context.close();
    }
  }
}

/** Titles that do not fit their tab: the end of a resource's name is drawn, however short the name is, and a cut name has the color and the type of a title in words. The tab on screen stands on its page and has the ink of that ground: it is left out. */
async function drawnNames(browser, engine, viewportName, viewport, origin) {
  const where = `drawn ${engine} ${viewportName}`;
  const cases = { alone: [undefined], 'beside its twin': ['north-yard', 'south-yard'] };
  for (const [name, scopes] of Object.entries(cases)) {
    const titles = [
      'Docks',
      'WMWMWMWM-0 · Worker',
      'WMWMWMWM-1 · Worker',
      'payments-reconciler-0 · Worker',
    ];
    const pages = scopes.flatMap((scope) => titles.map((title) => ({ title, scope })));
    // More tabs, so that each has its least width.
    while (pages.length < 10) pages.push({ title: `Racks ${pages.length}`, scope: undefined });
    const { page, context, errors } = await open(
      browser,
      fixtureUrl(origin, `case=titles&pages=${encodeURIComponent(JSON.stringify(pages))}`),
      viewport,
    );
    await sleep(300);
    const names = await page.evaluate(
      DRAWN,
      '[data-shell-part="tab"] [role="tab"][aria-selected="false"] [dir="auto"]:first-child',
    );
    report.drawn = { ...report.drawn, [`${where} ${name}`]: names };
    const ends = pages.slice(1).map(({ title }) => /-\d(?= · )/.exec(title)?.[0] ?? '');
    for (const fault of drawnFaults(names, ends)) fail(`${where} ${name}`, fault);
    for (const error of errors) fail(`errors ${where}`, error);
    await context.close();
  }
}

async function keyboard(browser, engine, viewportName, viewport, origin) {
  const where = `keyboard ${engine} ${viewportName}`;
  const { page, context } = await open(
    browser,
    fixtureUrl(origin, 'case=tabs&tabs=5&active=2'),
    viewport,
  );
  const snap = () => page.evaluate(SNAPSHOT);
  const log = {};
  const check = (name, ok, got) => {
    log[name] = got;
    if (!ok) fail(where, `${name}: ${JSON.stringify(got)}`);
  };
  let s = await snap();
  check(
    'one tab stop, on the selected tab',
    s.stops === 1 &&
      s.selected === 1 &&
      s.controls.length === 1 &&
      s.controls[0] === s.panelId &&
      s.panelLabelledBy === s.selectedId,
    s,
  );
  // Tab from the window's start reaches Back, Forward, then the tab on screen: the strip's one stop (the close controls are not stops).
  await page.evaluate(() => document.body.focus());
  const reached = [];
  for (let i = 0; i < 3; i += 1) {
    // WebKit on macOS skips buttons with Tab (Alt+Tab reaches them: the window's own setting, which the native app turns on, N22); everywhere else Tab reaches every control.
    await page.keyboard.press(
      engine === 'webkit' && process.platform === 'darwin' ? 'Alt+Tab' : 'Tab',
    );
    reached.push(
      await page.evaluate(
        () => document.activeElement.getAttribute('aria-label') ?? document.activeElement.tagName,
      ),
    );
  }
  check(
    'Tab reaches Back, Forward, then the tab on screen',
    reached[0] === 'Back' && reached[1] === 'Forward' && /^Page 2/.test(reached[2]),
    reached,
  );
  await page.keyboard.press('ArrowRight');
  s = await snap();
  check('ArrowRight moves the focus and selects nothing', s.focused === 2 && s.selected === 1, s);
  await page.keyboard.press('End');
  s = await snap();
  check('End focuses the last tab', s.focused === 4 && s.selected === 1, s);
  await page.keyboard.press('ArrowRight');
  s = await snap();
  check('ArrowRight from the last wraps to the first', s.focused === 0 && s.selected === 1, s);
  await page.keyboard.press('ArrowLeft');
  s = await snap();
  check('ArrowLeft from the first wraps to the last', s.focused === 4, s);
  await page.keyboard.press('Home');
  await page.keyboard.press('Enter');
  s = await snap();
  check(
    'Home then Enter selects the first tab',
    s.selected === 0 && s.focused === 0 && s.panelLabelledBy === s.selectedId,
    s,
  );
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('Space');
  s = await snap();
  check('ArrowRight then Space selects the second', s.selected === 1 && s.stops === 1, s);
  await page.keyboard.press('Delete');
  s = await snap();
  check(
    'Delete closes the focused tab and puts the focus on its right neighbour',
    s.titles.length === 4 &&
      !s.titles.some((title) => /^Page 2/.test(title ?? '')) &&
      s.focused === 1 &&
      s.selected === 1,
    s,
  );
  await page.keyboard.press('End');
  await page.keyboard.press('Backspace');
  s = await snap();
  check(
    'Backspace on the last tab closes it and the focus goes to the left neighbour',
    s.titles.length === 3 && s.focused === 2,
    s,
  );
  // The chords: the native one is Control or Command, and the web alternate Control and Option on any platform.
  await page.evaluate(() => document.body.focus());
  await page.keyboard.press('ControlOrMeta+Digit1');
  s = await snap();
  check('Command or Control and 1 jump to the first tab', s.selected === 0, s);
  await page.keyboard.press('ControlOrMeta+Digit9');
  s = await snap();
  check('Command or Control and 9 jump to the last tab', s.selected === s.titles.length - 1, s);
  await page.keyboard.press('Control+Alt+Digit2');
  s = await snap();
  check('Control Option and 2 jump to the second tab (the web alternate)', s.selected === 1, s);
  await page.keyboard.press('ControlOrMeta+KeyW');
  s = await snap();
  check('Command or Control and W close the tab on screen', s.titles.length === 2, s);
  await page.keyboard.press('Control+Alt+KeyW');
  s = await snap();
  check('Control Option and W close it too', s.titles.length === 1, s);
  // The close control and the middle button, and the new-tab control.
  await page.click('[aria-label="New tab"]');
  await page.click('[aria-label="New tab"]');
  s = await snap();
  check(
    'the new-tab control opens a tab after the tab on screen and shows it',
    s.titles.length === 3 && s.selected === 2,
    s,
  );
  const box = await (await page.$('[data-shell-part="tab"] [role=tab]')).boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2, { button: 'middle' });
  s = await snap();
  check('a middle click closes the tab', s.titles.length === 2, s);
  await page.click('[data-shell-part="tab"] button[aria-hidden="true"]');
  s = await snap();
  check('the close control closes the tab', s.titles.length === 1, s);
  // F6 from nothing enters the top row on the tab on screen; Back and Forward walk the history of the tab on screen (the page opened a second route through the strip's `+` and a third).
  report.keyboard[`${engine} ${viewportName}`] = log;
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
async function drag(browser, engine, viewportName, viewport, origin) {
  const where = `drag ${engine} ${viewportName}`;
  const { page, context, errors } = await open(
    browser,
    fixtureUrl(origin, 'case=tabs&tabs=5'),
    viewport,
  );
  // The gestures below are on five faces that are all on screen: the scope track beside the strip is given to it, as five faces of 136 px do not fit beside the track at 1280.
  await page.addStyleTag({ content: '[data-shell-part="scopeTrack"] { flex: 0 0 0 !important; }' });
  const log = {};
  const check = (name, ok, got) => {
    log[name] = got;
    if (!ok) fail(where, `${name}: ${JSON.stringify(got)}`);
  };
  const settle = () =>
    page.evaluate(
      () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
    );
  // The window's first two tabs are pinned. What the probe reads: the strip as the model has it (the pinned tabs starred), the faces' rectangles, and what a drag has drawn.
  await page.evaluate(() => {
    const [first, second] = window.__tabs.getSnapshot().order;
    window.__tabs.pin(first, true);
    window.__tabs.pin(second, true);
  });
  await settle();
  const order = () =>
    page.evaluate(() => {
      const { order: ids, tabs } = window.__tabs.getSnapshot();
      return ids
        .map((id) => `${tabs[id].face.title}${tabs[id].flags.pinned ? '*' : ''}`)
        .join(', ');
    });
  const faces = () =>
    page.evaluate(() =>
      [...document.querySelectorAll('[data-shell-part="tabStrip"] [data-shell-part="tab"]')].map(
        (el) => el.getBoundingClientRect().toJSON(),
      ),
    );
  const paint = (token) =>
    page.evaluate((name) => {
      const el = document.createElement('i');
      el.style.backgroundColor = `var(${name})`;
      document.body.append(el);
      const fill = getComputedStyle(el).backgroundColor;
      el.remove();
      return fill;
    }, token);
  const drawn = async () => {
    await settle();
    return page.evaluate(() => {
      const box = (el) => el.getBoundingClientRect().toJSON();
      const layer = document.querySelector('[data-shell-part="tabDrag"]');
      const source = document.querySelector('[data-dragging]');
      const ghost = layer?.querySelector('[data-shell-part="tabGhost"]');
      return {
        window: document
          .querySelector('[data-shell-part="window"]')
          .hasAttribute('data-tab-dragging'),
        root: document.documentElement.hasAttribute('data-tab-dragging'),
        source: source?.querySelector('[role=tab]').getAttribute('aria-label') ?? null,
        layer:
          layer === null
            ? null
            : {
                open: layer.matches(':popover-open'),
                marker: !layer.querySelector('[data-shell-part="tabMarker"]').hidden,
                picture: ghost && !ghost.hidden ? box(ghost) : null,
              },
      };
    });
  };
  /** Presses on the face `index`, travels to (x, y) and waits for the frame that draws the drag. The release is the caller's. */
  const take = async (index, x, y) => {
    const face = (await faces())[index];
    await page.mouse.move(face.x + face.width / 2, face.y + face.height / 2);
    await page.mouse.down();
    await page.mouse.move(x, y, { steps: 8 });
    return drawn();
  };
  const rest = 'Page 1*, Page 2*, Page 3, Page 4, Page 5';
  let r = await faces();
  const y = r[0].y + r[0].height / 2;
  // The middle of Page 5 over the gap on the pinned side of the separator, 1 px from Page 2: the tab itself is there, the order is still the model's own, and Page 3 and Page 4 have made room.
  // A whole pixel: the engine gives the pointer's place in whole pixels, and the faces' edges need not be on one.
  const gap = Math.ceil(r[1].right) + 1;
  /** What a tab is painted with: its own fill, and that of what it stands on. */
  const fillsOf = (selector) =>
    page.evaluate((which) => {
      const tab = document.querySelector(which);
      return (
        tab &&
        [tab, tab.querySelector('[data-slide-part="ground"]')].map((one) =>
          one === null ? 'nothing' : getComputedStyle(one).backgroundColor,
        )
      );
    }, selector);
  const chosen = await fillsOf('[data-shell-part="tab"][data-active]');
  let d = await take(4, gap, y);
  check(
    'a press moved past the threshold is a drag: the window and the face are marked, <html> is not',
    d.window && !d.root && d.source === 'Page 5',
    d,
  );
  check(
    "the layer is in the top layer with no copy of the tab and no marker, and the order is the model's own",
    d.layer?.open === true &&
      d.layer.picture === null &&
      !d.layer.marker &&
      (await order()) === rest,
    [d.layer, await order()],
  );
  await page.waitForTimeout(250);
  const now = await faces();
  const held = gap - (r[4].x + r[4].width / 2);
  check(
    'the tab goes with the pointer that holds it, as wide as it was',
    Math.abs(now[4].x - r[4].x - held) < 1.1 && Math.abs(now[4].width - r[4].width) < 0.1,
    [now[4], r[4], held],
  );
  const step = r[4].x - r[3].x;
  check(
    'those that it passed have made room, and no other moved',
    [0, 0, step, step].every((by, at) => Math.abs(now[at].x - r[at].x - by) < 0.6),
    now.map(({ x }, at) => x - r[at].x),
  );
  // The press put it on screen, which is all that it is painted by: what the one on screen looked like before.
  const dragged = await fillsOf('[data-shell-part="tab"][data-dragging]');
  check(
    'the tab looks as the one on screen does',
    chosen?.some((fill) => /^rgb\(/.test(fill)) === true &&
      JSON.stringify(dragged) === JSON.stringify(chosen),
    [chosen, dragged],
  );
  await page.mouse.up();
  d = await drawn();
  check(
    'a release on the pinned side of the separator pins the tab there, and the drag leaves nothing behind',
    (await order()) === 'Page 1*, Page 2*, Page 5*, Page 3, Page 4' &&
      d.layer === null &&
      !d.window &&
      d.source === null,
    [await order(), d],
  );
  // Page 5 over the gap on the other side of the separator, 1 px from Page 3: it is unpinned and stays beside the separator. The places are read once the row is at rest: a drag on its way is `again` in strip-geometry-probe.mjs.
  await page.waitForTimeout(250);
  r = await faces();
  await take(2, r[3].x - 1, y);
  await page.mouse.up();
  check(
    'a release on the other side of the separator unpins the tab',
    (await order()) === 'Page 1*, Page 2*, Page 5, Page 3, Page 4',
    await order(),
  );
  await page.waitForTimeout(250);
  // Escape puts the tab back, and the release that follows does nothing; so does a release 40 px below the row, where a picture of it goes with the pointer.
  r = await faces();
  await take(4, r[0].x + 4, y);
  await page.keyboard.press('Escape');
  await page.mouse.up();
  d = await drawn();
  check(
    'Escape puts the tab back and leaves nothing behind',
    (await order()) === 'Page 1*, Page 2*, Page 5, Page 3, Page 4' &&
      d.layer === null &&
      !d.window &&
      d.source === null,
    [await order(), d],
  );
  // It slides home first: before that another part of the row stands in its place.
  await page.waitForTimeout(250);
  d = await take(4, r[0].x + 4, r[0].y + r[0].height + 40);
  check(
    'past the band below the row a picture as big as the tab goes with the pointer',
    Math.abs((d.layer?.picture?.width ?? 0) - r[4].width) < 0.6 &&
      Math.abs(d.layer.picture.height - r[4].height) < 0.6 &&
      Math.abs(d.layer.picture.y - (r[0].y + r[0].height + 40 - r[4].height / 2)) < 1.1,
    d.layer,
  );
  await page.mouse.up();
  check(
    'a release there puts the tab back',
    (await order()) === 'Page 1*, Page 2*, Page 5, Page 3, Page 4',
    await order(),
  );
  for (const error of errors) fail(`errors ${where}`, error);
  report.drag[`${engine} ${viewportName}`] = log;
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
async function a11y(browser, engine, viewportName, viewport, origin, axe) {
  const cases = [
    ['strip, 3 tabs', fixtureUrl(origin, 'case=tabs&tabs=3')],
    ['strip, 30 tabs', fixtureUrl(origin, 'case=tabs&tabs=30')],
    ['host', hostUrl(origin, 'dataMs=50&nodesMs=50&loadMs=50')],
  ];
  for (const [label, url] of cases) {
    const { page, context } = await open(browser, url, viewport);
    await sleep(700);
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
    report.a11y[`${engine} ${viewportName} ${label}`] = result;
    for (const violation of result) {
      const text = `${violation.id} (${violation.impact}, ${violation.nodes}): ${violation.first}`;
      if (violation.impact === 'serious' || violation.impact === 'critical')
        fail(`a11y ${engine} ${viewportName} ${label}`, text);
      else report.notes.push(`a11y ${engine} ${viewportName} ${label}: ${text}`);
    }
    await context.close();
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
/** What a tab switch costs in commits: the development build, with React's profiler counting every commit of the tree. */
async function counts(browser, engine, viewportName, viewport, originDev) {
  const where = `counts ${engine} ${viewportName}`;
  const { page, context } = await open(
    browser,
    fixtureUrl(originDev, 'case=tabs&tabs=5&active=1'),
    viewport,
  );
  await sleep(300);
  const commits = () => page.evaluate(() => window.__commits.length);
  const clickTab = async (index) => {
    const before = await commits();
    await page.locator(STRIP_TABS).nth(index).click();
    await sleep(200);
    return (await commits()) - before;
  };
  const switchCost = await clickTab(2);
  const again = await clickTab(3);
  const same = await clickTab(3);
  const key = await (async () => {
    const before = await commits();
    await page.keyboard.press('ArrowRight');
    await sleep(100);
    return (await commits()) - before;
  })();
  report.counts[`${engine} ${viewportName}`] = {
    'switch to another tab': switchCost,
    'and to a third': again,
    'the tab already on screen': same,
    'a roving arrow key': key,
  };
  // Two commits, since #1413 (three before it, and the same in both engines at both viewports). [INFERENCE] the switch itself and the deferred render of the Activity boundary; more would be a page rendering for a tab it does not belong to.
  if (switchCost !== 2) fail(where, `a tab switch is ${switchCost} commits, wanted 2`);
  if (again !== 2) fail(where, `a second tab switch is ${again} commits, wanted 2`);
  if (same !== 0) fail(where, `a click on the tab on screen is ${same} commits, wanted 0`);
  if (key !== 1)
    fail(where, `a roving arrow key is ${key} commits, wanted 1 (the focus is state of the strip)`);
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
async function keepAlive(browser, engine, viewportName, viewport, origin) {
  const where = `keep-alive ${engine} ${viewportName}`;
  const { page, context, errors } = await open(
    browser,
    hostUrl(origin, 'rows=500&dataMs=50&nodesMs=50&loadMs=50&inventoryMs=20'),
    viewport,
  );
  await page.waitForSelector('[role=region][aria-label="Widgets"] tbody tr');
  const log = {};
  const slots = () =>
    page.evaluate(() =>
      [...document.querySelectorAll('[data-page-slot]')].map((el) => ({
        id: el.dataset.tabId,
        display: getComputedStyle(el).display,
        size: el.getBoundingClientRect().height,
        nodes: el.querySelectorAll('*').length,
      })),
    );
  // Tab 1 is Widgets, with 500 rows. Type in its search and scroll what it leaves (the search narrows the list, which clamps an offset); open a second tab on Gadgets by Control or Command click (a background tab), then Clock.
  const region = page.locator('[role=region][aria-label="Widgets"]').first();
  await page.getByRole('searchbox', { name: 'Search Widgets' }).first().fill('widget-04');
  await sleep(300);
  await region.evaluate((el) => {
    el.scrollTop = 1000;
  });
  await sleep(200);
  const scrolledTo = await region.evaluate((el) => el.scrollTop);
  if (scrolledTo !== 1000)
    fail(
      where,
      `the list cannot be scrolled to 1000 px (it is at ${scrolledTo}): the premise of the offset check does not hold`,
    );
  await page.getByRole('treeitem', { name: 'Gadgets' }).click({ modifiers: ['ControlOrMeta'] });
  await page.getByRole('treeitem', { name: 'Clock' }).click({ modifiers: ['ControlOrMeta'] });
  await page.waitForFunction(
    (selector) => document.querySelectorAll(selector).length === 3,
    STRIP_TABS,
  );
  const tabs = page.locator(STRIP_TABS);
  log.tabs = await tabs.evaluateAll((all) => all.map((el) => el.getAttribute('aria-label')));
  // The list as the user left it, before leaving.
  const state0 = await page.evaluate(() => ({
    search:
      document.querySelector('[role=tabpanel] input[type=search], [role=tabpanel] input')?.value ??
      null,
    rows: document.querySelectorAll('[role=region][aria-label="Widgets"] tbody tr').length,
  }));
  // Switch to Clock: its timer runs; switch back and forth: it stops while hidden and takes up again.
  await tabs.nth(2).click();
  await sleep(300);
  const t1 = await page.evaluate(() => window.__ticks.alpha ?? 0);
  await sleep(200);
  const t2 = await page.evaluate(() => window.__ticks.alpha ?? 0);
  await tabs.nth(0).click();
  await sleep(100);
  const hiddenFrom = await page.evaluate(() => window.__ticks.alpha ?? 0);
  await sleep(400);
  const hiddenTo = await page.evaluate(() => window.__ticks.alpha ?? 0);
  await tabs.nth(2).click();
  await sleep(300);
  const resumed = await page.evaluate(() => window.__ticks.alpha ?? 0);
  log.timer = {
    visibleGrowth: t2 - t1,
    hiddenGrowth: hiddenTo - hiddenFrom,
    resumedGrowth: resumed - hiddenTo,
  };
  if (t2 - t1 < 3)
    fail(
      where,
      `the clock page's timer did not run while it was on screen (${t2 - t1} ticks in 200 ms)`,
    );
  if (hiddenTo - hiddenFrom !== 0)
    fail(where, `a hidden page's timer ran: ${hiddenTo - hiddenFrom} ticks in 400 ms`);
  if (resumed - hiddenTo < 3)
    fail(
      where,
      `the timer did not take up again when the page came back (${resumed - hiddenTo} ticks in 300 ms)`,
    );
  // Back to the list: it is where it was.
  await tabs.nth(0).click();
  await sleep(300);
  const state1 = await page.evaluate(() => ({
    search:
      document.querySelector('[role=tabpanel] input[type=search], [role=tabpanel] input')?.value ??
      null,
    rows: document.querySelectorAll('[role=region][aria-label="Widgets"] tbody tr').length,
  }));
  const scrolledBack = await region.evaluate((el) => el.scrollTop);
  log.list = { scrolledTo, scrolledBack, state0, state1 };
  if (Math.abs(scrolledBack - scrolledTo) > 1)
    fail(
      where,
      `the list's scroll offset was ${scrolledTo} and is ${scrolledBack} after a switch away and back`,
    );
  if (state1.search !== state0.search)
    fail(where, `the search text was "${state0.search}" and is "${state1.search}"`);
  // The list is drawn at the offset it was left at: its rows are the ones for that offset, not the top.
  const firstRow = await page.evaluate(
    () => document.querySelector('[role=region][aria-label="Widgets"] tbody tr')?.textContent ?? '',
  );
  log.firstRow = firstRow;
  // Hidden pages: not drawn, kept.
  const all = await slots();
  log.slots = all;
  const hidden = all.filter((slot) => slot.display === 'none');
  // Two pages are mounted: the one on screen and Clock, which was shown. Gadgets was opened in the background and was never shown, so it has no page (S32: a tab that was not shown is not rendered).
  if (all.length !== 2 || hidden.length !== 1 || hidden.some((slot) => slot.size !== 0))
    fail(where, `slots: ${JSON.stringify(all)}`);
  if (hidden.some((slot) => slot.nodes === 0)) fail(where, 'a hidden page lost its DOM');
  // The cap: five pages mounted, then the least recently shown is unmounted. Open four more tabs.
  for (let i = 0; i < 4; i += 1) await anotherWidgets(page);
  await sleep(300);
  const capped = await slots();
  log.cap = { tabs: await tabs.count(), mounted: capped.length };
  if (log.cap.tabs !== 7 || capped.length !== 5)
    fail(where, `7 tabs should keep 5 pages mounted, got ${JSON.stringify(log.cap)}`);
  for (const error of errors) fail(`errors ${where}`, error);
  report.keepAlive[`${engine} ${viewportName}`] = log;
  await context.close();
}

/** Another tab of the list, in front: Command, or Control, and Shift held on its entry in the sidebar. */
const anotherWidgets = (page) =>
  page.click('[role=treeitem]:has-text("Widgets")', { modifiers: ['ControlOrMeta', 'Shift'] });

/** How long a switch takes, with a list of 500 rows mounted in the tab that is left and in the one that is reached: from the click to the frame after it is presented. Recorded for a budget proposal, never judged. */
async function switchTimes(browser, engine, viewportName, viewport, origin) {
  const { page, context } = await open(
    browser,
    hostUrl(origin, 'rows=500&dataMs=50&nodesMs=50&loadMs=50&inventoryMs=20'),
    viewport,
  );
  await page.waitForSelector('[role=region][aria-label="Widgets"] tbody tr');
  await anotherWidgets(page);
  await page.waitForFunction(
    (selector) => document.querySelectorAll(selector).length === 2,
    STRIP_TABS,
  );
  await page.waitForSelector(
    '[data-page-slot]:not([style*="none"]) [role=region][aria-label="Widgets"] tbody tr',
  );
  await sleep(300);
  const samples = await page.evaluate(async () => {
    const tabs = [...document.querySelectorAll('[data-shell-part="tabStrip"] [role=tab]')];
    const frame = () =>
      new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const out = [];
    for (let i = 0; i < 24; i += 1) {
      const target = tabs[(i + 1) % 2];
      const t0 = performance.now();
      target.click();
      const t1 = performance.now();
      await frame();
      const t2 = performance.now();
      out.push({ handler: t1 - t0, shown: t2 - t0 });
      await new Promise((resolve) => setTimeout(resolve, 60));
    }
    return out;
  });
  const sorted = (key) =>
    samples
      .slice(4)
      .map((s) => s[key])
      .sort((a, b) => a - b);
  const pick = (list, p) =>
    Math.round(list[Math.min(list.length - 1, Math.floor(list.length * p))] * 10) / 10;
  report.switchTimes[`${engine} ${viewportName}`] = {
    handlerMedian: pick(sorted('handler'), 0.5),
    handlerP95: pick(sorted('handler'), 0.95),
    shownMedian: pick(sorted('shown'), 0.5),
    shownP95: pick(sorted('shown'), 0.95),
    samples: samples.length - 4,
  };
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
const MUST_NOT_MOVE = [
  'window',
  'topRow',
  'safeArea',
  'frame',
  'rail',
  'sidebar',
  'sidebarHeader',
  'island',
  'page',
  'statusBar',
];

/**
 * The window as it opens: nothing but the frame in the first frame, then the plugins arrive. No region moves, and every one is in the first frame. `expected`, for the cases that say what the
 * window ends on (S2a, S3a): the rail's entries in the order the plugins declare (the entry of the plugin that is current marked with a star), the sidebar's name, how many tabs (default 1), whether
 * the page's rows are drawn (default: when there is a tab), whether the empty window's home is (`home`) and whether the page publishes scope (`lane`, default true). A plugin that registers
 * late moves no entry that is drawn either: the rail is listed once every plugin has settled, and the sidebar comes with it. `sidebar: null` is a window that ends with none: with no tab it never reserves one, and `reserved`
 * says that it did, for a tab whose plugin turned out not to be installed, so the page then takes the room.
 */
async function load(browser, engine, viewportName, viewport, origin, query, label, expected) {
  const where = `load ${engine} ${viewportName} ${label}`;
  const want = { tabs: 1, rows: undefined, home: false, lane: true, ...expected };
  const still =
    want.sidebar === null
      ? MUST_NOT_MOVE.filter(
          (name) =>
            !name.startsWith('sidebar') &&
            !(want.reserved === true && ['island', 'page'].includes(name)),
        )
      : MUST_NOT_MOVE;
  const { page, context, errors } = await open(browser, hostUrl(origin, query), viewport, {
    init: `${SAMPLER}; window.__probeFrames = 150;`,
  });
  await sleep(2800);
  const result = await page.evaluate(() => ({
    ...window.__probe,
    tabs: document.querySelectorAll('[data-shell-part="tabStrip"] [role=tab]').length,
    entries: document.querySelectorAll('[role=treeitem]').length,
    rows: document.querySelectorAll('tbody tr').length,
    home: document.querySelector('[data-shell-part="home"]') !== null,
    lane: document.querySelector('[data-shell-region="topRow"] [data-shell-part="lane"]') !== null,
    unavailable: /This plugin is not installed, or is turned off\./.test(
      document.body.textContent ?? '',
    ),
    kept: Object.keys(window.sessionStorage).filter((key) => key.includes(':session.invalid.'))
      .length,
    notes: window.__sessionNotes ?? [],
    rail: [
      ...document.querySelectorAll(
        '[data-shell-part="rail"] [role="group"][aria-label="Plugins"] button',
      ),
    ].map(
      (button) =>
        `${button.getAttribute('aria-label')}${button.getAttribute('aria-current') === 'true' ? '*' : ''}`,
    ),
    sidebar:
      document.querySelector('[data-shell-region="sidebar"]')?.getAttribute('aria-label') ?? null,
  }));
  report.load[`${engine} ${viewportName} ${label}`] = {
    frames: result.frames,
    first: result.first,
    moves: result.moves,
    gone: result.gone,
    layoutShift: result.layoutShift,
    shiftSources: result.shiftSources,
    tabs: result.tabs,
    entries: result.entries,
    rows: result.rows,
    home: result.home,
    rail: result.rail,
    sidebar: result.sidebar,
    notes: result.notes,
  };
  const rows = want.rows ?? want.tabs > 0;
  if (
    result.tabs !== want.tabs ||
    (rows && (result.entries === 0 || result.rows === 0)) ||
    result.home !== want.home
  ) {
    fail(
      where,
      `the load did not end as it should in the time given: ${result.tabs} tabs (wanted ${want.tabs}), ${result.entries} entries, ${result.rows} rows, home ${result.home} (wanted ${want.home})`,
    );
  }
  if (result.lane !== want.lane || (!want.lane && result.first.lane !== undefined))
    fail(
      where,
      `scope ${result.lane}, first seen at ${result.first.lane}, wanted ${want.lane} with no placeholder`,
    );
  const moved = result.moves.filter((move) => still.includes(move.part) || move.part === 'lane');
  if (moved.length > 0)
    fail(where, `${moved.length} regions moved: ${JSON.stringify(moved.slice(0, 4))}`);
  const late = still.filter((name) => result.first[name] !== result.first.window);
  if (late.length > 0)
    fail(
      where,
      `regions not in the first frame: ${late.map((name) => `${name} at ${result.first[name]}`).join(', ')}`,
    );
  if (result.gone.some((gone) => still.includes(gone.part) || gone.part === 'lane'))
    fail(where, `a region went away: ${JSON.stringify(result.gone)}`);
  if (want.reserved !== true && result.layoutShift !== null && result.layoutShift > 0)
    fail(where, `layout shift ${result.layoutShift} from ${result.shiftSources.join(', ')}`);
  if (expected !== undefined) {
    if (expected.rail !== undefined && result.rail.join() !== expected.rail.join())
      fail(where, `the rail lists ${result.rail.join(', ')}, wanted ${expected.rail.join(', ')}`);
    if (expected.sidebar !== undefined && result.sidebar !== expected.sidebar)
      fail(where, `the sidebar is "${result.sidebar}", wanted "${expected.sidebar}"`);
    const pushed = result.moves.filter((move) => move.part.startsWith('rail:'));
    if (expected.rail !== undefined && pushed.length > 0)
      fail(
        where,
        `${pushed.length} entries of the rail moved: ${JSON.stringify(pushed.slice(0, 4))}`,
      );
    if (expected.unavailable !== undefined && result.unavailable !== expected.unavailable)
      fail(
        where,
        `the page says the plugin is not installed: ${result.unavailable}, wanted ${expected.unavailable}`,
      );
    if (expected.kept !== undefined && result.kept !== expected.kept)
      fail(where, `${result.kept} texts kept aside, wanted ${expected.kept}`);
    if (expected.notes !== undefined && result.notes.length !== expected.notes)
      fail(where, `${result.notes.length} notes on the console, wanted ${expected.notes}`);
  }
  for (const error of errors) fail(`errors ${where}`, error);
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
/** What the sidebar's rows are, by the id of their entry: the row, its glyph, its label and the label's text, the count slot and the digits in it, and whether the label is cut. Code that runs in the page. */
const READ_ROWS = () => {
  const r2 = (value) => Math.round(value * 100) / 100;
  const rect = (el) => {
    if (!el) return null;
    const box = el.getBoundingClientRect();
    return [r2(box.x), r2(box.y), r2(box.width), r2(box.height)];
  };
  return Object.fromEntries(
    [...document.querySelectorAll('[role=treeitem]')].map((row) => {
      const label = row.querySelector('[data-ov-part="label"]');
      const slot = row.querySelector('[data-ov-part="count"]');
      const digits = document.createRange();
      if (slot !== null) digits.selectNodeContents(slot);
      const text = document.createRange();
      if (label !== null) text.selectNodeContents(label);
      return [
        row.getAttribute('data-ov-id'),
        {
          row: rect(row),
          glyph: rect(row.querySelector('[data-ov-part="glyph"]')),
          label: rect(label),
          labelText:
            label === null
              ? null
              : [
                  r2(text.getBoundingClientRect().x),
                  r2(text.getBoundingClientRect().y),
                  r2(text.getBoundingClientRect().width),
                  r2(text.getBoundingClientRect().height),
                ],
          slot: rect(slot),
          digits:
            slot === null || slot.textContent.trim() === ''
              ? null
              : [
                  r2(digits.getBoundingClientRect().x),
                  r2(digits.getBoundingClientRect().y),
                  r2(digits.getBoundingClientRect().width),
                  r2(digits.getBoundingClientRect().height),
                ],
          text: slot === null ? null : slot.textContent.trim(),
          cut: label ? label.scrollWidth > label.clientWidth : false,
        },
      ];
    }),
  );
};

/** The room of two digits, which the slot of a count holds while it is empty. */
const SLOT = 14;

/**
 * A count that arrives in the sidebar moves nothing (Q2a). The host fixture's plugin declares the slot of two entries in its skeleton (`count: null`) and answers `nodesMs` later with an estimate for one ("~25") and an exact
 * number for the other ("1"); the third entry has no count and no slot. The rows are read before and after: the row, the glyph and the label's text are the rectangles they were (0.01 px), the label is cut or not
 * as it was, the slot holds two digits and ends where it did, the layout-shift observer (Chromium) reads 0 over the arrival, and the digits end where the mock's count ends (7 px inside the row's end). The host's own report is read too: the
 * groups of the tree that are open on screen are what the plugin's hook was told, and they follow the user's clicks on the group.
 */
async function arrival(browser, engine, viewportName, viewport, origin) {
  const where = `arrival ${engine} ${viewportName}`;
  const query = `nodesMs=1500&dataMs=50&loadMs=50&inventoryMs=20${CONTROL === 'slot-undeclared' ? '&counts=late' : ''}`;
  const { page, context, errors } = await open(browser, hostUrl(origin, query), viewport, {
    init: `${SAMPLER}; window.__probeFrames = 600;`,
  });
  await page.waitForSelector('[role=treeitem][data-ov-id="widgets"]');
  // The perturbation of a tree that does not hold the slot, laid over the page once the entries are there.
  if (CONTROL === 'slot-width')
    await page.addStyleTag({
      content: '[data-ov-part="count"] { min-inline-size: 0 !important; }',
    });
  await sleep(150);
  const before = await page.evaluate(READ_ROWS);
  if (before.widgets?.text !== '' && before.widgets?.text !== null) {
    fail(
      where,
      `the counts had arrived (${JSON.stringify(before.widgets?.text)}) before the skeleton was read: the probe measured nothing`,
    );
    await context.close();
    return;
  }
  await page.evaluate(() => {
    window.__probe.layoutShift = window.__probe.layoutShift === null ? null : 0;
    window.__probe.shiftSources = [];
  });
  await page.waitForFunction(
    () =>
      (document.querySelector('[role=treeitem][data-ov-id="widgets"] [data-ov-part="count"]')
        ?.textContent ?? '') !== '',
    null,
    { timeout: 15_000 },
  );
  await sleep(400);
  const after = await page.evaluate(READ_ROWS);
  const shift = await page.evaluate(() => ({
    layoutShift: window.__probe.layoutShift,
    shiftSources: window.__probe.shiftSources,
  }));
  report.arrival[`${engine} ${viewportName}`] = { before, after, ...shift };

  const same = (a, b) =>
    a !== null && b !== null && a.every((value, index) => Math.abs(value - b[index]) <= 0.01);
  for (const id of ['widgets', 'gadgets', 'clock']) {
    const was = before[id];
    const now = after[id];
    if (was === undefined || now === undefined) {
      fail(
        where,
        `the entry "${id}" is not in the sidebar (${was === undefined ? 'before' : 'after'} its count arrived)`,
      );
      continue;
    }
    for (const part of ['row', 'glyph'])
      if (!same(was[part], now[part]))
        fail(
          where,
          `the ${part} of "${id}" moved when its count arrived: ${JSON.stringify(was[part])} then ${JSON.stringify(now[part])}`,
        );
    // The box of the label ends where the digits begin; its words are what a reader sees.
    if (!same(was.labelText, now.labelText) || was.cut !== now.cut) {
      fail(
        where,
        `the label of "${id}" moved or was cut when its count arrived: its text ${JSON.stringify(was.labelText)} then ${JSON.stringify(now.labelText)}, cut ${String(was.cut)} then ${String(now.cut)}`,
      );
    }
    if (
      (was.slot === null) !== (now.slot === null) ||
      (was.slot !== null &&
        now.slot !== null &&
        (was.slot[2] < SLOT || !same([was.slot[0] + was.slot[2]], [now.slot[0] + now.slot[2]])))
    )
      fail(
        where,
        `the count slot of "${id}" was not held, or ends elsewhere when its count arrived: ${JSON.stringify(was.slot)} then ${JSON.stringify(now.slot)}`,
      );
  }
  // What was drawn: "~25" (an estimate: the tilde is drawn, the digits are the grouped number), "1", and nothing for the entry that has no slot.
  const wanted = { widgets: '~25', gadgets: '1', clock: null };
  if (CONTROL === '') {
    for (const [id, text] of Object.entries(wanted))
      if (after[id]?.text !== text)
        fail(
          where,
          `the count of "${id}" reads ${JSON.stringify(after[id]?.text)}, wanted ${JSON.stringify(text)}`,
        );
    if (before.widgets?.slot === null || before.gadgets?.slot === null)
      fail(
        where,
        'the slot was not there before the count arrived: the skeleton declares it and the host holds it from the first frame',
      );
    if (before.clock?.slot !== null || after.clock?.slot !== null)
      fail(where, 'an entry that declares no count has a slot');
    // The digits end where the mock's count ends: the mock's row ends 7 px after its count (row padding), and so does this row (its last track).
    for (const id of ['widgets', 'gadgets']) {
      const row = after[id]?.row;
      const digits = after[id]?.digits;
      if (
        row === null ||
        row === undefined ||
        digits === null ||
        digits === undefined ||
        Math.abs(row[0] + row[2] - 7 - (digits[0] + digits[2])) > 1
      )
        fail(
          where,
          `the digits of "${id}" do not end 7 px inside the row: row ${JSON.stringify(row)}, digits ${JSON.stringify(digits)}`,
        );
    }
    if (shift.layoutShift !== null && shift.layoutShift > 0)
      fail(
        where,
        `layout shift ${shift.layoutShift} from ${shift.shiftSources.join(', ')} while the counts arrived`,
      );
    if (shift.layoutShift === null)
      report.notes.push(
        `${where}: no layout-shift observer in this engine; the rectangles above are what it checks`,
      );
  }

  // The host tells the plugin's hook which groups are open on screen, and follows the user: the group of the page on screen is open when the tree mounts, a click on it closes it, a second opens it. The list
  // changes only when the groups do (a render of the host is not a change): no list is told twice in a row.
  if (CONTROL === '') {
    const told = () => page.evaluate(() => window.__sidebarOpen ?? []);
    const waitFor = (list) =>
      page
        .waitForFunction(
          (wanted) => JSON.stringify((window.__sidebarOpen ?? []).at(-1)) === wanted,
          JSON.stringify(list),
          { timeout: 5000 },
        )
        .then(
          () => true,
          () => false,
        );
    if (!(await waitFor(['group'])))
      fail(
        where,
        `the hook was not told that the group of the page on screen is open: ${JSON.stringify(await told())}`,
      );
    await page.getByRole('treeitem', { name: 'Group' }).click();
    if (!(await waitFor([])))
      fail(
        where,
        `the hook was not told that the group was closed: ${JSON.stringify(await told())}`,
      );
    if ((await page.locator('[role=treeitem][data-ov-id="widgets"]').count()) !== 0)
      fail(where, 'the entries of a closed group are on screen');
    await page.getByRole('treeitem', { name: 'Group' }).click();
    if (!(await waitFor(['group'])))
      fail(
        where,
        `the hook was not told that the group was opened again: ${JSON.stringify(await told())}`,
      );
    const list = await told();
    report.arrival[`${engine} ${viewportName}`].told = list;
    if (
      list.some(
        (open, index) => index > 0 && JSON.stringify(open) === JSON.stringify(list[index - 1]),
      )
    )
      fail(where, `the hook was told the same groups twice in a row: ${JSON.stringify(list)}`);
  }
  for (const error of errors) fail(`errors ${where}`, error);
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
const production = await serveFixtures(buildFixtures('production'));
const development = await serveFixtures(buildFixtures('development'));
const axe = readFileSync(AXE, 'utf8');

for (const engineName of engineNames) {
  const browser = await launch(engineName);
  for (const viewportName of viewportNames) {
    const viewport = NATIVE_VIEWPORTS[viewportName];
    if (CONTROL !== '') {
      await (PERTURBATIONS[CONTROL].phase === 'lane' ? laneInvariance : arrival)(
        browser,
        engineName,
        viewportName,
        viewport,
        production.origin,
      );
      continue;
    }
    await parity(browser, engineName, viewportName, viewport, production.origin);
    await laneInvariance(browser, engineName, viewportName, viewport, production.origin);
    await states(browser, engineName, viewportName, viewport, production.origin);
    await longNames(browser, engineName, viewportName, viewport, production.origin);
    await drawnNames(browser, engineName, viewportName, viewport, production.origin);
    await keyboard(browser, engineName, viewportName, viewport, production.origin);
    await drag(browser, engineName, viewportName, viewport, production.origin);
    await a11y(browser, engineName, viewportName, viewport, production.origin, axe);
    await counts(browser, engineName, viewportName, viewport, development.origin);
    await keepAlive(browser, engineName, viewportName, viewport, production.origin);
    await switchTimes(browser, engineName, viewportName, viewport, production.origin);
    await arrival(browser, engineName, viewportName, viewport, production.origin);
    const here = (query, label, expected) =>
      load(browser, engineName, viewportName, viewport, production.origin, query, label, expected);
    // A window restored from a session with one tab (the host fixture's default): the tab is in the strip in the first frame, and the plugin loads after it.
    await here('', 'a frame with a lane', { rail: ['Alpha*'], sidebar: 'Alpha navigation' });
    await here('lane=0', 'a frame without a lane', { lane: false });
    // Rows that arrive after the empty table has been measured bring a vertical scrollbar (WebKit's takes room): the columns are planned again with no observer loop (`load` fails on any error of the page).
    await here('rows=500&dataMs=500', 'rows that arrive after the table is measured', {
      rail: ['Alpha*'],
      sidebar: 'Alpha navigation',
    });
    // Two plugins, the second of which registers 700 ms after the first: the rail is listed once both have settled, with the plugin of the tab on screen current, whether the late
    // one sorts after the first or before it: a tab is open the whole time, and no entry of the rail moves (S2a left this uncovered at 0.00006 in Chromium).
    await here('plugins=2&lateMs=700', 'a second plugin that registers late and sorts last', {
      rail: ['Alpha*', 'Beta'],
      sidebar: 'Alpha navigation',
    });
    await here(
      'plugins=2&lateMs=700&first=beta',
      'a second plugin that registers late and sorts first',
      { rail: ['Beta', 'Alpha*'], sidebar: 'Alpha navigation' },
    );
    // A saved window of two tabs, the plugin of the one on screen the late one: both tabs are in the strip in the first frame, the page is the kit's loading state until it registers.
    await here(
      'session=two&plugins=2&lateMs=700&first=beta',
      'a saved window of two tabs with the plugin of the tab on screen registering late',
      { tabs: 2, rail: ['Beta*', 'Alpha'], sidebar: 'Beta navigation' },
    );
    // No session: the empty window, with the home content, no sidebar and no lane: no tab is coming for one.
    await here(
      'session=none&plugins=2&lateMs=700&first=beta',
      'a window with no session, a plugin registering late and sorting first',
      { tabs: 0, home: true, lane: false, rail: ['Beta', 'Alpha'], sidebar: null },
    );
    // A tab whose plugin is never installed stays, and says so once the list of plugins has been read; a text that cannot be used is kept aside and the window is the empty one, with one note.
    await here('session=gone', 'a saved tab whose plugin is never installed', {
      rows: false,
      lane: false,
      unavailable: true,
      rail: ['Alpha'],
      sidebar: null,
      reserved: true,
    });
    await here('session=bad', 'a saved text that cannot be used', {
      tabs: 0,
      home: true,
      lane: false,
      kept: 1,
      notes: 1,
      rail: ['Alpha'],
      sidebar: null,
    });
    console.log(engineName, viewportName, 'done');
  }
  await browser.close();
}

production.server.close();
development.server.close();
if (process.env.REPORT) writeFileSync(process.env.REPORT, `${JSON.stringify(report, null, 2)}\n`);
console.log(
  JSON.stringify(
    {
      counts: report.counts,
      switchTimes: report.switchTimes,
      parityWorst: Object.fromEntries(
        Object.entries(report.parity).map(([key, value]) => [key, value.worst]),
      ),
      notes: report.notes.slice(0, 12),
    },
    null,
    1,
  ),
);
if (CONTROL !== '') {
  const detected = failures.filter((line) => PERTURBATIONS[CONTROL].expected.test(line));
  console.log(
    `\nwhat the probe saw with the perturbation "${CONTROL}": ${failures.length} differences\n${failures.map((line) => `  ${line}`).join('\n')}`,
  );
  console.log(
    detected.length > 0
      ? `\nNEGATIVE CONTROL "${CONTROL}": detected (${detected.length} differences, e.g. ${detected[0]})`
      : `\nNEGATIVE CONTROL "${CONTROL}": NOT DETECTED (${failures.length} other failures)`,
  );
  process.exit(detected.length > 0 ? 0 : 1);
}
if (failures.length > 0) {
  console.error(
    `\n${failures.length} failures:\n${failures.map((line) => `  ${line}`).join('\n')}`,
  );
  process.exit(1);
}
console.log('\nstrip probe: no failures');
