// Probes the kit's Tree on the real `ui-next` parts page, in WebKit and Chromium.
//
//   pnpm --filter @omniviewdev/kit run build && node packages/kit/probes/tree-probe.mjs      (DIST=<dir> to reuse a build)
//
// Per engine and viewport it measures, with layout:
//   indent    every row's fill stands 6 px off both edges of the tree (a row is a rounded bar, as every chosen row is), and the row starts at the row inset in it plus its depth times the indent step; its chevron slot is 16 px wide and its label starts one gap after it (after the glyph slot too, when the tree has glyphs)
//   gutter    a child's chevron stands exactly under its parent's label (no glyphs) or glyph (glyphs); the labels of the leaves of one level stand at one x, whether a sibling is a group or not
//   rows      every row is as high as the density's row height, in the comfortable density and in the compact one, and as wide as the tree less those 6 px on each side
//   window    ten thousand rows: no more than 60 rows in the document, End focuses the last row and brings it into view, an arrow key moves the one Tab stop
// Exit code 1 when anything differs.
import { writeFileSync } from 'node:fs';
import { ENGINES, VIEWPORTS, launch } from './probe-lib.mjs';
import { buildUiNext, serve } from './serve.mjs';

const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? '1440x900,1280x800').split(',');
const failures = [];
const report = {};
const fail = (where, what) => failures.push(`${where}: ${what}`);
/** What the fill of a row stands off the edges of its tree: the 6 px of every row of a list (`Tree.module.css`, `DataTable.module.css`). */
const OFF = 6;
const close = (a, b) => Math.abs(a - b) <= 0.5;

/** The geometry of every row of one example, from the page: the scale, the tree, and for each row its slots. */
const read = (page, example) =>
  page
    .locator(`[data-example="${example}"] [role="tree"]`)
    .first()
    .evaluate((tree) => {
      const px = (name) => Number.parseFloat(getComputedStyle(tree).getPropertyValue(name));
      const box = tree.getBoundingClientRect();
      return {
        inset: px('--ov-row-inset'),
        step: px('--ov-indent-step'),
        slot: px('--ov-disclosure-size'),
        gap: px('--ov-indent-gap'),
        glyph: px('--ov-glyph-size'),
        height: px('--ov-row-height'),
        // To the edge that is seen: the bar of a list of rows lies in the 6 px beside them.
        tree: { left: box.left + tree.clientLeft, width: tree.offsetWidth - 2 * tree.clientLeft },
        rows: [...tree.querySelectorAll('[role="treeitem"]')].map((row) => {
          const rect = row.getBoundingClientRect();
          const part = (name) =>
            row.querySelector(`[data-ov-part="${name}"]`)?.getBoundingClientRect();
          return {
            id: row.getAttribute('data-ov-id'),
            depth: Number(row.getAttribute('data-ov-depth')),
            group: row.hasAttribute('aria-expanded'),
            left: rect.left,
            width: rect.width,
            height: rect.height,
            chevron: part('disclosure')?.left,
            chevronWidth: part('disclosure')?.width,
            glyph: part('glyph')?.left,
            label: part('label')?.left,
          };
        }),
      };
    });

function indent(where, example, data, glyphs) {
  const parentOf = new Map();
  let ancestors = [];
  for (const row of data.rows) {
    ancestors = ancestors.slice(0, row.depth);
    parentOf.set(row.id, ancestors.at(-1));
    ancestors.push(row);
  }

  const byId = new Map(data.rows.map((row) => [row.id, row]));
  const levels = new Map();
  for (const row of data.rows) {
    const start = data.tree.left + OFF + data.inset + row.depth * data.step;
    if (!close(row.chevron, start))
      fail(
        where,
        `${example} ${row.id}: chevron slot at ${row.chevron - data.tree.left}, wanted ${start - data.tree.left}`,
      );
    if (!close(row.chevronWidth, data.slot))
      fail(
        where,
        `${example} ${row.id}: chevron slot ${row.chevronWidth} wide, wanted ${data.slot}`,
      );
    const label = start + data.slot + data.gap + (glyphs ? data.glyph + data.gap : 0);
    if (!close(row.label, label))
      fail(
        where,
        `${example} ${row.id}: label at ${row.label - data.tree.left}, wanted ${label - data.tree.left}`,
      );
    if (glyphs && !close(row.glyph, start + data.slot + data.gap))
      fail(where, `${example} ${row.id}: glyph at ${row.glyph - data.tree.left}`);
    if (!close(row.left, data.tree.left + OFF) || !close(row.width, data.tree.width - 2 * OFF))
      fail(
        where,
        `${example} ${row.id}: row ${row.left - data.tree.left}+${row.width}, wanted ${OFF}+${data.tree.width - 2 * OFF}`,
      );
    if (!close(row.height, data.height))
      fail(where, `${example} ${row.id}: ${row.height} high, wanted ${data.height}`);
    const parent = byId.get(parentOf.get(row.id)?.id);
    if (parent !== undefined) {
      const under = glyphs ? parent.glyph : parent.label;
      if (!close(row.chevron, under))
        fail(
          where,
          `${example} ${row.id}: chevron at ${row.chevron - data.tree.left}, not under its parent's ${glyphs ? 'glyph' : 'label'} at ${under - data.tree.left}`,
        );
    }

    const seen = levels.get(row.depth) ?? new Set();
    seen.add(Math.round(row.label * 100));
    levels.set(row.depth, seen);
  }

  for (const [depth, xs] of levels) {
    if (xs.size !== 1)
      fail(where, `${example}: the labels of depth ${depth} stand at ${xs.size} different x`);
  }
}

