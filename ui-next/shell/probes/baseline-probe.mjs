// Words that share a line share a baseline: the guard of the kit's inline parts and of the lanes that put words of two sizes side by side.
//
// LOCAL ONLY, NOT RUN IN CI. No unit of scripts/ci/probe-units runs it and the manifest does not list it (it is in BY_HAND of scripts/ci/probe-shards.mjs, with the reason), so that the nightly run does not grow. Run it yourself before a push that
// touches an inline part of the kit (a state, a chip, a badge, a glyph, a tile), a lane that sets words of two sizes side by side, or a table cell, and put the command and its result in the pull request:
//
//   node ui-next/shell/probes/baseline-probe.mjs                                           every row, in WebKit and Chromium at both viewports: 16 s, 14 of them the build of the fixtures; exit 0 and `baseline probe: no failures`
//   FONT_DELAY_MS=40 node ui-next/shell/probes/baseline-probe.mjs                          the same with every font file held back, as a runner does (AGENTS rule 17)
//   CONTROLS=1 node ui-next/shell/probes/baseline-probe.mjs                                lists the negative controls and the assertion each is named for
//   NEGATIVE_CONTROL=<name> node ui-next/shell/probes/baseline-probe.mjs                   plants that fault: exit 0 when its assertion, and no other, saw it
//   NEGATIVE_CONTROL=<name> ASSERTION_OFF='<its assertion>' node ui-next/shell/probes/baseline-probe.mjs      the same fault with its assertion left out: exit 1 and `NOT DETECTED` is the proof (AGENTS rule 28); `<its assertion>` is the pattern `CONTROLS=1` prints, spaces included
//
// It builds two fixtures with the repository's own Vite configuration (a BUILD_CACHE directory, when one is set, is reused between runs): baseline-fixture.html, every inline part of the kit in a 13/16 line and in a 12/16 line, a table row, a key-value list,
// a section's heading lane, a disclosure, a page header, the window's Home and its Dev plugins page over invented data; and the Plugins page's own fixture (plugins-page/probes/fixture.html), the real window over a fake host. In
// WebKit and Chromium, at 1440 x 900 and 1280 x 800, it reads where each word stands and asserts, by name:
//
//   baseline <row>   every word of the row stands on the baseline of the row's first word, within 0.05 px: a part that carries words (a state, a chip, a badge's count) offers its words' baseline to the line it is in, and a lane of a
//                    title and a smaller fragment aligns them on it
//   glyph <row>      a glyph beside words is centred on their capitals, within 0.5 px (the engines place a line's words a fraction of a pixel apart, and a glyph is centred on the line)
//   height <row>     the line or the row is as tall as it is meant to be, within 0.02 px: a part on a line leaves it its height (or its own, when it is taller), and a row of a table or a list keeps its row height
//
// A word's baseline is read from the text itself: the top of the range of its first character, plus the ascent the engine gives a range in that face, size and line height (measured once for each, on a line of the same type out of
// the page). Words drawn from an attribute (the halves of a name cut in its middle) have no range: their box's first line is read instead.
//
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   REPORT=<file>   (the readings, as JSON)
//   NEGATIVE_CONTROL=<name>   plants ONE fault in the page (CONTROLS, below; `CONTROLS=1` lists them) and exits 0 when the assertion the control is named for, and no other, failed (Chromium at 1440 x 900)
//   ASSERTION_OFF=<regex>     with a control, drops the failures that match the control's own assertion, as if it were not there: the control must then go undetected (rule 28)
import { execFileSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sharedBuild } from '../../../packages/kit/probes/build-cache.mjs';
import { ENGINES, launch, settle } from '../../../packages/kit/probes/probe-lib.mjs';
import { NATIVE_VIEWPORTS, serveFixtures } from './harness.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');

/**
 * How far apart two baselines, a glyph's centre and the capitals it sits on, and a box and its height may be. Chromium rounds a face's ascent and descent to whole pixels, so the capitals of a line sit up to a quarter of a
 * pixel off the centre of the line in it, and the words of a part a pixel apart from where WebKit sets them: a glyph centred on a line or on a box is held to its words' capitals within `glyph`, and a line that sets a glyph
 * in its own flow (`data-bl-flow-glyph`: a glyph alone, a tile, a facet's decoration), which is centred on the capitals, may grow by `glyphLine` (a table cell, whose row must not grow, fills its line instead: DataTable).
 */
