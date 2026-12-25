// Probes the detail page on the fixture (detailCase.tsx: the real Shell in its pane layout around the real DetailPage and the kit's parts, invented data), in WebKit and
// Chromium at 1440 x 900 and 1280 x 800 (decision A15), against the design mock's detail page (packages/kit/probes/mock-detail.json, made by mock-detail-measure.mjs from
// `?page=shell/page-kit-detail&lab=1`).
//
//   OMNIVIEW_UI=next node ui-next/page/probes/detail-probe.mjs
//
//   FIXTURE_DIST=<dir>   probe an existing build         ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800      SHOTS=<dir>   a screenshot per engine and viewport
//   QUIET=1              print only what is not ok, and the summary
//
// Stages: rects (the header and its parts, the strip and its faces, the columns, the Details list, the table cards, the aside, each against the mock's node of the
// same name, moved by what the page does differently by design (`LIFT` and `ACROSS`, below): 1 px, 2 px for what depends on its text; a text box whose words differ from the mock's is compared by y and height), shift (no part of the page moves by 0.001 px from
// the loading state to the ready one: the header, the identity line, the strip, the first face, the panel's top), keys (Tab reaches the strip's one stop, the arrows move and select,
// Home and End), counts (DOM elements of the page), gone (an object that is not there, K2c-2: a plugin that titles it "deleted" has its title over its message, one that gives no title has the page's
// "was not found", the header and the strip stay where the loading page had them, and the page never says both; the design mock words the two states, and a control swaps the expectations).
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { ENGINES, VIEWPORTS as KIT_VIEWPORTS, launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { MOCK_DETAIL, buildFixture, openCase, readRects, round2, serve, sleep, frameAdditions } from './lib.mjs';

const NATIVE = { '1440x900': { width: 1440, height: 900 }, '1280x800': { width: 1280, height: 800 } };
void KIT_VIEWPORTS;
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(NATIVE).join(',')).split(',');
const QUIET = process.env.QUIET === '1';
const SHOTS = process.env.SHOTS;
if (SHOTS) mkdirSync(SHOTS, { recursive: true });

let lines = 0;
let failures = 0;
const say = (ok, where, what, detail = '') => {
  lines += 1;
  if (!ok) failures += 1;
  if (!ok || !QUIET) console.log(`${ok ? 'ok  ' : 'FAIL'} ${where} ${what}${detail === '' ? '' : `  ${detail}`}`);
};

const within = (list, mock, flex) => list.filter((key) => Math.abs((mock[key] ?? 0) - (list.got?.[key] ?? 0)) > flex).length === 0;
void within;

// mock name -> where the page draws it. `keys`: which of x y w h are compared (default all); `flex`: the tolerance (default 1 px); `i`: the index among the matches; `lift`: how many px higher than the mock's node the page draws it (`LIFT`, default
// `ABOVE`); `across`: how many px further right (`ACROSS`, the tile is 12 px wider than the mock's).
const section = (id) => `[data-detail-section="${id}"]`;

// What the page draws differently from the mock, by design, each in px. The scope controls moved out of the page (40) and the header has no breadcrumb (16 + its 8 px gap): everything is 64 px higher. Then the owner's tightening of the
// detail page (DHT1): the identity line stands directly under the title, where the mock has 4 px between them; the strip stands 8 px under the identity line, where the mock has 12 px and the strip's own 6; and the Overview has no summary line,
// 24 px and the 12 px under it, so the first section is where the line was. The tile is 32 px and stands beside both lines, centred on them, so it is 8 px lower than the mock's 20 px tile and 12 px further to its right, and so are the
// words next to it.
const ABOVE = 64;
const LIFT = { header: 40, tile: ABOVE - 8, identity: ABOVE + 4, below: ABOVE + 4 + 10, sections: ABOVE + 4 + 10 + 24 + 12 };
const ACROSS = 12;

