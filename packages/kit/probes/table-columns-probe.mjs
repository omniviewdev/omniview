// The columns of a DataTable at the widths of a window, in WebKit and Chromium: a table of 4, 8 and 14 columns, as a list of resources declares them, and one of 5 with long words in a `flex` column that gives no text, 700 to 2880 px wide.
//
//   pnpm --filter @omniviewdev/kit run build && node packages/kit/probes/table-columns-probe.mjs      (EDITOR_KIT_DIST=<dir> for another build of the kit)
//
//   edge    the columns are as wide as the region that shows them (`clientWidth`), and the last cell ends where the fill of the row does: 6 px before the region's edge, the transparent border of the first and the last cell of every row
//   end     the last column before the commands has what it needs and no more: the row does not end in nothing
//   cut     no cell is cut while another column of words is wider than what it asks for
//   still   while rows with the same texts arrive the columns stand still, and a column that takes the width it has for the person's moves no other
//   drag    a dragged column has the width of the pointer, the rest shares what is left, and the edge holds
//
// NEGATIVE_CONTROL=short (a column has 40 px less than its share) or cut (a value longer than the table knows) plants one fault: exit 0 when it is seen and the clean table is silent. SHOTS=<dir> saves each table.
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { ENGINES, awaitFonts, launch, settle } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/table-columns-fixture.html';
const WIDTHS = [700, 1000, 1440, 1568, 1920, 2880];
const COUNTS = [4, 5, 8, 14];
const FILL = 6;
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const CONTROLS = {
  short: {
    says: /^edge /,
    css: 'table { width: 0 !important; } col:nth-child(4) { width: 110px !important; }',
  },
  cut: { says: /^cut /, css: 'td [data-ov-clip] { letter-spacing: 0.3em; }' },
};
if (CONTROL !== '' && CONTROLS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);

const read = (page) =>
  page.evaluate(() => {
    const region = document.querySelector('[data-ov-scroll-region]');
    const box = region.getBoundingClientRect();
    const cells = [...region.querySelectorAll('tbody tr[data-ov-index="0"] > td')];
    const heads = [...region.querySelectorAll('thead th')];
    const last = cells.at(-1);
    return {
      region: region.clientWidth,
      scrolls: region.scrollWidth > region.clientWidth,
      total: region.querySelector('table').getBoundingClientRect().width,
      end:
        last.getBoundingClientRect().right -
        Number.parseFloat(getComputedStyle(last).borderInlineEndWidth) -
        box.left,
      widths: heads.map((head) => head.getBoundingClientRect().width),
      words: heads.map((head) => head.textContent.trim()),
      cut: [...region.querySelectorAll('tbody td')]
        .filter(
          (cell) =>
            cell.scrollWidth > cell.clientWidth + 1 ||
            [...cell.querySelectorAll('[data-ov-clip]')].some(
              (part) => part.scrollWidth > part.clientWidth + 1,
            ),
        )
        .map((cell) => cell.cellIndex)
        .filter((at, index, all) => all.indexOf(at) === index),
    };
  });

/** What each word of a header asks for at least: more is room that a cut cell could have. */
const ASKS = { Name: 320, Namespace: 230, Status: 150 };
const near = (a, b) => Math.abs(a - b) <= 0.5;

async function inspect(page, width, count, fail) {
  const name = `${count} columns at ${width} px`;
  await page.setViewportSize({ width, height: 600 });
  const key = `${width}-${count}`;
  const show = async (amount) => {
    await page.evaluate(([...args]) => window.columnsProbe.show(...args), [count, amount, {}, key]);
    await awaitFonts(page);
    await settle(page);
    return read(page);
  };
  const at = await show(24);
  if (!at.scrolls) {
    if (!near(at.total, at.region) || !near(at.end, at.region - FILL))
      fail(
        `edge ${name}: the columns are ${at.total} px of ${at.region}, and the last cell ends at ${at.end}, wanted ${at.region - FILL}`,
      );
    const age = at.widths[at.words.indexOf('Age')];
    if (!near(age, 59))
      fail(`end ${name}: Age is ${age} px wide, wanted 59: the row ends in nothing`);
  }

  const roomy = at.words.flatMap((word, slot) =>
    ASKS[word] !== undefined && at.widths[slot] > ASKS[word] + 1 && !at.cut.includes(slot)
      ? [`${word} ${at.widths[slot]}`]
      : [],
  );
  if (at.cut.length > 0 && roomy.length > 0)
    fail(
      `cut ${name}: ${at.cut.map((slot) => at.words[slot]).join(', ')} is cut while there is room in ${roomy.join(', ')}`,
    );
  if (process.env.SHOTS) {
    mkdirSync(process.env.SHOTS, { recursive: true });
    await page.screenshot({ path: path.join(process.env.SHOTS, `${key}.png`) });
  }

  if (CONTROL !== '') return;
  const more = await show(400);
  if (at.region === more.region && !at.widths.every((one, slot) => near(one, more.widths[slot])))
    fail(`still ${name}: rows came and ${at.widths.join()} became ${more.widths.join()}`);
  if (more.scrolls) return;

  // The person's width: first the one it has, then 60 px less by a drag of its handle.
  const slot = more.words.indexOf('Name');
  await page.evaluate(
    (own) => window.columnsProbe.layout({ widths: { name: own } }),
    Math.round(more.widths[slot]),
  );
  await settle(page);
  const held = await read(page);
  if (!held.widths.every((one, index) => Math.abs(one - more.widths[index]) <= 1))
    fail(
      `still ${name}: a width taken as it is made ${more.widths.join()} into ${held.widths.join()}`,
    );
  const handle = await page.locator('thead th [data-ov-resize]').first().boundingBox();
  const x = handle.x + handle.width / 2;
  const y = handle.y + handle.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x - 60, y, { steps: 6 });
  // A drag is drawn in the frame after the pointer moved.
  await settle(page);
  const during = await read(page);
  // The kit's own limits: the least a name goes to, and the most a drag gives.
  const wanted = Math.min(800, Math.max(160, held.widths[slot] - 60));
  await page.mouse.up();
  await settle(page);
  const after = await read(page);
  for (const [when, one] of [
    ['during', during],
    ['after', after],
  ])
    if (
      Math.abs(one.widths[slot] - wanted) > 1 ||
      !near(one.end, one.region - FILL) ||
      !one.widths.every((wide, index) => index === slot || wide >= held.widths[index] - 1)
    )
      fail(
        `drag ${name}: ${when} it Name is ${one.widths[slot]} from ${held.widths[slot]}, wanted ${wanted}, the last cell ends at ${one.end} of ${one.region - FILL}, and the columns are ${one.widths.join()}`,
      );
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
          for (const width of CONTROL === '' ? WIDTHS : [1568])
            for (const count of CONTROL === '' ? COUNTS : [8])
              await inspect(page, width, count, (text) => found.push(text));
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
console.log(`table-columns-probe: ${failures.length} failures`);
process.exitCode = failures.length === 0 && seen ? 0 : 1;
