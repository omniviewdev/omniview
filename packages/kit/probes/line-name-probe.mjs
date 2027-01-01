// The name in the line of an object, in WebKit and Chromium: names of 2 to 60 letters, with the commands and the sections that kinds of objects have, in a line 360 to 1440 px wide (a window of 700 to 1440 px, also at 125 %).
//
//   pnpm --filter @omniviewdev/kit run build && node packages/kit/probes/line-name-probe.mjs      (EDITOR_KIT_DIST=<dir> for another build of the kit)
//
//   gone    the name is drawn: all of it, or 80 px at least (with no tabs that could fold, and below 500 px beside what is `wide`, it gives way to the commands)
//   first   a name that is as short as those 80 px or shorter is whole: the tabs fold before it is cut
//   hole    the name's place is not wider than the name while something beside it gives way
//   still   while work runs and as it ends well nothing moves by a px: the name, the tabs, the facts, Refresh, the page under the line; and the work lies over no tab and no name, and has room: 96 px at least
//   over    what stands in the line is not wider than the line, from 440 px on
//
// NEGATIVE_CONTROL=gone (the name gives way to nothing), hole (its place is as wide for a short name) or still (work stands in the line and not over it) plants one fault: exit 0 when it is seen and the clean line is silent. SHOTS=<dir> saves the line of each name at each width.
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { ENGINES, awaitFonts, launch, settle } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/line-name-fixture.html';
const WIDTHS = Array.from({ length: 55 }, (_, at) => 360 + 20 * at);
const LEAST = 80;
/** Below it an item of the host and a wide command alone are as wide as the line. */
const NARROW = 440;
/** The states of work that a command starts, as the header is told them: it runs, and ends well. */
const LONG = 'Upgrading the storefront to version 1.4.2 of its chart';
const cancel = [{ kind: 'cancel', label: 'Cancel', onSelect: null }];
const WORK = [
  {
    title: 'Scale',
    state: 'queued',
    text: 'Queued · waiting for a free worker',
    progress: 'indeterminate',
    actions: cancel,
  },
  { title: 'Refresh', state: 'running', text: 'Refreshing…', progress: 'indeterminate' },
  { title: 'Scale', state: 'paused', text: 'Paused', progress: 0.5, actions: cancel },
  { title: 'Upgrade', state: 'running', text: LONG, progress: 0.5, actions: cancel },
  { title: 'Refresh', state: 'succeeded', text: 'Updated' },
  { title: 'Upgrade', state: 'succeeded', text: `${LONG}. ${LONG}.` },
  { title: 'Scale', state: 'cancelled', text: 'Canceled', actions: cancel },
];
const CASES = [
  ['db', 'Rollout Restart', ['Overview', 'Containers', 'Permissions', 'Events', 'Editor'], 3],
  ['catalog', 'Rollout Restart', ['Overview', 'Containers', 'Permissions', 'Events', 'Editor'], 3],
  ['web-0', 'Logs', ['Overview', 'Containers', 'Permissions', 'Events', 'Editor'], 3],
  ['app-settings', '', ['Overview', 'Data', 'Used by', 'Permissions', 'Events', 'Editor'], 2],
  ['invoice-worker12', 'Trigger now', ['Overview', 'Jobs', 'Permissions', 'Events', 'Editor'], 2],
  ['payments-ledger-1', 'Logs', ['Overview', 'Containers', 'Permissions', 'Events'], 3],
  ['iiiiiiiillllllll-1', 'Logs', ['Overview', 'Containers', 'Permissions', 'Events'], 1],
  ['catalog-7df9cbcd9d-6wtcg', 'Logs', ['Overview', 'Containers', 'Permissions', 'Events'], 3],
  ['a-name-that-goes-on-and-on-to-sixty-letters-and-ends-in-7x5nx', '', ['Overview'], 0],
  [
    'catalog-7df9cbcd9d-6wtcg',
    'Rollout Restart',
    ['Overview', 'Containers', 'Events'],
    3,
    { wide: true },
  ],
  [
    'web-0',
    'Synchronize all applications',
    ['Overview', 'Containers', 'Events'],
    3,
    { wide: true },
  ],
  [
    'catalog',
    'Rollout Restart',
    ['Overview', 'Events'],
    3,
    { before: 'Group: Namespace', wide: true },
  ],
  ['catalog-7df9cbcd9d-6wtcg', 'Logs', ['Overview', 'Events'], 1, { work: WORK[3], wide: true }],
  [
    'catalog-7df9cbcd9d-6wtcg',
    'Logs',
    ['Overview', 'Events'],
    0,
    { path: ['Acme', 'Storefront', 'Workloads'], wide: true },
  ],
  ['Deployments', 'Rollout Restart', [], 0],
  ['Validating webhook configurations', 'Rollout Restart', [], 0, { before: 'Group: Namespace' }],
].map(([name, primary, sections, facts, more]) => ({
  ...more,
  name,
  primary,
  sections,
  facts: ['Deployment', 'storefront', '12m'].slice(0, facts),
}));
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const CONTROLS = {
  gone: { says: /^(gone|first) /, css: 'h1 { min-width: 0 !important; }' },
  hole: { says: /^(hole|over) /, css: 'h1 { min-width: 20ch !important; }' },
  still: {
    says: /^(still|over|gone) /,
    css: '[role="group"]:has(> div > article) { position: static !important; }',
  },
};
if (CONTROL !== '' && CONTROLS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);

