// Probes the one row over a log and over a terminal for room: at every width of a pane from 280 to 1600 px, for each way a session stands, nothing in the row is covered, cut off or outside it. What the row says less of is the product's order of giving way
// (SessionRow.tsx, LogView.tsx); what must always be there is checked here.
//
//   node ui-next/shell/probes/panel-rows-probe.mjs
// Then what changes a row that is as wide as it was (a word that comes late, a larger text), what is read out and what More actions has where the row says less, the search opened over the row while it is resized, and the keyboard on a control that gives way.
//
//   ENGINES=webkit,chromium   STEP=20 (the step of the widths)   SHOTS=<dir>   REPORT=<file>   BUILD_CACHE=<dir>
//   NEGATIVE_CONTROL=<name>   plants one fault in the page and passes only when the probe sees it:
//                               covered   the end of the words lies under the tools, as a lane that shrinks lets it
//                               left      the row has a tool more than it has room for
//                               cut       the name of the connection may be cut at any width
import { execFileSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sharedBuild } from '../../../packages/kit/probes/build-cache.mjs';
import { ENGINES, launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { serve } from '../../../packages/kit/probes/serve.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const STEP = Number(process.env.STEP ?? 20);
const { SHOTS, REPORT } = process.env;
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const CONTROLS = {
  covered: {
    css: '[data-shell-part="terminalLane"] { min-inline-size: 0 !important; flex: 1 1 0 !important; }',
    expected: /is covered/,
  },
  left: {
    css: '[data-shell-part="terminalRow"]::before { content: ""; flex: 0 0 0px; } [data-shell-part="terminalRow"] [role="toolbar"] { position: relative; inset-inline-start: 60px; }',
    expected: /is outside the row/,
  },
  cut: {
    css: '[data-shell-part="sessionPlace"] { min-inline-size: 0 !important; flex: 0 0 90px !important; } [data-shell-part="sessionPlace"] * { min-inline-size: 0 !important; flex-shrink: 1 !important; }',
    expected: /the name is cut/,
  },
};
if (CONTROL !== '' && CONTROLS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const LONG = 'arn:aws:eks:eu-central-1:123456789012:cluster/payments-production-blue';
const CASES = [];
for (const name of ['kind-pnl-prod', LONG])
  for (const other of [false, true])
    for (const paired of [false, true]) {
      for (const state of ['running', 'exited', 'taken', 'free', 'failed'])
        CASES.push({ kind: 'terminal', name, other, paired, state });
      for (const sources of [1, 3]) CASES.push({ kind: 'log', name, other, paired, sources });
      CASES.push({ kind: 'gone', name, other, paired });
    }
for (const state of ['running', 'exited']) CASES.push({ kind: 'terminal', state });
CASES.push({ kind: 'log', name: 'kind-pnl-prod', reads: false });
// A longer word than PRODUCTION, and short names in wide letters.
for (const name of ['kind-pnl-prod', LONG, 'MWMWMWM', '生产集群东区'])
  for (const other of [false, true]) {
    CASES.push({ kind: 'log', name, other, sources: 3, unknown: true });
    CASES.push({ kind: 'terminal', name, other, state: 'exited', unknown: true });
  }

/** What changes in a row that is as wide as it was, or while a person is in it: each is done to a page with the case drawn at `width`, and answers what is wrong. */
const EVENTS = [
  {
    name: 'the environment comes late',
    given: { kind: 'terminal', name: 'kind-pnl-prod', other: true, state: 'exited', late: true },
    widths: [360, 420, 480, 560, 640, 760],
    act: () => window.__rows.tell(),
  },
  {
    name: 'the environment comes late',
    given: { kind: 'log', name: 'kind-pnl-prod', other: true, sources: 3, late: true },
    widths: [300, 420, 560, 700, 900, 1200],
    act: () => window.__rows.tell(),
  },
  {
    name: 'the text is 125%',
    given: { kind: 'terminal', name: 'kind-pnl-prod', other: true, state: 'exited' },
    widths: [400, 480, 560, 640, 760, 1000],
    act: () => document.documentElement.style.setProperty('--ov-text-scale', '1.25'),
  },
  {
    name: 'the text is 125%',
    given: { kind: 'log', name: 'kind-pnl-prod', other: true, sources: 3 },
    widths: [400, 560, 700, 900, 1200, 1500],
    act: () => document.documentElement.style.setProperty('--ov-text-scale', '1.25'),
  },
];

/** What has given way of a log: More actions has it, and a person who cannot see the row is told all it says. */
async function checkLeast(page, fail) {
  const words = await page.evaluate(() => {
    const place = document.querySelector('[data-shell-part="sessionPlace"]');
    const heard = [];
    const walk = document.createTreeWalker(place, NodeFilter.SHOW_TEXT);
    while (walk.nextNode()) {
      const { parentElement } = walk.currentNode;
      if (parentElement.checkVisibility({ visibilityProperty: true }))
        heard.push(walk.currentNode.data);
    }
    return heard.join(' ');
  });
  for (const wanted of ['kind-pnl-prod', 'checkout-api-6c694bb868-vb542/app', 'kind-pnl-stage'])
    if (!words.includes(wanted)) fail(`"${wanted}" is not read out: ${JSON.stringify(words)}`);
}

/** Reads the row as it stands: what is wrong with it, in words. */
const READ = ({ long, state }) => {
  const row = document.querySelector(
    '[data-shell-part="terminalRow"], [data-shell-part="goneRow"], [aria-label="Log filters"]',
  );
  const wrong = [];
  const edge = row.getBoundingClientRect();
  const least =
    ['least', 'last'].includes(row.dataset.ovRoom) ||
    row.closest('[data-ov-room="least"], [data-ov-room="last"]') !== null;
  const seen = (one) => {
    const box = one.getBoundingClientRect();
    // What is only read out is a pixel.
    const { visibility } = getComputedStyle(one);
    return (
      box.width > 1 &&
      box.height > 1 &&
      visibility !== 'hidden' &&
      one.closest('[data-place-tile] [class*="words"]') === null
    );
  };
  const called = (one) =>
    one.getAttribute('aria-label') ?? (one.textContent || one.dataset.shellPart || one.tagName);
  const controls = [...row.querySelectorAll('button, input')].filter(seen);
  for (const one of controls) {
    const box = one.getBoundingClientRect();
    if (box.left < edge.left - 0.5 || box.right > edge.right + 0.5)
      wrong.push(`${called(one)} is outside the row by ${Math.round(box.right - edge.right)} px`);
    const middle = [box.left + box.width / 2, box.top + box.height / 2];
    const holder = one.matches('input') ? one.parentElement.parentElement : one;
    for (const [x, y] of [
      middle,
      [box.left + 2, middle[1]],
      [box.right - 2, middle[1]],
      [middle[0], box.top + 2],
      [middle[0], box.bottom - 2],
    ]) {
      const hit = document.elementFromPoint(x, y);
      if (hit === null || !holder.contains(hit)) {
        wrong.push(
          `${called(one)} is covered${hit === null ? '' : ` by ${called(hit).slice(0, 40)}`}`,
        );
        break;
      }
    }
  }

  const words = [
    ...row.querySelectorAll(
      '[data-shell-part="sessionPlace"] b, [data-shell-part="plate"], [data-shell-part="terminalLane"] > span:first-child',
    ),
  ].filter(seen);
  // A name that is cut is as wide as what cuts it.
  const boxes = words.map((one) => [
    called(one),
    (one.matches('b') ? one.parentElement : one).getBoundingClientRect(),
  ]);
  for (const [name, box] of boxes) {
    if (box.left < edge.left - 0.5 || box.right > edge.right + 0.5)
      wrong.push(`"${name.slice(0, 30)}" is outside the row`);
    for (const one of controls) {
      const other = one.getBoundingClientRect();
      if (box.right > other.left + 0.5 && box.left < other.right - 0.5)
        wrong.push(`"${name.slice(0, 30)}" is covered: it lies over ${called(one)}`);
    }
  }

  const warning = row.querySelector('[data-shell-part="otherPage"]');
  // Where it has no room it is a pixel, which is read out.
  const beside = (warning?.clientWidth ?? 0) > 1 ? (warning?.querySelector('svg') ?? null) : null;
  const plated = row.querySelector('[data-shell-part="plate"]');
  if (
    beside !== null &&
    plated !== null &&
    seen(beside) &&
    seen(plated) &&
    plated.getBoundingClientRect().right > beside.getBoundingClientRect().left + 0.5
  )
    wrong.push('the environment lies over the warning');
  const cut = (one) => one !== null && one.scrollWidth > one.clientWidth + 1;
  const text = row.querySelector('[data-shell-part="sessionPlace"] b')?.parentElement ?? null;
  if (text === null || !seen(text)) wrong.push('whose it is is not said');
  else if (cut(text) && !(least && long)) wrong.push(`the name is cut at ${row.clientWidth} px`);
  // A cut name leaves no room unused: what is free in the row is at most a gap wide.
  const ends = [...row.children]
    .filter(
      (one) => one.getClientRects().length > 0 && getComputedStyle(one).position !== 'absolute',
    )
    .map((one) => one.getBoundingClientRect())
    .sort((a, b) => a.left - b.left);
  const free = Math.max(0, ...ends.slice(1).map((box, index) => box.left - ends[index].right));
  const place = row.querySelector('[data-shell-part="sessionPlace"]')?.clientWidth ?? 0;
  if (cut(text) && least && free > 24 && place < 166)
    wrong.push(
      `the name is cut beside ${Math.round(free)} px that are free at ${row.clientWidth} px`,
    );
  const plate = row.querySelector('[data-shell-part="plate"]');
  const sources = row.querySelector('[data-ov-part="source-chips"] button');
  const room = row.closest('[data-ov-room]')?.dataset.ovRoom;
  if (
    sources !== null &&
    ['wide', 'narrow', 'menus'].includes(room) &&
    [sources, ...sources.querySelectorAll('*')].some((one) => one.scrollWidth > one.clientWidth + 1)
  )
    wrong.push(`the words of the sources are cut at ${row.clientWidth} px`);
  // A word that is longer may be cut at the very least, and its tip has it.
  const whole =
    plate === null ||
    !cut(plate) ||
    (least && (plate.dataset.ovTip ?? '').startsWith(plate.textContent));
  if (plate !== null && (!whole || !seen(plate))) wrong.push('the environment is cut');
  const lane = row.querySelector('[data-shell-part="terminalLane"] > span:first-child');
  if (lane !== null && lane.getClientRects().length > 0 && !least && cut(lane))
    wrong.push('how it ended is cut');
  if (lane !== null && lane.getBoundingClientRect().width < 24) wrong.push('how it ended is gone');
  const has = (selector) => [...row.querySelectorAll(selector)].some(seen);
  if ((state === 'exited' || state === 'failed') && !has('[data-shell-part="terminalRestart"]'))
    wrong.push('Restart is not there');
  if (state === 'free' && !has('[data-shell-part="terminalTakeBack"]'))
    wrong.push('Take it back is not there');
  if (
    row.dataset.shellPart !== 'goneRow' &&
    !has('[data-log-tool="more"], [data-terminal-tool="more"]')
  )
    wrong.push('More actions is not there');
  const input = row.querySelector('input[type="search"]');
  // At the very least the search is in More actions, which is read apart.
  if (
    row.matches('[aria-label="Log filters"]') &&
    row.closest('[data-ov-room]').dataset.ovRoom !== 'bare'
  ) {
    const glyph = has('[data-ov-part="search-glyph"]');
    if (!glyph && (input === null || !seen(input))) wrong.push('there is no search');
    if (!glyph && input !== null) {
      const style = getComputedStyle(input);
      const room =
        input.clientWidth -
        Number.parseFloat(style.paddingLeft) -
        Number.parseFloat(style.paddingRight);
      if (room < 60) wrong.push(`the search has ${Math.round(room)} px for its text`);
    }
  }

  return {
    wrong,
    height: edge.height,
    room: row.closest('[data-ov-room]')?.dataset.ovRoom ?? 'wide',
    controls: controls.length,
  };
};

const dist =
  process.env.FIXTURE_DIST ??
  sharedBuild({
    kind: 'panel-rows-fixture',
    mode: 'production',
    build: (out, env) =>
      execFileSync('node', [path.join(here, 'panel-rows-build.mjs'), out], {
        cwd: repo,
        env: { ...env, NODE_ENV: 'production' },
        stdio: 'pipe',
      }),
  });
const { server, url } = await serve(dist);
const failures = [];
const report = {};
try {
  for (const engine of CONTROL === '' ? engineNames : engineNames.slice(0, 1)) {
    const browser = await launch(engine);
    const page = await browser.newPage({ viewport: { width: 1640, height: 900 } });
    page.on('pageerror', (error) => {
      // The browser says that it tells of a size in the next frame: it draws every one.
      if (!error.message.startsWith('ResizeObserver loop'))
        failures.push(`${engine}: ${error.message}`);
    });
    await page.goto(new URL('shell/probes/panel-rows-fixture.html', url).href);
    await page.waitForFunction(() => window.__rows !== undefined);
    await page.evaluate(() => document.fonts.ready);
    if (CONTROL !== '') await page.addStyleTag({ content: CONTROLS[CONTROL].css });
    for (const given of CASES) {
      const label = `${engine} ${Object.entries(given)
        .map(([key, value]) =>
          key === 'name' ? (value === LONG ? 'long name' : 'name') : `${key} ${value}`,
        )
        .join(', ')}`;
      await page.evaluate((one) => {
        window.__show = window.__rows.draw({ ...one, width: 1600 });
      }, given);
      const rooms = {};
      // Narrower and then wider again: a row that gave way takes its room back.
      const widths = [];
      // A pane of a pair is 360 px at the least (core/panel/state.ts).
      for (let width = 1600; width >= (given.paired ? 360 : 280); width -= STEP) widths.push(width);
      for (const width of [...widths, 700, 1600]) {
        const read = await page.evaluate(
          async ([size, about, source]) => {
            window.__show(size);
            await new Promise((resolve) =>
              requestAnimationFrame(() => requestAnimationFrame(resolve)),
            );
            return new Function(`return (${source})`)()(about);
          },
          [width, { long: given.name === LONG, state: given.state }, READ.toString()],
        );
        if (read.height !== 36) read.wrong.push(`the row is ${read.height} px high`);
        for (const one of new Set(read.wrong)) failures.push(`${label}, ${width} px: ${one}`);
        rooms[read.room] ??= width;
        if (SHOTS && [1600, 700, 480, 360, 280].includes(width) && engine === 'webkit') {
          mkdirSync(SHOTS, { recursive: true });
          await page
            .locator('[data-fixture="box"]')
            .screenshot({
              path: path.join(SHOTS, `${label.replaceAll(/[ ,]+/g, '-')}-${width}.png`),
            });
        }
      }
      report[label] = rooms;
    }
    if (CONTROL === '') {
      const say = (what) => (problem) => failures.push(`${engine} ${what}: ${problem}`);
      const settle = () =>
        page.evaluate(
          () =>
            new Promise((resolve) =>
              requestAnimationFrame(() =>
                requestAnimationFrame(() => requestAnimationFrame(resolve)),
              ),
            ),
        );
      const draw = async (given, width) => {
        await page.evaluate(
          (one) => {
            document.documentElement.style.removeProperty('--ov-text-scale');
            window.__show = window.__rows.draw(one);
          },
          { ...given, width },
        );
        await settle();
      };

      const size = async (width) => {
        await page.evaluate((next) => window.__show(next), width);
        await settle();
      };

      const wrong = (given) => page.evaluate(READ, { long: false, state: given.state });
      for (const { name, given, widths, act } of EVENTS)
        for (const width of widths) {
          await draw(given, width);
          await page.evaluate(act);
          await settle();
          for (const one of new Set((await wrong(given)).wrong))
            say(`${given.kind}, ${name}, ${width} px`)(one);
        }

      // What a person who cannot see the row hears, and what More actions has, at the least.
      const log = { kind: 'log', name: 'kind-pnl-prod', other: true, sources: 3 };
      const terminal = { kind: 'terminal', name: 'kind-pnl-prod', other: true, state: 'exited' };
      for (const given of [log, terminal])
        for (const width of [280, 420, 700, 1600]) {
          await draw(given, width);
          await checkLeast(page, say(`${given.kind}, heard, ${width} px`));
        }

      const items = async () => {
        // The first lines of the log change what the menu says, which closes one that is open.
        await sleep(500);
        await page.locator('[data-log-tool="more"]').click();
        await page.waitForSelector('[role=menu]');
        const read = await page
          .locator('[role=menu] [role=menuitem]')
          .evaluateAll((all) => all.map((one) => one.textContent));
        await page.keyboard.press('Escape');
        return read;
      };
      for (const width of [280, 340, 420, 520, 700]) {
        await draw(log, width);
        const inRow = await page.evaluate(() =>
          [...document.querySelectorAll('[aria-label="Log filters"] button, [role=radio]')]
            .filter((one) => one.getClientRects().length > 0)
            .map((one) => one.getAttribute('aria-label') ?? one.textContent)
            .join('|'),
        );
        const inMenu = (await items()).join('|');
        const both = `${inRow}|${inMenu}`;
        for (const [what, there] of [
          ['the level', /Minimum level/],
          ['what is read', /Latest lines/],
          ['the sources', /of 3 sources/],
          ['Follow', /Follow|Stop following/],
          ['Pause', /Pause log updates/],
          ['Clear', /Clear/],
          ['the next match', /Next match/],
        ])
          if (!there.test(both))
            say(`log, ${width} px`)(
              `${what} is neither in the row (${inRow}) nor in More actions (${inMenu})`,
            );
      }

      // What is not as usual keeps its word: a level that holds lines back, a log of before, sources that are off.
      const dead = { ...log, previous: true };
      await draw(dead, 1600);
      await page.getByRole('radio', { name: 'Error+' }).click();
      for (let width = 1600; width >= 360; width -= 40) {
        await size(width);
        for (const one of (await wrong(dead)).wrong) say(`log of before, Error+, ${width} px`)(one);
        const drawn = await page.evaluate(() => {
          const row = document.querySelector('[aria-label="Log filters"]');
          const whole = (one) => {
            const box = one.getBoundingClientRect();
            const style = getComputedStyle(one);
            return (
              box.width > 8 &&
              Number.parseFloat(style.fontSize) > 8 &&
              one.scrollWidth <= one.clientWidth + 1 &&
              one.closest('[role=radio]:not([aria-checked="true"])') === null
            );
          };
          return ['Error+', 'Previous container'].filter(
            (word) =>
              ![...row.querySelectorAll('*')].some(
                (one) =>
                  [...one.childNodes].some(
                    (node) => node.nodeType === 3 && node.data.trim() === word,
                  ) && whole(one),
              ),
          );
        });
        for (const word of drawn)
          say(`log of before, Error+, ${width} px`)(`"${word}" is not said`);
      }

      if (!(await items()).includes('Search logs'))
        say('log of before, Error+, 360 px')('More actions does not have the search');

      // A pane of a split terminal goes down to 80 px.
      for (const state of ['running', 'exited', 'free'])
        for (let width = 280; width >= 80; width -= 20) {
          await draw({ ...terminal, state }, width);
          for (const one of (await wrong({ ...terminal, state })).wrong)
            if (/outside the row|is covered by|More actions is not/.test(one))
              say(`terminal ${state}, ${width} px`)(one);
        }

      // The search that was opened over the row: wider and closed, then narrow again, the row is whole; made wide with the keyboard in it, it keeps it.
      const glyph = '[data-ov-part="search-glyph"]';
      await draw(log, 480);
      await page.locator(glyph).click();
      await size(1500);
      await page.evaluate(() => document.activeElement.blur());
      await size(480);
      for (const one of (await wrong(log)).wrong)
        say('log, the search opened, wide, left, narrow')(one);
      await draw(log, 360);
      await page.locator(glyph).click();
      await page.keyboard.type('request');
      await settle();
      for (const one of await page.evaluate(() => {
        const row = document.querySelector('[aria-label="Log filters"]');
        const edge = row.getBoundingClientRect();
        const seen = [...row.querySelectorAll('button, input, b')].filter(
          (one) => one.getClientRects().length > 0,
        );
        return [
          ...seen
            .filter((one) => one.getBoundingClientRect().right > edge.right + 0.5)
            .map((one) => `${one.getAttribute('aria-label')} is outside the row`),
          ...(seen.some((one) => one.matches('b')) ? ['the name stands beside the search'] : []),
          ...(seen.some((one) => one.getAttribute('aria-label') === 'Next match')
            ? []
            : ['there is no Next match']),
        ];
      }))
        say('log, the search open, 360 px')(one);
      await draw(log, 480);
      await page.locator(glyph).click();
      await page.keyboard.type('pay');
      for (const width of [600, 900, 1500, 480]) {
        await size(width);
        const at = await page.evaluate(() => [
          document.activeElement?.getAttribute('aria-label'),
          document.querySelector('input[type="search"]')?.value,
        ]);
        if (at[0] !== 'Search logs' || at[1] !== 'pay')
          say(`log, the search open, ${width} px`)(`the keyboard is on ${JSON.stringify(at)}`);
      }

      // The keyboard on a control that gives way goes to its new place, or to More actions.
      for (const [given, selector, name] of [
        [terminal, '[data-terminal-tool="find"]', 'More actions'],
        [terminal, '[data-terminal-tool="split"]', 'More actions'],
        [log, '[aria-label="Next match"]', 'More actions'],
        [log, '[data-log-tool="clear"]', 'More actions'],
        [log, 'input[type="search"]', 'Search logs'],
        [log, '[role=radio][tabindex="0"]', 'More actions'],
      ]) {
        await draw(given, 1600);
        await page.locator(selector).focus();
        await size(300);
        const at = await page.evaluate(
          () => document.activeElement?.getAttribute('aria-label') ?? null,
        );
        if (at !== name)
          say(`${given.kind}, the keyboard on ${selector}`)(
            `it is on ${String(at)}, wanted ${name}`,
          );
      }
    }

    await browser.close();
  }
} finally {
  server.close();
}

if (REPORT) writeFileSync(REPORT, JSON.stringify({ failures, report }, null, 1));
if (CONTROL !== '') {
  const seen = failures.filter((one) => CONTROLS[CONTROL].expected.test(one));
  console.log(
    seen.length > 0
      ? `NEGATIVE CONTROL ${CONTROL}: detected (${seen[0]})`
      : `NEGATIVE CONTROL ${CONTROL}: NOT DETECTED (${failures.length} other failures)`,
  );
  process.exit(seen.length > 0 ? 0 : 1);
}

console.log(`${Object.keys(report).length} rows at ${Math.floor(1320 / STEP) + 3} widths`);
if (failures.length > 0) {
  console.log(`${failures.length} failures:\n  ${failures.join('\n  ')}`);
  process.exit(1);
}