const TOLERANCE = { baseline: 0.05, glyph: 0.75, height: 0.02, glyphLine: 0.5 };

// The rows. A `line` of the fixture holds the line's own words (`[data-bl-ref]`) and one part (`[data-bl-part]`). A `row` is a lane or a row of a real part or page: `words` are the selectors of the words that share the first one's
// baseline, `glyphs` those of the glyphs centred on the capitals of the words named by `on` (the first by default), and `height` the height of the row's own box.
const ROWS = [
  {
    id: 'table',
    page: 'fixture',
    root: '[data-bl-case="table"] tr[data-ov-index]',
    words: [
      '[data-bl-cell="name"]',
      '[data-bl-cell="state"]',
      '[data-bl-cell="glyph"]',
      '[data-bl-cell="kind"]',
      '[data-bl-cell="access"]',
      '[data-bl-cell="ref"]',
      '[data-bl-cell="tag"]',
      '[data-bl-cell="path"]',
    ],
    glyphs: [
      ['[data-bl-glyph]', '[data-bl-cell="glyph"]'],
      ['[data-bl-cell="state"] > svg', '[data-bl-cell="state"]'],
      ['[data-bl-cell="kind"] svg', '[data-bl-cell="kind"]'],
    ],
    height: 24,
  },
  {
    id: 'key-value',
    page: 'fixture',
    root: '[data-bl-case="key-value"] [data-ov-part="row"]',
    words: ['[data-ov-part="label"]', '[data-ov-part="value"]'],
    height: 24,
  },
  {
    id: 'section-heading',
    page: 'fixture',
    root: '[data-bl-section] > [data-ov-part="lane"]',
    words: ['[data-ov-part="heading"]', '[data-ov-part="meta"]'],
    height: 29,
  },
  {
    id: 'disclosure',
    page: 'fixture',
    root: '[data-bl-disclosure] button',
    words: [':scope > span:not([data-ov-part])', '[data-ov-part="meta"]'],
    glyphs: [[':scope > svg']],
  },
  {
    id: 'page-header',
    page: 'fixture',
    root: '[data-bl-header] [data-ov-row]',
    words: ['h1', 'h1 > span'],
  },
  {
    id: 'home-plugin',
    page: 'fixture',
    root: '[data-bl-case="home"] [data-home-part="plugin"]',
    words: ['[data-ov-variant="title"]', '[data-ov-variant="caption"]'],
    glyphs: [[':scope > span[aria-hidden] svg'], [':scope > svg']],
    height: 28,
  },
  {
    id: 'dev-heading',
    page: 'fixture',
    root: '[data-bl-case="dev-plugins"] [data-dp-card] > [data-ov-part="lane"]',
    words: ['[data-ov-part="heading"]', '[data-ov-part="meta"]'],
    height: 29,
  },
  {
    id: 'dev-stage',
    page: 'fixture',
    root: '[data-bl-case="dev-plugins"] ul[aria-label="Stages"] > li',
    words: [':scope > span:first-child', '[data-ov-role]'],
    glyphs: [['[data-ov-role] > svg', '[data-ov-role]']],
    height: 16,
  },
  {
    id: 'dev-facts',
    page: 'fixture',
    root: '[data-bl-case="dev-plugins"] [data-dp-card] [data-ov-part="row"]',
    words: ['[data-ov-part="label"]', '[data-ov-part="value"]'],
    height: 24,
  },
  {
    id: 'plugins-row',
    page: 'plugins',
    root: '[data-pl-part="row-line2"]:has([data-pl-part="state-chip"])',
    words: ['[data-pl-part="state-chip"]', '[data-pl-part="row-sentence"]'],
    glyphs: [['[data-pl-part="state-chip"] > svg']],
    height: 16,
  },
  {
    id: 'plugins-head-meta',
    page: 'plugins',
    root: '[data-pl-part="head-meta"]',
    words: [
      '[data-pl-part="head-chip"]',
      '[data-pl-part="head-version"]',
      '[data-pl-part="head-origin"]',
    ],
    glyphs: [['[data-pl-part="head-chip"] > svg']],
    height: 20,
  },
];