async function window(page, where) {
  const tree = page.locator('[data-example="Tree/TenThousandRows"] [role="tree"]');
  const rows = await tree.locator('[role="treeitem"]').count();
  if (rows > 60 || rows < 10) fail(where, `ten thousand rows draw ${rows} rows in the document`);
  await tree.locator('[role="treeitem"]').first().focus();
  await page.keyboard.press('ArrowDown');
  const stops = await tree.locator('[role="treeitem"][tabindex="0"]').count();
  if (stops !== 1) fail(where, `${stops} Tab stops after an arrow key`);
  await page.keyboard.press('End');
  const last = tree.locator('[data-ov-id="g99.99"]');
  await last.waitFor({ timeout: 2000 });
  const focused = await page.evaluate(() => document.activeElement?.getAttribute('data-ov-id'));
  if (focused !== 'g99.99') fail(where, `End focused ${focused}, not the last row`);
  const inside = await last.evaluate((row) => {
    const rect = row.getBoundingClientRect();
    const box = row.closest('[role="tree"]').getBoundingClientRect();
    return rect.top >= box.top - 0.5 && rect.bottom <= box.bottom + 0.5;
  });
  if (!inside) fail(where, 'the last row is not whole inside the tree after End');
  report[where].windowRows = rows;
}

const dist = buildUiNext();
const { server, partsUrl } = await serve(dist);
try {
  for (const engineName of engineNames) {
    const browser = await launch(engineName);
    for (const viewportName of viewportNames) {
      const where = `${engineName} ${viewportName}`;
      report[where] = {};
      const context = await browser.newContext({
        viewport: VIEWPORTS[viewportName] ?? { width: 1280, height: 800 },
      });
      const page = await context.newPage();
      const errors = [];
      let step = 'load';
      // The engine's own report that an observer's notifications were delivered a frame late is benign and is raised at load by the parts page whatever Tree does (measured with Tree's observer off).
      page.on('pageerror', (error) => {
        if (!error.message.startsWith('ResizeObserver loop'))
          errors.push(`${step}: ${error.message.slice(0, 200)}`);
      });
      await page.goto(partsUrl, { waitUntil: 'load' });
      await page.waitForSelector('[data-example="Tree/SettingsNavigation"] [role="treeitem"]');
      step = 'indent';
      for (const [example, glyphs] of [
        ['Tree/SettingsNavigation', false],
        ['Tree/Sidebar', true],
        ['Tree/Keymap', true],
      ]) {
        await page.locator(`[data-example="${example}"]`).scrollIntoViewIfNeeded();
        const data = await read(page, example);
        report[where][example] = data.rows.length;
        indent(where, example, data, glyphs);
      }

      step = 'compact';
      // The compact density changes the row height token, and the rows follow it.
      await page.evaluate(() =>
        document.documentElement.setAttribute('data-ov-density', 'compact'),
      );
      await page.waitForTimeout(100);
      indent(
        where,
        'Tree/SettingsNavigation (compact)',
        await read(page, 'Tree/SettingsNavigation'),
        false,
      );
      await page.evaluate(() =>
        document.documentElement.setAttribute('data-ov-density', 'comfortable'),
      );
      await page.locator('[data-example="Tree/TenThousandRows"]').scrollIntoViewIfNeeded();
      step = 'window';
      await window(page, where);
      if (errors.length) fail(where, `page errors: ${errors.join(' | ')}`);
      await context.close();
    }

    await browser.close();
  }
} finally {
  server.close();
}

console.log(
  failures.length
    ? `FAILURES (${failures.length}):\n  ${failures.join('\n  ')}`
    : `no failure: ${JSON.stringify(report)}`,
);
if (process.env.REPORT) writeFileSync(process.env.REPORT, JSON.stringify(report, null, 1));
if (failures.length) process.exitCode = 1;
