// Probes the detail page on the fixture (detailCase.tsx: the real Shell in its pane layout around the real DetailPage and the kit's parts, invented data), in WebKit and
// Chromium at 1440 x 900 and 1280 x 800 (decision A15).
//
//   node ui-next/page/probes/detail-probe.mjs
//
//   FIXTURE_DIST=<dir>   probe an existing build         ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800      SHOTS=<dir>   a screenshot per engine and viewport
//   QUIET=1              print only what is not ok, and the summary
//
// Stages: rects (the header, the strip, the Details list and the table stand in order, the columns share the width two to one or stack), shift (no part of the page moves by 0.001 px from
// the loading state to the ready one: the header, the identity line, the strip, the first face, the panel's top), keys (Tab reaches the strip's one stop, the arrows move and select,
// Home and End), counts (DOM elements of the page), gone (an object that is not there, K2c-2: a plugin that titles it "deleted" has its title over its message, one that gives no title has the page's
// "was not found", the header and the strip stay where the loading page had them, and the page never says both; the design mock words the two states, and a control swaps the expectations).
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import {
  ENGINES,
  VIEWPORTS as KIT_VIEWPORTS,
  launch,
} from '../../../packages/kit/probes/probe-lib.mjs';
import { buildFixture, openCase, readRects, round2, serve, sleep } from './lib.mjs';

const NATIVE = {
  '1440x900': { width: 1440, height: 900 },
  '1280x800': { width: 1280, height: 800 },
};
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
  if (!ok || !QUIET)
    console.log(`${ok ? 'ok  ' : 'FAIL'} ${where} ${what}${detail === '' ? '' : `  ${detail}`}`);
};

const section = (id) => `[data-detail-section="${id}"]`;

/** The parts whose places the rects stage reads: each name, its selector and the index among the matches. */
const TARGETS = [
  ['pair', '[data-detail-part="overview"]'],
  ['header', 'header'],
  ['tabs', '[data-ov-part="tabs"]'],
  ['card0', section('details')],
  ['kv', `${section('details')} dl`],
  ...[0, 1, 2, 3, 4, 5, 6, 7].map((i) => [
    `kvRow${i}`,
    `${section('details')} [data-ov-part="row"]`,
    i,
  ]),
  ['card1', section('parts')],
  ['card1Lane', `${section('parts')} [data-ov-part="lane"]`],
  ['card1Thead', `${section('parts')} thead`],
  ['card1Row0', `${section('parts')} tbody tr[data-ov-index]`, 0],
  ['card1Row1', `${section('parts')} tbody tr[data-ov-index]`, 1],
];