// ---------------------------------------------------------------------------------------------------------------------------
// Page side: self-contained, reads only its argument.

function read({ rows, line }) {
  const round = (n) => Math.round(n * 1000) / 1000;
  const metricsOf = new Map();
  /** The ascent the engine gives a range of text in an element's type, its first line's baseline below the top of its line, and the height of its capitals: read once for each face, size, weight and line height, on a line out of the page. */
  const metrics = (element) => {
    const style = getComputedStyle(element);
    const key = [
      style.fontFamily,
      style.fontSize,
      style.fontWeight,
      style.fontStyle,
      style.lineHeight,
      style.fontFeatureSettings,
    ].join('|');
    const known = metricsOf.get(key);
    if (known !== undefined) return known;
    const box = document.createElement('div');
    box.setAttribute('aria-hidden', 'true');
    Object.assign(box.style, {
      position: 'absolute',
      left: '-10000px',
      top: '0',
      margin: '0',
      padding: '0',
      border: '0',
      whiteSpace: 'nowrap',
      fontFamily: style.fontFamily,
      fontSize: style.fontSize,
      fontWeight: style.fontWeight,
      fontStyle: style.fontStyle,
      lineHeight: style.lineHeight,
      fontFeatureSettings: style.fontFeatureSettings,
    });
    const mark = document.createElement('span');
    Object.assign(mark.style, { display: 'inline-block', width: '0', height: '0' });
    const text = document.createTextNode('Hxg');
    box.append(mark, text);
    document.body.append(box);
    const range = document.createRange();
    range.setStart(text, 0);
    range.setEnd(text, 1);
    const baseline = mark.getBoundingClientRect().bottom;
    const context = document.createElement('canvas').getContext('2d');
    context.font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
    const value = {
      ascent: baseline - range.getClientRects()[0].top,
      strut: baseline - box.getBoundingClientRect().top,
      cap: context.measureText('H').actualBoundingBoxAscent,
    };
    box.remove();
    metricsOf.set(key, value);
    return value;
  };
  /** The first word a person sees in `element`: not a glyph, not what only assistive technology reads (hidden, or out of the flow), not an empty box. */
  const firstText = (element) => {
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
      const text = node.textContent ?? '';
      if (text.trim() === '') continue;
      const parent = node.parentElement;
      if (parent === null || parent.closest('svg, [aria-hidden="true"], [hidden]') !== null)
        continue;
      let hidden = false;
      for (let up = parent; up !== null && up !== element.parentElement; up = up.parentElement) {
        const style = getComputedStyle(up);
        if (
          style.position === 'absolute' ||
          style.visibility === 'hidden' ||
          style.display === 'none'
        )
          hidden = true;
      }
      if (hidden) continue;
      const start = text.search(/\S/);
      const range = document.createRange();
      range.setStart(node, start);
      range.setEnd(node, start + 1);
      const rect = range.getClientRects()[0];
      if (rect === undefined || rect.width === 0) continue;
      return { node, rect, text: text.trim().slice(0, 24) };
    }
    return null;
  };
  /** Where the words of `element` stand: their baseline, the centre of their capitals, in viewport px, and their size. */
  const words = (element) => {
    const found = firstText(element);
    if (found !== null) {
      const m = metrics(found.node.parentElement);
      const y = found.rect.top + m.ascent;
      return {
        y: round(y),
        caps: round(y - m.cap / 2),
        size: parseFloat(getComputedStyle(found.node.parentElement).fontSize),
        text: found.text,
        from: 'range',
      };
    }
    // Words drawn from an attribute: the first line of their box.
    const holder = element.matches('[data-ov-text]')
      ? element
      : element.querySelector('[data-ov-text]');
    if (holder === null) return null;
    const style = getComputedStyle(holder);
    const m = metrics(holder);
    const y =
      holder.getBoundingClientRect().top +
      parseFloat(style.borderTopWidth) +
      parseFloat(style.paddingTop) +
      m.strut;
    return {
      y: round(y),
      caps: round(y - m.cap / 2),
      size: parseFloat(style.fontSize),
      text: holder.getAttribute('data-ov-text') ?? '',
      from: 'box',
    };
  };
  const centre = (element) => {
    const rect = element.getBoundingClientRect();
    return round(rect.top + rect.height / 2);
  };
  const out = [];
  // The fixture's lines: the line's own words, one part, and the line's height, which is the line's own or the part's height as it is drawn (`data-bl-height`), whichever is the more. A part whose words are larger than the
  // line's makes the line taller by the difference of their descents, as any larger words do: its line's height is read and not held.
  for (const element of document.querySelectorAll(line)) {
    const id = `line ${element.getAttribute('data-bl-line')}`;
    const ref = words(element.querySelector('[data-bl-ref]'));
    const part = element.querySelector('[data-bl-part]');
    const said = words(part);
    const glyph = part.matches('svg') ? part : part.querySelector('svg');
    const own = parseFloat(getComputedStyle(element).lineHeight);
    out.push({
      id,
      words: [ref, said].filter((entry) => entry !== null),
      glyphs: glyph === null ? [] : [{ centre: centre(glyph), caps: (said ?? ref).caps }],
      badgeOffset:
        glyph !== null && part.matches('[data-ov-part="badge"]')
          ? centre(glyph) - centre(part)
          : undefined,
      height: {
        got: round(element.getBoundingClientRect().height),
        want: Math.max(own, Number(element.getAttribute('data-bl-height') ?? own)),
        larger: said !== null && said.size > ref.size,
        flowGlyph: element.hasAttribute('data-bl-flow-glyph'),
      },
    });
  }
  for (const row of rows) {
    const roots = [...document.querySelectorAll(row.root)];
    if (roots.length === 0) {
      out.push({ id: row.id, missing: row.root });
      continue;
    }
    roots.forEach((root, index) => {
      const id = roots.length === 1 ? row.id : `${row.id} ${index + 1}`;
      const said = row.words
        .map((selector) => root.querySelector(selector))
        .filter((element) => element !== null)
        .map(words)
        .filter((entry) => entry !== null);
      const glyphs = (row.glyphs ?? []).flatMap(([selector, on]) => {
        const glyph = root.querySelector(selector);
        const target = on === undefined ? said[0] : words(root.querySelector(on));
        return glyph === null || target === undefined || target === null
          ? []
          : [{ centre: centre(glyph), caps: target.caps }];
      });
      out.push({
        id,
        words: said,
        glyphs,
        height:
          row.height === undefined
            ? undefined
            : { got: round(root.getBoundingClientRect().height), want: row.height },
      });
    });
  }
  return out;
}