const read = (page) =>
  page.evaluate(() => {
    const line = document.querySelector('[data-ov-part="page-line"]');
    const title = line.querySelector('h1');
    // The whole name, as wide as its face draws it.
    const ruler = document.createElement('span');
    ruler.textContent = title.getAttribute('aria-label');
    ruler.style.cssText = 'position:absolute;white-space:pre;visibility:hidden';
    title.append(ruler);
    const whole = ruler.getBoundingClientRect().width;
    ruler.remove();
    const box = line.getBoundingClientRect();
    const ends = [...line.querySelectorAll('h1, button')]
      .filter((part) => part.checkVisibility({ visibilityProperty: true }))
      .map((part) => part.getBoundingClientRect().right);
    return {
      whole,
      drawn: title.getBoundingClientRect().width,
      over: Math.max(...ends) - box.right,
      wraps: box.height > 40,
      folded: line.querySelector('[data-ov-folded]') !== null,
    };
  });

/** Where everything is that work may not move, and where the work itself is. */
const placed = (page) =>
  page.evaluate(() => {
    const line = document.querySelector('[data-ov-part="page-line"]');
    const box = (element) => {
      const { x, y, width, height } = element.getBoundingClientRect();
      return [x, y, width, height].map((value) => Math.round(value * 100) / 100).join(' ');
    };
    const tabs = [...line.querySelectorAll('[role="tab"]:not([data-ov-folded])')];
    const work = line.querySelector('article')?.getBoundingClientRect();
    const name = line.querySelector('h1 > *').getBoundingClientRect();
    return {
      parts: {
        line: box(line),
        name: box(line.querySelector('h1')),
        tabs: tabs.map(box).join(),
        facts: [...document.querySelectorAll('[data-ov-fact]')].map(box).join(),
        refresh: box(line.querySelector('button[aria-label="Refresh"]')),
        page: box(document.querySelector('[data-ov-part="view-frame-body"]')),
      },
      work: work && work.width,
      asks: work && Math.ceil(line.querySelector('article [data-ov-clip]').scrollWidth),
      covers:
        work !== undefined &&
        [name, ...tabs.map((tab) => tab.getBoundingClientRect())].some(
          (one) => one.right > work.left + 0.5 && one.bottom > work.top && one.top < work.bottom,
        ),
    };
  });