/** What is wrong with where the parts stand in relation to one another: nothing of their size in pixels, which the kit's own parts own. */
function layoutProblems(read) {
  const missing = TARGETS.map(([name]) => name).filter(
    (name) => read[name] === null || read[name] === undefined,
  );
  if (missing.length > 0) return [`not drawn: ${missing.join(', ')}`];
  const problems = [];
  const hold = (ok, what) => {
    if (!ok) problems.push(what);
  };
  const [x, y, right, bottom] = [(r) => r[0], (r) => r[1], (r) => r[0] + r[2], (r) => r[1] + r[3]];
  const same = (a, b) => Math.abs(a - b) <= 1;
  const under = (below, above) => y(read[below]) >= bottom(read[above]) - 1;
  const inside = (part, box) =>
    x(read[part]) >= x(read[box]) - 1 &&
    right(read[part]) <= right(read[box]) + 1 &&
    y(read[part]) >= y(read[box]) - 1 &&
    bottom(read[part]) <= bottom(read[box]) + 1;
  hold(under('tabs', 'header'), 'the strip is not under the header');
  hold(under('card0', 'tabs'), 'the first section is not under the strip');
  hold(inside('kv', 'card0'), 'the Details list runs out of its section');
  // The Details list is two columns of pairs, and a value beside another column is one line (#1998): every row is as high as the first, and the rows tile.
  for (let i = 0; i < 8; i += 2) {
    const [left, other] = [read[`kvRow${i}`], read[`kvRow${i + 1}`]];
    hold(
      same(y(left), y(other)) && x(other) >= right(left) && same(left[2], other[2]),
      `rows ${i} and ${i + 1} are not a line of two columns of one width`,
    );
    hold(
      same(left[3], read.kvRow0[3]) && same(other[3], read.kvRow0[3]),
      `rows ${i} and ${i + 1} are not one line high`,
    );
    if (i > 0)
      hold(
        same(y(left), bottom(read[`kvRow${i - 2}`])) || under(`kvRow${i}`, `kvRow${i - 2}`),
        `row ${i} stands on row ${i - 2}`,
      );
  }

  hold(under('card1', 'card0'), 'the second section is not under the first');
  hold(
    same(x(read.card1), x(read.card0)) && same(read.card1[2], read.card0[2]),
    'the two sections are not of one column',
  );
  for (const part of ['card1Lane', 'card1Thead', 'card1Row0', 'card1Row1'])
    hold(inside(part, 'card1'), `${part} runs out of its section`);
  hold(under('card1Thead', 'card1Lane'), "the table's head is not under the section's heading");
  hold(
    under('card1Row0', 'card1Thead') &&
      under('card1Row1', 'card1Row0') &&
      same(read.card1Row0[3], read.card1Row1[3]),
    'the rows of the table are not one under the other, of one height',
  );
  return problems;
}

async function rects(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName}`;
  const { page, context, errors } = await openCase(
    browser,
    origin,
    'detail',
    NATIVE[viewportName],
    { ready: '[data-ov-part="tabs"]', extra: '&state=ready' },
  );
  for (const error of errors) say(false, where, `page error: ${error}`);
  const read = await readRects(
    page,
    TARGETS.map(([name, sel, nth]) => ({ name, sel, nth: nth ?? 0 })),
  );
  const footerPath = page
    .getByRole('contentinfo', { name: 'Status bar' })
    .getByRole('navigation', { name: 'Current resource' });
  say(
    (await footerPath.getByRole('listitem').allTextContents()).join(' › ') ===
      'Acme › north › Items › orders-api',
    where,
    'the footer shows the detail path',
  );
  say(
    (await page.locator('[data-detail-part="header"] nav').count()) === 0,
    where,
    'the header does not repeat the footer path',
  );
  const problems = layoutProblems(read);
  say(
    problems.length === 0,
    where,
    'the header, the strip, the Details list and the table stand in order',
    problems.join('; '),
  );

  // the aside wraps under the main column at 1280 (the mock's page container is 957 wide there) and stands beside it at 1440.
  const aside = await readRects(page, [
    { name: 'aside', sel: '[data-detail-part="aside"]' },
    { name: 'main', sel: '[data-detail-part="main"]' },
  ]);
  const wraps = viewportName === '1280x800';
  say(
    aside.aside !== null &&
      (wraps
        ? aside.aside[1] > aside.main[1] + aside.main[3]
        : aside.aside[0] > aside.main[0] + aside.main[2]),
    where,
    wraps ? 'the aside stacks under the main column' : 'the aside is beside the main column',
  );
  // Two shares and one, of what the pair has beyond the columns' bases of 680 and 300 px and the 12 px between them.
  const spare = read.pair[2] - 992;
  if (viewportName === '1440x900')
    say(
      Math.abs(aside.aside[2] - (300 + spare / 3)) <= 1 &&
        Math.abs(aside.main[2] - (680 + (2 * spare) / 3)) <= 1,
      where,
      'columns two to one',
      `main ${aside.main[2]} aside ${aside.aside[2]}`,
    );
  if (SHOTS)
    await page.screenshot({
      path: path.join(SHOTS, `D1a-detail-${engine}-void-${viewportName}.png`),
    });
  await context.close();
}

/** Loading to ready: every named part keeps its rectangle (the width of the title is by design: the commands arrive beside it). */
async function shift(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} shift`;
  const { page, context } = await openCase(browser, origin, 'detail', NATIVE[viewportName], {
    ready: '[data-ov-part="tabs"]',
    extra: '&state=loading',
  });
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
    const started = () => {
      count += 1;
    };
    document.fonts.addEventListener('loading', started);
    window.__fixture.ready();
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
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
    const moved = present
      ? [0, 1].map((k) => round2(Math.abs(a[k] - b[k]))).filter((delta) => delta > 0.001)
      : [];
    const heightMoved = present && name !== 'panel' && Math.abs(a[3] - b[3]) > 0.001;
    const stayed = present && moved.length === 0 && !heightMoved;
    say(
      stayed,
      where,
      `${name} stays where it was`,
      stayed ? '' : `before ${JSON.stringify(a)} after ${JSON.stringify(b)}`,
    );
  }

  await context.close();
}