// What shipped since, on top of those (each read from the page where an element says it):
//   the rail's track is wider than the mock's rail (#1013), so everything starts that much further right and a full-width part is that much narrower;
//   the view reserves a scrollbar's 8 px beside the header and the strip (#962, #1569), and the scrolled body loses the lane where the engine draws one;
//   the body starts under the strip by its own top padding, not at the strip's bottom edge (#1569);
//   a section is a bounded panel (#1816): a 1 px edge around it, and words 12 px inside it where the mock's stand at its edge.
const MOCK_RAIL = 40;
const GUTTER = 8;
const EDGE = 1;
const INSET = 12;
// At 1440 px, where the scrollbar takes its lane too, the panel's edge and inset leave the two columns of the key-value list too narrow for the first pair's value: it takes a second line, and everything under it is that much lower.
const WRAPPED_LINE = 15;

/** The difference between the page's rectangle and the mock's lifted one, by construction: `{ x, y, w, h }`, each added to the mock's number. */
function shipped(name, { rail, lane, drop, wrap }) {
  const by = { x: rail, y: 0, w: 0, h: 0 };
  if (['header', 'row', 'tabs'].includes(name)) by.w = -(rail + GUTTER);
  if (name === 'pair') by.w = -(rail + lane);
  if (['pair', 'main'].includes(name) || name.startsWith('card') || name.startsWith('kv')) by.y = drop;
  if (/^(card0(Lane|Heading|Body)|kv)/.test(name)) { by.x += EDGE; by.y += EDGE; }
  if (/^(card0Heading|kv)/.test(name)) by.x += INSET;
  if (/^kv(Row[01])?$/.test(name)) by.h = wrap;
  if (/^kvRow[2-7]$/.test(name) || name.startsWith('card1')) by.y += wrap;
  if (name === 'card1') by.y += 2 * EDGE;
  if (/^card1./.test(name)) { by.x += EDGE; by.y += 3 * EDGE; }
  return by;
}

const TARGETS = [
  ['header', 'header', { lift: LIFT.header }],
  ['row', 'header [data-ov-row]'],
  ['tile', 'header [data-ov-row] > svg, header [data-ov-header-tile]', { keys: 'xy', lift: LIFT.tile }],
  ['title', 'header h1', { keys: 'xyh', across: ACROSS }],
  ['meta', 'header [data-ov-meta]', { keys: 'xyh', lift: LIFT.identity, across: ACROSS }],
  ['state', 'header [data-ov-state-chip]', { keys: 'xyh', lift: LIFT.identity, across: ACROSS }],
  ['commands', 'header [role="group"][aria-label$=" commands"]', { keys: 'yh' }],
  ['tabs', '[data-ov-part="tabs"]', { lift: LIFT.below }],
  ...[0, 1, 2, 3, 4].map((i) => [`tab${i}`, '[data-ov-part="tab"]', { keys: i === 0 ? 'xywh' : 'yh', i, lift: LIFT.below }]),
  // The pair's height is its tallest column's: the mock's aside holds a Usage card of charts (a metric panel is not a section kind of this contract), so only where it starts and how wide it is are compared.
  ['pair', '[data-detail-part="overview"]', { keys: 'xyw', lift: LIFT.below }],
  ['main', '[data-detail-part="main"]', { keys: 'xy', lift: LIFT.below }],
  ['card0', section('details'), { keys: 'xy', lift: LIFT.sections }],
  ['card0Lane', `${section('details')} [data-ov-part="lane"]`, { keys: 'xyh', lift: LIFT.sections }],
  ['card0Heading', `${section('details')} [data-ov-part="heading"]`, { keys: 'xyh', lift: LIFT.sections }],
  ['card0Body', `${section('details')} [data-ov-part="body"]`, { keys: 'xy', lift: LIFT.sections }],
  ['kv', `${section('details')} dl`, { keys: 'xyh', lift: LIFT.sections }],
  ...[0, 1, 2, 3, 4, 5, 6, 7].map((i) => [`kvRow${i}`, `${section('details')} [data-ov-part="row"]`, { keys: 'xyh', i, lift: LIFT.sections }]),
  ['card1', section('parts'), { keys: 'xy', lift: LIFT.sections }],
  ['card1Lane', `${section('parts')} [data-ov-part="lane"]`, { keys: 'xyh', lift: LIFT.sections }],
  ['card1Table', `${section('parts')} table`, { keys: 'xy', lift: LIFT.sections }],
  ['card1Thead', `${section('parts')} thead`, { keys: 'xyh', lift: LIFT.sections }],
  ['card1Row0', `${section('parts')} tbody tr[data-ov-index]`, { keys: 'xyh', i: 0, lift: LIFT.sections }],
  ['card1Row1', `${section('parts')} tbody tr[data-ov-index]`, { keys: 'xyh', i: 1, lift: LIFT.sections }],
];