// ---------------------------------------------------------------------------------------------------------------------------
// The negative controls (rule 28): each plants ONE fault with a stylesheet laid over the page's, and the probe must see it in the assertion it is named for and in no other.

const CONTROLS = {
  // A state whose words stand 2 px under the line's, as they did when its box took its baseline from its glyph (the bug this probe was written for), moved with an offset that changes no box: the line and the glyph keep
  // their place and their height (the fault itself also grew the line, which is the `height` assertion's, so that fault alone would be seen by two assertions and could not show that either is needed).
  'part-baseline': {
    css: '[data-ov-role] { position: relative !important; inset-block-start: 2px !important; }',
    expected: /^baseline /,
    where: 'fixture',
  },
  // The title and the fragment of a section's lane centred again, not aligned: the smaller words stand higher.
  'lane-centred': {
    css: '[data-ov-part="lane"] > div:first-child { align-items: center !important; }',
    expected: /^baseline (section-heading|dev-heading)/,
    where: 'fixture',
  },
  // A state's glyph at the top of its box: it leaves the capitals it is centred on.
  'glyph-off': {
    css: '[data-ov-role] > svg { align-self: flex-start !important; margin-block-start: -2px !important; }',
    expected: /^glyph /,
    where: 'fixture',
  },
  // A line two pixels taller than its words ask for, with nothing in it moved: a part that takes more room than the line it stands in.
  'line-grows': {
    css: '[data-bl-line] { padding-block-end: 2px !important; }',
    expected: /^height line /,
    where: 'fixture',
  },
};

if (process.env.CONTROLS === '1') {
  for (const [name, control] of Object.entries(CONTROLS))
    console.log(`${name.padEnd(16)} ${control.expected.source}`);
  process.exit(0);
}