/** The keyboard path through the strip: one Tab stop, the arrows move and select (they wrap), Home and End. */
async function keys(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} keys`;
  const { page, context } = await openCase(browser, origin, 'detail', NATIVE[viewportName], {
    ready: '[data-ov-part="tabs"]',
    extra: '&state=ready',
  });
  const stops = await page.evaluate(() =>
    [...document.querySelectorAll('[data-ov-part="tabs"] [role="tab"]')].map((tab) =>
      tab.getAttribute('tabindex'),
    ),
  );
  say(
    stops.filter((stop) => stop === '0').length === 1 && stops.length === 5,
    where,
    'the strip is one Tab stop',
    JSON.stringify(stops),
  );
  await page.locator('[data-ov-part="tabs"] [role="tab"][aria-selected="true"]').focus();
  const selected = () =>
    page.evaluate(() =>
      document
        .querySelector('[data-ov-part="tabs"] [role="tab"][aria-selected="true"]')
        ?.textContent?.trim(),
    );
  await page.keyboard.press('ArrowRight');
  say(
    (await selected()) === 'Members 3',
    where,
    'ArrowRight moves to the next tab and selects it',
    String(await selected()),
  );
  await page.keyboard.press('End');
  say((await selected()) === 'Source', where, 'End selects the last tab', String(await selected()));
  await page.keyboard.press('ArrowRight');
  say(
    (await selected()) === 'Overview',
    where,
    'ArrowRight wraps to the first',
    String(await selected()),
  );
  // Tab leaves the strip for the panel (a panel that starts with text is a stop of its own, as the tabs pattern asks), and Shift+Tab comes back to the selected tab.
  await page.keyboard.press('Tab');
  say(
    await page.evaluate(() => document.activeElement?.getAttribute('data-ov-part') === 'tab-panel'),
    where,
    'Tab from the strip reaches the panel',
  );
  await page.keyboard.press('Shift+Tab');
  say(
    (await page.evaluate(() => document.activeElement?.getAttribute('aria-selected'))) === 'true',
    where,
    'Shift+Tab goes back to the selected tab',
  );
  const count = await page.evaluate(
    () =>
      document.querySelector('[data-detail-part="overview"]')?.querySelectorAll('*').length ?? -1,
  );
  say(count > 0, where, `the Overview is ${count} DOM elements`);
  await context.close();
}

const GONE = {
  deleted: { title: 'orders-api was deleted', hint: 'It no longer exists in north.' },
  'not-found': {
    title: 'orders-api was not found',
    hint: "Item orders-api doesn't exist in north. It may have been deleted.",
  },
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
  if (read.title !== want.title)
    problems.push(`title ${JSON.stringify(read.title)}, wanted ${JSON.stringify(want.title)}`);
  if (read.hint !== want.hint)
    problems.push(`hint ${JSON.stringify(read.hint)}, wanted ${JSON.stringify(want.hint)}`);
  if (read.heading !== 'orders-api')
    problems.push(`the page's heading is ${JSON.stringify(read.heading)}`);
  if (read.tabs !== 5) problems.push(`${read.tabs} tabs, wanted 5`);
  if (read.said.includes('was deleted') && read.said.includes('was not found'))
    problems.push('the page says both "was deleted" and "was not found"');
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
  const loading = await openCase(browser, origin, 'detail', NATIVE[viewportName], {
    ready: '[data-ov-part="tabs"]',
    extra: '&state=loading',
  });
  const before = await readRects(loading.page, specs);
  await loading.context.close();
  for (const state of ['deleted', 'not-found']) {
    const { page, context, errors } = await openCase(
      browser,
      origin,
      'detail',
      NATIVE[viewportName],
      { ready: '[role="tabpanel"] [role="status"]', extra: `&state=${state}` },
    );
    for (const error of errors) say(false, where, `page error: ${error}`);
    const problems = await goneProblems(page, GONE[state]);
    say(
      problems.length === 0,
      where,
      `${state}: the page says "${GONE[state].title}" over "${GONE[state].hint}", with its heading and five tabs`,
      problems.join('; '),
    );
    // The same reading with the other state's words must fail: the reading is not satisfied by any page.
    const other = state === 'deleted' ? 'not-found' : 'deleted';
    say(
      (await goneProblems(page, GONE[other])).length > 0,
      where,
      `${state}: control, the reading with the words of ${other} reports a problem`,
    );
    const after = await readRects(page, specs);
    for (const { name } of specs.filter((spec) => spec.name !== 'panel')) {
      const a = before[name];
      const b = after[name];
      const stayed =
        a !== null && b !== null && [0, 1, 3].every((k) => round2(Math.abs(a[k] - b[k])) <= 0.001);
      say(
        stayed,
        where,
        `${state}: ${name} stays where the loading page had it`,
        stayed ? '' : `loading ${JSON.stringify(a)} ${state} ${JSON.stringify(b)}`,
      );
    }

    if (SHOTS)
      await page.screenshot({
        path: path.join(SHOTS, `K2c-2-detail-${state}-${engine}-void-${viewportName}.png`),
      });
    await context.close();
  }
}