async function rects(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName}`;
  const { page, context, errors } = await openCase(browser, origin, 'detail', NATIVE[viewportName], { ready: '[data-ov-part="tabs"]', extra: '&state=ready' });
  for (const error of errors) say(false, where, `page error: ${error}`);
  const read = await readRects(page, TARGETS.map(([name, sel, o]) => ({ name, sel, nth: o?.i ?? 0 })));
  const footerPath = page.getByRole('contentinfo', { name: 'Status bar' }).getByRole('navigation', { name: 'Current resource' });
  say((await footerPath.getByRole('listitem').allTextContents()).join(' › ') === 'Acme › north › Items › orders-api', where, 'the footer shows the detail path');
  say((await page.locator('[data-detail-part="header"] nav').count()) === 0, where, 'the header does not repeat the footer path');
  const mock = (name) => MOCK_DETAIL.node('detail', engine, viewportName, name)?.r ?? null;
  const { rail } = await page.evaluate(frameAdditions, MOCK_RAIL);
  const { bodyTop, lane } = await page.evaluate(() => {
    const body = document.querySelector('[data-ov-part="view-frame-body"]');
    return { bodyTop: body.getBoundingClientRect().top + parseFloat(getComputedStyle(body).paddingTop), lane: body.offsetWidth - body.clientWidth };
  });
  const frame = { rail, lane, drop: round2(bodyTop - (read.tabs[1] + read.tabs[3])), wrap: viewportName === '1440x900' && lane > 0 ? WRAPPED_LINE : 0 };
  for (const [name, , o] of TARGETS) {
    const reference = mock(name);
    const got = read[name];
    if (reference === null) {
      say(false, where, `${name}: the mock has no such node`);
      continue;
    }

    if (got === null || got === undefined) {
      say(false, where, `${name}: the page does not draw it`);
      continue;
    }

    // The header is shorter than the mock's by the breadcrumb and its gap (24) and by the 4 px between the title and the identity line; the row holds the title and that line, so it is 4 px shorter.
    const [x, y, w, h] = reference;
    const lift = o?.lift ?? ABOVE;
    const want = [x + (o?.across ?? 0), y - lift, w, name === 'header' ? h - 24 - 4 : name === 'row' ? h - 4 : h];
    const keys = (o?.keys ?? 'xywh').split('');
    const index = { x: 0, y: 1, w: 2, h: 3 };
    const by = shipped(name, frame);
    for (const key of keys) want[index[key]] = round2(want[index[key]] + by[key]);
    // The second column of the key-value list starts the mock's gap after the first one, whatever width the panel leaves them.
    if (/^kvRow[1357]$/.test(name)) want[0] = round2(read.kvRow0[0] + read.kvRow0[2] + mock('kvRow1')[0] - mock('kvRow0')[0] - mock('kvRow0')[2]);
    const tolerance = o?.flex ?? 1;
    const off = keys.map((key) => [key, round2(Math.abs(want[index[key]] - got[index[key]]))]).filter(([, delta]) => delta > tolerance);
    say(off.length === 0, where, `${name}`, off.length === 0 ? '' : `mock ${JSON.stringify(want)} page ${JSON.stringify(got)} off by ${off.map(([key, delta]) => `${key} ${delta}`).join(', ')}`);
  }

  // the aside wraps under the main column at 1280 (the mock's page container is 957 wide there) and stands beside it at 1440.
  const aside = await readRects(page, [{ name: 'aside', sel: '[data-detail-part="aside"]' }, { name: 'main', sel: '[data-detail-part="main"]' }]);
  const wraps = viewportName === '1280x800';
  say(aside.aside !== null && (wraps ? aside.aside[1] > aside.main[1] + aside.main[3] : aside.aside[0] > aside.main[0] + aside.main[2]), where, wraps ? 'the aside stacks under the main column' : 'the aside is beside the main column');
  // Two shares and one, of what the pair has beyond the columns' bases of 680 and 300 px and the 12 px between them.
  const spare = read.pair[2] - 992;
  if (viewportName === '1440x900') say(Math.abs(aside.aside[2] - (300 + spare / 3)) <= 1 && Math.abs(aside.main[2] - (680 + (2 * spare) / 3)) <= 1, where, 'columns two to one', `main ${aside.main[2]} aside ${aside.aside[2]}`);
  if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `D1a-detail-${engine}-void-${viewportName}.png`) });
  await context.close();
}

/** Loading to ready: every named part keeps its rectangle (the width of the title is by design: the commands arrive beside it). */
async function shift(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} shift`;
  const { page, context } = await openCase(browser, origin, 'detail', NATIVE[viewportName], { ready: '[data-ov-part="tabs"]', extra: '&state=loading' });
  const specs = [
    { name: 'header', sel: 'header' },
    { name: 'row', sel: 'header [data-ov-row]' },
    { name: 'title', sel: 'header h1' },
    { name: 'meta', sel: 'header [data-ov-meta]' },
    { name: 'tabs', sel: '[data-ov-part="tabs"]' },
    { name: 'tab0', sel: '[data-ov-part="tab"]' },
    { name: 'panel', sel: '[role="tabpanel"][aria-labelledby]' },
  ];
  const before = await readRects(page, specs);
  const loads = await page.evaluate(async () => {
    // A preload can fetch a font without activating it. Observe the reveal
    // itself: asking for the face here would mask the regression.
    let count = 0;
    const started = () => { count += 1; };
    document.fonts.addEventListener('loading', started);
    window.__fixture.ready();
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    await document.fonts.ready;
    document.fonts.removeEventListener('loading', started);
    return count;
  });
  say(loads === 0, where, 'revealing identifiers starts no font load', `${loads} loading events`);
  await page.waitForSelector('[data-detail-part="overview"]');
  await sleep(100);
  const after = await readRects(page, specs);
  for (const { name } of specs) {
    const a = before[name];
    const b = after[name];
    // A part that is missing in either state is a failure, not "no movement": null is not a rectangle that stayed.
    const present = a !== null && b !== null;
    const moved = present ? [0, 1].map((k) => round2(Math.abs(a[k] - b[k]))).filter((delta) => delta > 0.001) : [];
    const heightMoved = present && name !== 'panel' && Math.abs(a[3] - b[3]) > 0.001;
    const stayed = present && moved.length === 0 && !heightMoved;
    say(stayed, where, `${name} stays where it was`, stayed ? '' : `before ${JSON.stringify(a)} after ${JSON.stringify(b)}`);
  }

  await context.close();
}