const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
if (CONTROL !== '' && CONTROLS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(CONTROLS).join(', ')}`);
const OFF =
  process.env.ASSERTION_OFF === undefined || process.env.ASSERTION_OFF === ''
    ? undefined
    : new RegExp(process.env.ASSERTION_OFF);
if (OFF !== undefined && (CONTROL === '' || OFF.source !== CONTROLS[CONTROL].expected.source))
  throw new Error(
    `ASSERTION_OFF must be the pattern of the active negative control's own assertion (NEGATIVE_CONTROL=${CONTROL || '<none>'})`,
  );

const list = (name, fallback) => {
  const named = (process.env[name] ?? '')
    .split(',')
    .map((word) => word.trim())
    .filter((word) => word !== '');
  return named.length > 0 ? named : fallback;
};
const engineNames = list('ENGINES', CONTROL === '' ? Object.keys(ENGINES) : ['chromium']);
const viewportNames = list(
  'VIEWPORTS',
  CONTROL === '' ? Object.keys(NATIVE_VIEWPORTS) : ['1440x900'],
);
for (const name of engineNames)
  if (ENGINES[name] === undefined) throw new Error(`unknown engine ${name}`);
for (const name of viewportNames)
  if (NATIVE_VIEWPORTS[name] === undefined) throw new Error(`unknown viewport ${name}`);

// ---------------------------------------------------------------------------------------------------------------------------
// Building and serving the fixtures.

const BUILD = `
import path from 'node:path';
import { build, loadConfigFromFile, mergeConfig } from 'vite';
const [repo, outDir, ...inputs] = process.argv.slice(1);
const loaded = await loadConfigFromFile({ command: 'build', mode: 'production' }, path.join(repo, 'vite.config.ts'));
if (loaded === null) throw new Error('vite.config.ts not found');
await build(mergeConfig(loaded.config, { configFile: false, logLevel: 'warn', mode: 'production', build: { outDir, emptyOutDir: true, rollupOptions: { input: inputs } } }));
`;
const INPUTS = [
  path.join(here, 'baseline-fixture.html'),
  path.join(here, '../plugins-page/probes/fixture.html'),
];
const dist = sharedBuild({
  kind: 'baseline-fixtures',
  mode: 'production',
  build: (out, env) =>
    execFileSync(process.execPath, ['--input-type=module', '-e', BUILD, repo, out, ...INPUTS], {
      cwd: repo,
      env: { ...env, NODE_ENV: 'production' },
      stdio: 'pipe',
    }),
});
const { server, origin } = await serveFixtures(dist);
const PAGES = {
  fixture: {
    url: `${origin}/shell/probes/baseline-fixture.html`,
    ready: '[data-dp-card="ready"] [data-ov-part="row"]',
  },
  plugins: {
    url: `${origin}/shell/plugins-page/probes/fixture.html#/host/plugins`,
    ready: '[data-pl-part="head-meta"]',
  },
};

// ---------------------------------------------------------------------------------------------------------------------------

const failures = [];
const report = { tolerance: TOLERANCE, runs: {} };
const fmt = (n) => (n === undefined ? '' : (n >= 0 ? ' ' : '') + n.toFixed(3));