/** Work at one width, from rest through each of its states and back. */
async function still(page, one, where, found) {
  const show = (work) =>
    page
      .evaluate((given) => window.lineProbe.show(given), { ...one, work })
      .then(() => settle(page));
  await show(null);
  const rest = await placed(page);
  for (const work of [...WORK, null]) {
    await show(work);
    const now = await placed(page);
    const words = work === null ? 'rest again' : `${work.state} "${work.text.slice(0, 12)}"`;
    const moved = Object.keys(rest.parts).filter((part) => rest.parts[part] !== now.parts[part]);
    if (moved.length > 0)
      found.push(
        `still ${where}: ${words} moves ${moved.map((part) => `${part} (${rest.parts[part]} to ${now.parts[part]})`).join(', ')}`,
      );
    if (now.covers) found.push(`still ${where}: ${words} covers the name or a tab`);
    if (work !== null && !(now.work >= Math.min(96, now.asks)))
      found.push(`still ${where}: ${words} has ${now.work} px`);
  }
}

const build = buildEditorFixture(fixture);
const failures = [];
let seen = true;
try {
  const { server, url } = await serve(build.output);
  try {
    for (const engine of (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',')) {
      const browser = await launch(engine);
      try {
        const run = async (css) => {
          const found = [];
          const page = await browser.newPage({ reducedMotion: 'reduce' });
          page.on('pageerror', (error) => found.push(`error ${error.message}`));
          await page.goto(new URL(fixture, url).href);
          if (css) await page.addStyleTag({ content: css });
          for (const one of CASES) {
            await page.evaluate((given) => window.lineProbe.show(given), { work: null, ...one });
            await awaitFonts(page);
            for (const width of CONTROL === '' ? WIDTHS : [600, 700]) {
              await page.setViewportSize({ width, height: 200 });
              await settle(page);
              const { whole, drawn, over, wraps, folded } = await read(page);
              const where = `${one.name} (${one.primary}) at ${width} px`;
              const px = `${drawn.toFixed(1)} of ${whole.toFixed(1)} px`;
              const yields = one.sections.length === 0 || (one.wide === true && width < 500);
              if (!yields && drawn < Math.min(whole, LEAST) - 0.5)
                found.push(`${whole <= LEAST ? 'first' : 'gone'} ${where}: ${px}`);
              // Under the name the tabs leave it the rest of its line.
              if (!wraps && folded && drawn > whole + 1) found.push(`hole ${where}: ${px}`);
              if (over > 0.5 && width >= NARROW)
                found.push(`over ${where}: ${over.toFixed(1)} px past the end`);
              if (
                one.work === undefined &&
                one.sections.length > 0 &&
                width % 60 === 0 &&
                width >= 440
              ) {
                await still(page, one, where, found);
                await page.evaluate((given) => window.lineProbe.show(given), {
                  work: null,
                  ...one,
                });
                await settle(page);
              }

              if (process.env.SHOTS && css === '') {
                mkdirSync(process.env.SHOTS, { recursive: true });
                await page.screenshot({
                  path: path.join(
                    process.env.SHOTS,
                    `${engine}-${CASES.indexOf(one)}-${one.name}-${width}.png`,
                  ),
                });
              }
            }
          }

          await page.close();
          return found;
        };
        const clean = await run('');
        failures.push(...clean.map((text) => `${engine}: ${text}`));
        if (CONTROL !== '') {
          const { css, says } = CONTROLS[CONTROL];
          const planted = await run(css);
          const detected = planted.length > 0 && planted.every((text) => says.test(text));
          seen &&= detected;
          console.log(
            `${engine}: ${detected ? 'detected' : 'NOT DETECTED'} ${CONTROL}: ${planted.join(' | ')}`,
          );
        }
      } finally {
        await browser.close();
      }
    }
  } finally {
    server.close();
  }
} finally {
  build.cleanup();
}

for (const text of failures) console.log(`FAIL ${text}`);
console.log(`line-name-probe: ${failures.length} failures`);
process.exitCode = failures.length === 0 && seen ? 0 : 1;