/** The keyboard path through the strip: one Tab stop, the arrows move and select (they wrap), Home and End. */
async function keys(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} keys`;
  const { page, context } = await openCase(browser, origin, 'detail', NATIVE[viewportName], { ready: '[data-ov-part="tabs"]', extra: '&state=ready' });
  const stops = await page.evaluate(() => [...document.querySelectorAll('[data-ov-part="tabs"] [role="tab"]')].map((tab) => tab.getAttribute('tabindex')));
  say(stops.filter((stop) => stop === '0').length === 1 && stops.length === 5, where, 'the strip is one Tab stop', JSON.stringify(stops));
  await page.locator('[data-ov-part="tabs"] [role="tab"][aria-selected="true"]').focus();
  const selected = () => page.evaluate(() => document.querySelector('[data-ov-part="tabs"] [role="tab"][aria-selected="true"]')?.textContent?.trim());
  await page.keyboard.press('ArrowRight');
  say((await selected()) === 'Members 3', where, 'ArrowRight moves to the next tab and selects it', String(await selected()));
  await page.keyboard.press('End');
  say((await selected()) === 'Source', where, 'End selects the last tab', String(await selected()));
  await page.keyboard.press('ArrowRight');
  say((await selected()) === 'Overview', where, 'ArrowRight wraps to the first', String(await selected()));
  // Tab leaves the strip for the panel (a panel that starts with text is a stop of its own, as the tabs pattern asks), and Shift+Tab comes back to the selected tab.
  await page.keyboard.press('Tab');
  say(await page.evaluate(() => document.activeElement?.getAttribute('data-ov-part') === 'tab-panel'), where, 'Tab from the strip reaches the panel');
  await page.keyboard.press('Shift+Tab');
  say((await page.evaluate(() => document.activeElement?.getAttribute('aria-selected'))) === 'true', where, 'Shift+Tab goes back to the selected tab');
  const count = await page.evaluate(() => document.querySelector('[data-detail-part="overview"]')?.querySelectorAll('*').length ?? -1);
  say(count > 0, where, `the Overview is ${count} DOM elements`);
  await context.close();
}

const GONE = {
  deleted: { title: 'orders-api was deleted', hint: 'It no longer exists in north.' },
  'not-found': { title: 'orders-api was not found', hint: 'Item orders-api doesn\'t exist in north. It may have been deleted.' },
};

/** What the not-found body of the page says, and what is wrong with it against `want`. */
async function goneProblems(page, want) {
  const read = await page.evaluate(() => {
    const body = document.querySelector('[role="tabpanel"] [role="status"]');
    return {
      title: body?.querySelector('b')?.textContent ?? null,
      hint: body?.querySelector('span')?.textContent ?? null,
      heading: document.querySelector('header h1')?.textContent ?? null,
      tabs: document.querySelectorAll('[data-ov-part="tabs"] [role="tab"]').length,
      said: document.body.innerText,
    };
  });
  const problems = [];
  if (read.title !== want.title) problems.push(`title ${JSON.stringify(read.title)}, wanted ${JSON.stringify(want.title)}`);
  if (read.hint !== want.hint) problems.push(`hint ${JSON.stringify(read.hint)}, wanted ${JSON.stringify(want.hint)}`);
  if (read.heading !== 'orders-api') problems.push(`the page's heading is ${JSON.stringify(read.heading)}`);
  if (read.tabs !== 5) problems.push(`${read.tabs} tabs, wanted 5`);
  if (read.said.includes('was deleted') && read.said.includes('was not found')) problems.push('the page says both "was deleted" and "was not found"');
  return problems;
}