/**
 * The window made wider or narrower lays the facts out again: every row of a key-value list is as high as what it holds, so that no value is drawn over the next row. WebKit kept a row's height from the old width where the list let its
 * rows be sized by their least height, and a value that came to wrap ran into the row under it.
 */
async function resized(browser, engine, viewportName, origin) {
  const where = `${engine} ${viewportName} resized`;
  const { page, context } = await openCase(browser, origin, 'detail', NATIVE[viewportName], {
    ready: '[data-ov-part="tabs"]',
    extra: '&state=ready',
  });
  // A value of two lines where the window is narrow and one where it is wide, as a Deployment's strategy is.
  await page.evaluate(() => {
    document.querySelector('[data-detail-section="details"] [data-ov-part="value"]').textContent =
      'Rolling update · max surge 25%, max unavailable 1, one at a time';
  });
  for (const width of [1440, 900, 820, 1440, 820]) {
    await page.setViewportSize({ width, height: NATIVE[viewportName].height });
    await sleep(150);
    const spilled = await page.evaluate(() =>
      [...document.querySelectorAll('[data-ov-part="key-value"] [data-ov-part="row"]')].flatMap(
        (row) => {
          const { bottom } = row.getBoundingClientRect();
          return [...row.children].some((cell) => cell.getBoundingClientRect().bottom > bottom + 1)
            ? [row.textContent.slice(0, 40)]
            : [];
        },
      ),
    );
    say(
      spilled.length === 0,
      where,
      `at ${width} px every fact stays in its own row`,
      spilled.join(' | '),
    );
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

console.log(
  `${failures === 0 ? 'PASS' : 'FAIL'}: ${lines} readings, ${failures} outside the tolerance`,
);
process.exit(failures === 0 ? 0 : 1);
