// The content of a view stands as far from the right edge of its sheet as from the left one, whether it scrolls or not (the owner's rule for every view; `ViewFrame`, the page host, `--ov-view-inset`). Over view-edges-fixture.tsx, in WebKit and
// Chromium, at four widths of the window, with little and with much in the view, with the app's own scrollbar and with bars that the system draws over the content.
//
//   inset   what each part of the view paints (its header, its body, its footer) begins and ends 12 px inside the sheet
//   still   it stands at the same pixels when the view has so much that it scrolls: a bar that comes moves nothing
//   lane    the lane of the bar lies within the right inset, at the edge of the sheet; a bar that the system draws over the content has none
//   rows    the rows of the sidebar stand 6 px off both its edges, and their lane is those 6 px
//
//   node ui-next/shell/probes/view-edges-probe.mjs
//   FIXTURE_DIST=<dir>  ENGINES=webkit,chromium  WIDTHS=1000,1440,1568,1920  REPORT=<file>  NEGATIVE_CONTROL=<name>  ASSERTION_OFF=<check>
import { writeFileSync } from 'node:fs';
import { ENGINES, launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { buildFixtures, open, serveFixtures, sleep } from './harness.mjs';

/** Each part of a view that ends at its edges, by what it paints. */
const CARDS = '[data-ov-part="section-card"]';
const HEADER = '[data-edge="header"]';
// What a table shows is as wide as its region without the lane.
const TABLE = '[data-ov-area="list"][data-ov-scroll-region]';
const PARTS = {
  sections: { cards: CARDS },
  frame: { header: HEADER, cards: CARDS },
  table: { header: HEADER, table: TABLE, foot: '[data-edge="foot"]' },
  'frame-table': { header: HEADER, table: TABLE },
  document: { header: HEADER, facts: CARDS },
  own: { header: HEADER, cards: CARDS },
  'own-full': { header: HEADER, cards: CARDS },
  'own-frame': { cards: CARDS },
  sheet: { cards: CARDS },
};
const INSET = 12;
const ROWS = 6;
const CONTROLS = {
  'padded-body': ['inset', '[data-ov-part="section-card"] { margin-inline-end: 17px !important; }'],
  'own-unfound': [
    'inset',
    '[data-own] { margin-inline-end: 0 !important; padding-inline-end: 0 !important; }',
  ],
  'late-bar': [
    'still',
    '[data-shell-part="page"], [data-ov-scroll-region], [data-ov-scrolls] { overflow-y: auto !important; }',
  ],
  'system-bar': ['lane', ':root *::-webkit-scrollbar { inline-size: 17px !important; }'],
  'wide-row-lane': [
    'rows',
    '[data-shell-region="sidebar"] [role="treeitem"] { inset-inline-end: 18px !important; }',
  ],
};
const control = process.env.NEGATIVE_CONTROL;
if (control !== undefined && CONTROLS[control] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);
const off = process.env.ASSERTION_OFF;
const engines = (
  process.env.ENGINES ?? (control ? 'webkit' : Object.keys(ENGINES).join(','))
).split(',');
const widths = (process.env.WIDTHS ?? (control ? '1440' : '1000,1440,1568,1920'))
  .split(',')
  .map(Number);

/** The edges, in px from those of the sheet (and of the sidebar): the left of the first and the right of the last of each part, and the lanes of what scrolls. */
const READ = ([parts, inSheet]) => {
  const r = (value) => Math.round(value * 100) / 100;
  const surface = document.querySelector('[data-shell-part="page"]');
  const around = inSheet
    ? document.querySelector('dialog[open] [data-ov-area="floating"]')
    : surface.closest('[data-ov-area="content"]');
  const outer = around.getBoundingClientRect();
  // Within its border.
  const sheet = {
    left: outer.left + around.clientLeft,
    right: outer.right - around.clientLeft,
    width: outer.width,
  };
  const edges = (elements, box) => {
    const rects = elements
      .map((el) => {
        const { left } = el.getBoundingClientRect();
        const start = left + el.clientLeft;
        return { left: start, right: start + el.clientWidth };
      })
      .filter(({ left, right }) => right > left);
    return rects.length === 0
      ? null
      : [
          r(Math.min(...rects.map(({ left }) => left)) - box.left),
          r(box.right - Math.max(...rects.map(({ right }) => right))),
        ];
  };
  const page = inSheet ? around : surface;
  const lanes = [
    page,
    ...page.querySelectorAll('[data-ov-scroll-region], [data-ov-scrolls], [data-own]'),
  ]
    .filter((el) => /auto|scroll/.test(getComputedStyle(el).overflowY))
    .map((el) => ({
      lane: el.offsetWidth - el.clientWidth - 2 * el.clientLeft,
      end: r(sheet.right - el.getBoundingClientRect().right),
      left: r(el.getBoundingClientRect().left - sheet.left),
    }));
  const sidebar = document.querySelector('[data-shell-region="sidebar"]');
  return {
    width: r(sheet.width),
    parts: Object.fromEntries(
      Object.entries(parts).map(([name, selector]) => [
        name,
        edges([...page.querySelectorAll(selector)], sheet),
      ]),
    ),
    lanes,
    rows: edges(
      [...sidebar.querySelectorAll('[role="treeitem"]')],
      sidebar.getBoundingClientRect(),
    ),
  };
};

const failures = [];
const report = {};
const fail = (check, where, what) => {
  if (off !== check) failures.push([check, `${where}: ${what}`]);
};
const near = (a, b) => Math.abs(a - b) <= 0.5;
const fixtures = await serveFixtures(buildFixtures('production'));
for (const engine of engines) {
  const browser = await launch(engine);
  for (const view of Object.keys(PARTS)) {
    for (const width of widths) {
      // Only WebKit on a Mac draws a bar over the content.
      for (const bars of engine === 'webkit' ? ['own', 'over'] : ['own']) {
        const reads = [];
        for (const long of [0, 1]) {
          const where = `${engine} ${view} ${String(width)} ${bars} ${long ? 'long' : 'short'}`;
          const { page, context, errors } = await open(
            browser,
            `${fixtures.origin}/shell/probes/view-edges-fixture.html?view=${view}&long=${String(long)}&bars=${bars}`,
            { width, height: 900 },
          );
          if (control) await page.addStyleTag({ content: CONTROLS[control][1] });
          await sleep(150);
          const got = await page.evaluate(READ, [PARTS[view], view === 'sheet']);
          report[where] = got;
          reads.push(got);
          for (const error of errors) fail('error', where, error);
          for (const [name, edges] of Object.entries(got.parts)) {
            // The text of a document begins at the left edge and its facts end at the right one.
            if (
              edges === null ||
              (name !== 'facts' && !near(edges[0], INSET)) ||
              !near(edges[1], INSET)
            )
              fail('inset', where, `the ${name} stands ${JSON.stringify(edges)} px off the edges`);
          }
          // A page keeps 4 px for a focus ring beside its lane; a table that fills the view takes the whole inset. The text of a document has its lane in the gap before the side.
          const wanted = /table/.test(view) ? INSET : INSET - 4;
          const at = got.lanes.filter(({ lane, end }) => lane > 0 && near(end, 0));
          if (
            bars === 'over'
              ? got.lanes.some(({ lane }) => lane > 0)
              : view !== 'document' && !(at.length === 1 && near(at[0].lane, wanted))
          )
            fail(
              'lane',
              where,
              `the lanes are ${JSON.stringify(got.lanes)}, wanted ${bars === 'over' ? 'none' : `one of ${String(wanted)} px at the edge of the sheet`}`,
            );
          if (got.rows === null || !near(got.rows[0], ROWS) || !near(got.rows[1], ROWS))
            fail(
              'rows',
              where,
              `the sidebar's rows stand ${JSON.stringify(got.rows)} px off its edges`,
            );
          await context.close();
        }
        const [short, long] = reads.map(({ parts, rows }) => JSON.stringify([parts, rows]));
        if (short !== long)
          fail(
            'still',
            `${engine} ${view} ${String(width)} ${bars}`,
            `${short} with little, ${long} with much`,
          );
      }
    }
  }
  await browser.close();
}
fixtures.server.close();

if (process.env.REPORT) writeFileSync(process.env.REPORT, `${JSON.stringify(report, null, 1)}\n`);
if (control) {
  const [check] = CONTROLS[control];
  const hit = failures.filter(([name]) => name === check);
  console.log(
    hit.length > 0
      ? `detected ${control}: ${check} (${String(hit.length)}, first: ${hit[0][1]})`
      : `NOT DETECTED: ${control} (${String(failures.length)} others)`,
  );
  process.exitCode = hit.length > 0 ? 0 : 1;
} else {
  console.log(
    `${String(Object.keys(report).length)} views read, ${String(failures.length)} failures`,
  );
  for (const [check, what] of failures) console.log(`  ${check} ${what}`);
  process.exitCode = failures.length > 0 ? 1 : 0;
}