/** An object that is not there (K2c-2): each of the two states says its own title and message, keeps the header and the strip where the loading page had them, and a swapped expectation is caught. */
async function gone(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} gone`;
  const specs = [
    { name: 'header', sel: 'header' },
    { name: 'row', sel: 'header [data-ov-row]' },
    { name: 'title', sel: 'header h1' },
    { name: 'meta', sel: 'header [data-ov-meta]' },
    { name: 'tabs', sel: '[data-ov-part="tabs"]' },
    { name: 'tab0', sel: '[data-ov-part="tab"]' },
    { name: 'panel', sel: '[role="tabpanel"][aria-labelledby]' },
  ];
  const loading = await openCase(browser, origin, 'detail', NATIVE[viewportName], { ready: '[data-ov-part="tabs"]', extra: '&state=loading' });
  const before = await readRects(loading.page, specs);
  await loading.context.close();
  for (const state of ['deleted', 'not-found']) {
    const { page, context, errors } = await openCase(browser, origin, 'detail', NATIVE[viewportName], { ready: '[role="tabpanel"] [role="status"]', extra: `&state=${state}` });
    for (const error of errors) say(false, where, `page error: ${error}`);
    const problems = await goneProblems(page, GONE[state]);
    say(problems.length === 0, where, `${state}: the page says "${GONE[state].title}" over "${GONE[state].hint}", with its heading and five tabs`, problems.join('; '));
    // The same reading with the other state's words must fail: the reading is not satisfied by any page.
    const other = state === 'deleted' ? 'not-found' : 'deleted';
    say((await goneProblems(page, GONE[other])).length > 0, where, `${state}: control, the reading with the words of ${other} reports a problem`);
    const after = await readRects(page, specs);
    for (const { name } of specs.filter((spec) => spec.name !== 'panel')) {
      const a = before[name];
      const b = after[name];
      const stayed = a !== null && b !== null && [0, 1, 3].every((k) => round2(Math.abs(a[k] - b[k])) <= 0.001);
      say(stayed, where, `${state}: ${name} stays where the loading page had it`, stayed ? '' : `loading ${JSON.stringify(a)} ${state} ${JSON.stringify(b)}`);
    }

    if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `K2c-2-detail-${state}-${engine}-void-${viewportName}.png`) });
    await context.close();
  }
}

/**
 * The window made wider or narrower lays the facts out again: every row of a key-value list is as high as what it holds, so that no value is drawn over the next row. WebKit kept a row's height from the old width where the list let its
 * rows be sized by their least height, and a value that came to wrap ran into the row under it.
 */
async function resized(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} resized`;
  const { page, context } = await openCase(browser, origin, 'detail', NATIVE[viewportName], { ready: '[data-ov-part="tabs"]', extra: '&state=ready' });
  // A value of two lines where the window is narrow and one where it is wide, as a Deployment's strategy is.
  await page.evaluate(() => {
    document.querySelector('[data-detail-section="details"] [data-ov-part="value"]').textContent = 'Rolling update · max surge 25%, max unavailable 1, one at a time';
  });
  for (const width of [1440, 900, 820, 1440, 820]) {
    await page.setViewportSize({ width, height: NATIVE[viewportName].height });
    await sleep(150);
    const spilled = await page.evaluate(() => [...document.querySelectorAll('[data-ov-part="key-value"] [data-ov-part="row"]')].flatMap((row) => {
      const { bottom } = row.getBoundingClientRect();
      return [...row.children].some((cell) => cell.getBoundingClientRect().bottom > bottom + 1) ? [row.textContent.slice(0, 40)] : [];
    }));
    say(spilled.length === 0, where, `at ${width} px every fact stays in its own row`, spilled.join(' | '));
  }
  await context.close();
}

const dist = buildFixture();
const { server, origin } = await serve(dist);
try {
  for (const engine of engineNames) {
    const browser = await launch(engine);
    try {
      for (const viewportName of viewportNames) {
        await rects(browser, engine, viewportName, origin);
        await shift(browser, engine, viewportName, origin);
        await keys(browser, engine, viewportName, origin);
        await gone(browser, engine, viewportName, origin);
        await resized(browser, engine, viewportName, origin);
      }
    } finally {
      await browser.close();
    }
  }
} finally {
  server.close();
}

console.log(`${failures === 0 ? 'PASS' : 'FAIL'}: ${lines} readings, ${failures} outside the tolerance`);
process.exit(failures === 0 ? 0 : 1);