try {
  for (const engineName of engineNames) {
    const browser = await launch(engineName);
    try {
      for (const viewportName of viewportNames) {
        const where = `${engineName} ${viewportName}`;
        const readings = [];
        for (const [pageName, spec] of Object.entries(PAGES)) {
          const context = await browser.newContext({ viewport: NATIVE_VIEWPORTS[viewportName] });
          const page = await context.newPage();
          const errors = [];
          page.on('pageerror', (error) => errors.push(error.message.slice(0, 200)));
          await page.goto(spec.url, { waitUntil: 'load' });
          await page.waitForSelector(spec.ready);
          await page.evaluate(() => document.fonts.ready.then(() => undefined));
          if (CONTROL !== '' && CONTROLS[CONTROL].where === pageName)
            await page.addStyleTag({ content: CONTROLS[CONTROL].css });
          await settle(page);
          readings.push(
            ...(await page.evaluate(read, {
              rows: ROWS.filter((row) => row.page === pageName),
              line: pageName === 'fixture' ? '[data-bl-line]' : ':not(*)',
            })),
          );
          for (const error of errors) failures.push(`page ${where}: ${error}`);
          await context.close();
        }
        report.runs[where] = readings;
        console.log(
          `\n${where}\n${'row'.padEnd(34)} ${'baseline Δ'.padStart(10)} ${'glyph Δ'.padStart(9)} ${'height'.padStart(8)} ${'want'.padStart(7)}  words`,
        );
        for (const reading of readings) {
          if (reading.missing !== undefined) {
            failures.push(`missing ${reading.id} ${where}: nothing matches ${reading.missing}`);
            continue;
          }
          const [first, ...rest] = reading.words;
          const baseline = rest.reduce(
            (worst, entry) =>
              Math.abs(entry.y - first.y) > Math.abs(worst) ? entry.y - first.y : worst,
            0,
          );
          const glyph = reading.glyphs.reduce(
            (worst, entry) =>
              Math.abs(entry.centre - entry.caps) > Math.abs(worst)
                ? entry.centre - entry.caps
                : worst,
            0,
          );
          console.log(
            `${reading.id.padEnd(34)} ${fmt(rest.length === 0 ? undefined : baseline).padStart(10)} ${fmt(reading.glyphs.length === 0 ? undefined : glyph).padStart(9)} ${fmt(reading.height?.got).padStart(8)} ${fmt(reading.height?.want).padStart(7)}  ${reading.words.map((entry) => entry.text).join(' | ')}`,
          );
          if (reading.words.length === 0 && reading.glyphs.length === 0)
            failures.push(`missing ${reading.id} ${where}: no words and no glyph`);
          for (const entry of rest) {
            if (Math.abs(entry.y - first.y) > TOLERANCE.baseline)
              failures.push(
                `baseline ${reading.id} ${where}: "${entry.text}" stands ${(entry.y - first.y).toFixed(3)} px from the baseline of "${first.text}"`,
              );
          }
          for (const entry of reading.glyphs) {
            if (Math.abs(entry.centre - entry.caps) > TOLERANCE.glyph)
              failures.push(
                `glyph ${reading.id} ${where}: the glyph's centre is ${(entry.centre - entry.caps).toFixed(3)} px from the centre of the capitals it sits beside`,
              );
          }
          if (
            reading.badgeOffset !== undefined &&
            Math.abs(reading.badgeOffset) > TOLERANCE.height
          ) {
            failures.push(
              `badge ${reading.id} ${where}: glyph is ${reading.badgeOffset.toFixed(3)} px from the badge centre`,
            );
          }
          const { height } = reading;
          const tolerance = height?.flowGlyph === true ? TOLERANCE.glyphLine : TOLERANCE.height;
          if (
            height !== undefined &&
            height.larger !== true &&
            (height.got - height.want > tolerance || height.want - height.got > TOLERANCE.height)
          )
            failures.push(`height ${reading.id} ${where}: ${height.got} px, not ${height.want}`);
        }
      }
    } finally {
      await browser.close();
    }
  }
} finally {
  server.close();
}

if (process.env.REPORT)
  writeFileSync(process.env.REPORT, JSON.stringify({ ...report, failures }, null, 1));

if (CONTROL !== '') {
  const { expected } = CONTROLS[CONTROL];
  const kept = OFF === undefined ? failures : failures.filter((failure) => !OFF.test(failure));
  const mine = kept.filter((failure) => expected.test(failure));
  const others = kept.filter((failure) => !expected.test(failure));
  console.log(
    `\ncontrol ${CONTROL}: its assertion, to remove with ASSERTION_OFF: ${expected.source}`,
  );
  for (const failure of others) console.log(`  other: ${failure}`);
  if (mine.length > 0 && others.length === 0) {
    console.log(`control ${CONTROL}: detected (${mine.length}), and nothing else failed`);
    process.exit(0);
  }
  console.log(
    mine.length === 0
      ? `control ${CONTROL}: NOT DETECTED`
      : `control ${CONTROL}: detected, but ${others.length} other failure(s)`,
  );
  process.exit(1);
}

if (failures.length > 0) {
  console.log(`\nFAILURES (${failures.length}):`);
  for (const failure of failures) console.log(`  ${failure}`);
  process.exit(1);
}
console.log('\nbaseline probe: no failures');
