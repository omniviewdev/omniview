// The kit's Chip, Status, MissingValue, KindTile, QuickFilters, RovingGroup (through QuickFilters) and MiddleEllipsis in a real engine. It reuses probe-lib.mjs.
//
//   pnpm --filter @omniviewdev/kit run build            # the page imports the BUILT kit
//   node packages/kit/probes/kit-probe-bc.mjs           # builds ui-next (OMNIVIEW_UI=next) into a temp dir, serves it, probes it
//
//   DIST=<dir>      probe an existing build instead of building one
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1030x720   ONLY=<regexp>: a debug filter on the example names
//   AXE=<path>      axe-core's axe.min.js (default: the one `axe-core` resolves to from here, the kit's dev dependency)
//   SHOTS=<dir>     a screenshot of each of the parts' sections per engine and viewport (default theme)
//   REPORT=<file>   the full report as JSON
//
// Sections, each in WebKit and Chromium: (counts) the DOM element count of each example root; (writes) no write to <html> or <body> while the pointer and the keyboard use every example; (a11y) the accessibility tree name and axe-core over
// the parts. At 1440 x 900 only: (roving) the keyboard traces of mock-atoms-bc.json replayed on QuickFilters/Default, and axe in the nine themes.
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { ENGINES, VIEWPORTS, deviations, measure, normalizeFont, setContext, settle, sleep, summarize } from './probe-lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');
const reference = JSON.parse(readFileSync(path.join(here, 'mock-atoms-bc.json'), 'utf8'));
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(VIEWPORTS).join(',')).split(',');
const only = process.env.ONLY ? new RegExp(process.env.ONLY) : null;
const SHOTS = process.env.SHOTS;
if (SHOTS) mkdirSync(SHOTS, { recursive: true });
const REPORT = process.env.REPORT ?? '/tmp/ov-1a4bc/kit-probe-bc-report.json';
const AXE = process.env.AXE ?? createRequire(import.meta.url).resolve('axe-core/axe.min.js');
const MAIN = '1440x900';
const PARTS = ['Chip', 'Status', 'MissingValue', 'KindTile', 'QuickFilters', 'MiddleEllipsis'];
const wanted = (id) => !only || only.test(id);

// ---------------------------------------------------------------------------------------------------------------------------
// What differs on purpose, each with its reason: { section, id: RegExp on the check id, reason }, and, where the difference is the machine's and not the part's, `platform` (process.platform), `engine` and `msg` (RegExp on the failure's
// words) to say on which machine and exactly what. A deviation not listed fails the probe.


// ---------------------------------------------------------------------------------------------------------------------------
async function build() {
  if (process.env.DIST) return process.env.DIST;
  const out = mkdtempSync(path.join(os.tmpdir(), 'kit-probe-bc-'));
  execFileSync('pnpm', ['exec', 'vite', 'build'], { cwd: repo, env: { ...process.env, OMNIVIEW_UI: 'next', OMNIVIEW_BUILD_OUTPUT_DIRECTORY: out }, stdio: 'pipe' });
  return out;
}

function serve(dist) {
  const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.svg': 'image/svg+xml' };
  const server = http.createServer((request, response) => {
    const url = new URL(request.url ?? '/', 'http://x');
    const file = path.join(dist, url.pathname === '/' ? 'index.html' : url.pathname);
    try {
      if (!file.startsWith(dist)) throw new Error('outside');
      response.setHeader('content-type', types[path.extname(file)] ?? 'application/octet-stream');
      response.end(readFileSync(file));
    } catch {
      response.statusCode = 404;
      response.end('not found');
    }
  });
  // `url` is the page under probe: the kit's parts page, which is `?screen=parts` now that the window's default screen is the plugins'.
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve({ server, url: `http://127.0.0.1:${server.address().port}/?screen=parts` })));
}

// ---------------------------------------------------------------------------------------------------------------------------
const failures = []; // { section, where, id, msg }
const checks = {}; // checks[where][section] = n
const report = { parity: {}, strip: {}, ellipsis: {}, flex: {}, roving: {}, themes: {}, counts: {}, writes: {}, a11y: {}, axe: {}, notes: [] };
const errorsSeen = {};
const tick = (where, section, n = 1) => { ((checks[where] ??= {})[section] ??= 0); checks[where][section] += n; };
function fail(section, where, id, msg) {
  failures.push({ section, where, id, msg });
}

/** A reference value is one, or { webkit, chromium }, each one or { <viewport>: value }. */
function pick(value, engine, viewport) {
  if (value && typeof value === 'object' && !Array.isArray(value) && !('w' in value) && ('webkit' in value || 'chromium' in value)) {
    const byEngine = value[engine];
    if (byEngine && typeof byEngine === 'object' && !Array.isArray(byEngine) && !('w' in byEngine) && viewport in byEngine) return byEngine[viewport];
    return byEngine;
  }
  return value;
}

const near = (a, b, tolerance = 1) => typeof a === 'number' && typeof b === 'number' && Math.abs(a - b) <= tolerance;

async function open(browser, url, viewport) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message.slice(0, 200)));
  page.on('response', (response) => {
    if (response.status() >= 400 && !response.url().endsWith('/favicon.ico') && !response.url().includes('/wails/') && !response.url().endsWith('/missing/plugin-icon.svg')) errors.push(`${response.status()} ${response.url()}`);
  });
  page.on('console', (message) => {
    if (message.type() === 'error' && !message.text().startsWith('Failed to load resource')) errors.push(message.text().slice(0, 200));
  });
  await page.goto(url, { waitUntil: 'load' });
  await page.waitForSelector('[data-example="Chip/Static"]');
  await normalizeFont(page, { rootVar: '--ov-font-ui' });
  return { page, context, errors };
}

/** A locator whose measure() records also carry `glyph`, the sorted unique fill|stroke of the svg shapes in the state in effect. */
function withGlyph(locator) {
  return {
    waitFor: (o) => locator.waitFor(o),
    elementHandle: async () => {
      const handle = await locator.elementHandle();
      return new Proxy(handle, {
        get(target, prop) {
          if (prop === 'evaluate') {
            return async (fn, arg) => {
              const r = await target.evaluate(fn, arg);
              if (Array.isArray(arg) && r && r.rect) r.glyph = await target.evaluate((el) => [...new Set([...el.querySelectorAll('svg path, svg circle')].map((n) => { const c = getComputedStyle(n); return `${c.fill}|${c.stroke}`; }))].sort());
              return r;
            };
          }
          const v = target[prop];
          return typeof v === 'function' ? v.bind(target) : v;
        },
      });
    },
  };
}

/** The colours a glyph is painted in, from its `fill|stroke` records. Which property carries a colour is the artwork's (the mock's status marks are filled shapes, the kit's are lines), so the colours are compared. */
const glyphColours = (records) => [...new Set((records ?? []).flatMap((record) => record.split('|')).filter((value) => value !== 'none'))].sort();

// ---- roving -------------------------------------------------------------------------------------------------------------------
const SCENARIOS = {
  arrows: ['Tab', 'ArrowRight', 'ArrowRight', 'End', 'ArrowRight', 'Home', 'ArrowLeft', 'ArrowRight', 'ArrowDown', 'ArrowUp', 'Tab', 'Shift+Tab', 'Shift+Tab'],
  modifiers: ['Tab', 'Shift+ArrowRight', 'Alt+ArrowRight', 'Meta+ArrowRight', 'Control+ArrowRight', 'Control+End', 'Control+Home'],
  'pressed-stop': ['Tab', 'ArrowRight', 'ArrowRight', 'ArrowRight', 'Enter', 'Tab', 'Shift+Tab'],
};

async function roving(browser, url, engineName, where) {
  for (const [scenario, keys] of Object.entries(SCENARIOS)) {
    if (!wanted(scenario)) continue;
    const { page, context, errors } = await open(browser, url, VIEWPORTS[MAIN]);
    await page.evaluate(() => {
      const stage = document.querySelector('[data-example="QuickFilters/Default"] > div');
      const group = stage.firstElementChild;
      const make = (id) => {
        const b = document.createElement('button');
        b.id = id;
        b.type = 'button';
        b.textContent = id;
        return b;
      };
      stage.insertBefore(make('probe-prev'), group);
      stage.appendChild(make('probe-next'));
      window.__kd = [];
      window.addEventListener('keydown', (e) => window.__kd.push({ key: e.key, prevented: e.defaultPrevented }));
      document.getElementById('probe-prev').focus();
    });
    const steps = [];
    for (const key of keys) {
      const press = engineName === 'webkit' ? ({ Tab: 'Alt+Tab', 'Shift+Tab': 'Alt+Shift+Tab' })[key] ?? key : key;
      await page.evaluate(() => { window.__kd = []; });
      await page.keyboard.press(press);
      await sleep(key === 'Enter' ? 400 : 80);
      const step = await page.evaluate(() => {
        const group = document.querySelector('[data-example="QuickFilters/Default"] > div > [role=group]');
        const btns = [...group.querySelectorAll('button')];
        const a = document.activeElement;
        let at;
        if (btns.includes(a)) at = btns.indexOf(a);
        else if (a?.id === 'probe-prev') at = 'prev';
        else if (a?.id === 'probe-next') at = 'next';
        else at = `other:${a ? a.tagName.toLowerCase() : 'none'}`;
        const main = window.__kd.filter((k) => !['Shift', 'Alt', 'Control', 'Meta'].includes(k.key)).at(-1);
        return { at, tabindex: btns.map((b) => b.getAttribute('tabindex')), pressed: btns.map((b) => b.getAttribute('aria-pressed')), prevented: main ? main.prevented : null };
      });
      steps.push({ key, ...step });
    }

    if (errors.length) report.notes.push(`${where} roving ${scenario}: page errors ${errors.join(' | ')}`);
    await context.close();
    const want = pick(reference.roving[scenario], engineName, MAIN);
    steps.forEach((step, i) => {
      for (const k of ['at', 'tabindex', 'pressed', 'prevented']) {
        // The mock kept Alt, Meta and Shift with an arrow; the kit leaves them to the browser, whose Back and Forward are among them.
        const held = k === 'prevented' && /^(Alt|Meta|Shift)\+/.test(step.key) ? false : want[i][k];
        if (JSON.stringify(step[k]) !== JSON.stringify(held)) fail('roving', where, `${scenario} step ${i + 1} (${step.key}) ${k}`, `${k}: wanted ${JSON.stringify(held)} kit ${JSON.stringify(step[k])}`);
      }

      tick(where, 'roving', 4);
    });
    report.roving[`${where} ${scenario}`] = steps;
  }
}

// ---- counts, root writes, a11y, axe ---------------------------------------------------------------------------------------------
const EXPECT_COUNT = {
  'Chip/Static': 2, 'Chip/WithCount': 3, 'Chip/Toggle': 3, 'Chip/Removable': 5,
  'Status/Running': 3, 'Status/Failed': 4, 'MissingValue/NotApplicable': 1, 'KindTile/Blue': 3,
  'MiddleEllipsis/Short': 1, 'MiddleEllipsis/GeneratedName': 4, 'QuickFilters/Default': 16,
};
const partSelector = (part) => `[data-example^="${part}/"]`;

async function counts(page, where) {
  const got = await page.evaluate((parts) => {
    const out = {};
    for (const part of parts) {
      for (const figure of document.querySelectorAll(`[data-example^="${part}/"]`)) {
        const root = figure.querySelector(':scope > div')?.firstElementChild;
        out[figure.getAttribute('data-example')] = root ? 1 + root.querySelectorAll('*').length : 0; // 0: text only
      }
    }

    return out;
  }, PARTS);
  for (const [example, count] of Object.entries(EXPECT_COUNT)) {
    if (!wanted(example)) continue;
    tick(where, 'counts');
    if (got[example] !== count) fail('counts', where, example, `elements of ${example}: expected ${count}, found ${got[example]}`);
  }

  report.counts[where] = got;
}

async function writes(page, where) {
  await page.evaluate(() => {
    window.__rootWrites = [];
    const observer = new MutationObserver((records) => window.__rootWrites.push(...records.map((r) => `${r.target.nodeName}:${r.attributeName}`)));
    observer.observe(document.documentElement, { attributes: true });
    observer.observe(document.body, { attributes: true });
    window.__rootBefore = [document.documentElement.getAttribute('style'), document.body.getAttribute('style'), document.documentElement.outerHTML.slice(0, document.documentElement.outerHTML.indexOf('>'))];
  });
  const selector = PARTS.map(partSelector).join(', ');
  const boxes = await page.locator(selector).evaluateAll((figures) => figures.map((f) => { const r = (f.querySelector(':scope > div')?.firstElementChild ?? f).getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; }));
  let visited = 0;
  for (const figure of await page.locator(selector).all()) {
    if (!wanted(await figure.getAttribute('data-example'))) continue;
    await figure.scrollIntoViewIfNeeded();
    const root = figure.locator(':scope > div').locator(':scope > *').first();
    // A text-only example (Status/BooleanWord) has no element to hover: its stage is the target.
    const box = (await root.count()) ? await root.boundingBox() : await figure.locator(':scope > div').boundingBox();
    if (box) await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    for (const button of await figure.locator('button').all()) {
      await button.hover();
      await button.focus();
      await page.keyboard.press('ArrowRight');
      await page.keyboard.press('ArrowLeft');
      await page.keyboard.press('Home');
      await page.keyboard.press('End');
      await page.keyboard.press('Space');
      await page.keyboard.press('Enter');
      await button.click();
    }

    visited += 1;
  }

  void boxes;
  await page.mouse.move(1, 1);
  const after = await page.evaluate(() => ({ writes: window.__rootWrites, now: [document.documentElement.getAttribute('style'), document.body.getAttribute('style'), document.documentElement.outerHTML.slice(0, document.documentElement.outerHTML.indexOf('>'))], before: window.__rootBefore }));
  tick(where, 'writes');
  if (after.writes.length) fail('writes', where, 'root writes', `writes to the document root during pointer and keyboard use: ${after.writes.join(', ')}`);
  if (JSON.stringify(after.now) !== JSON.stringify(after.before)) fail('writes', where, 'root attributes', `the attributes of <html> or <body> changed: ${JSON.stringify(after.before)} -> ${JSON.stringify(after.now)}`);
  report.writes[where] = { examples: visited, writes: after.writes };
}

async function a11y(page, where) {
  const examples = await page.locator(PARTS.map(partSelector).join(', ')).evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-example')));
  const snapshots = {};
  for (const example of examples) {
    if (!wanted(example)) continue;
    snapshots[example] = (await page.locator(`[data-example="${example}"] > div`).ariaSnapshot()).replace(/\n\s*/g, ' ').trim();
    tick(where, 'a11y');
  }

  report.a11y[where] = snapshots;
}

async function axe(page, where, label) {
  await page.addScriptTag({ path: AXE });
  const result = await page.evaluate(async (parts) => {
    const r = await axe.run({ include: parts.map((p) => [`[data-example^="${p}/"]`]) }, { resultTypes: ['violations'] });
    return r.violations.flatMap((v) => v.nodes.map((n) => ({ id: v.id, impact: v.impact, target: n.target.join(' '), example: document.querySelector(n.target[0])?.closest('[data-example]')?.getAttribute('data-example') ?? null, data: n.any[0]?.data ?? n.any[0]?.message ?? null })));
  }, PARTS);
  tick(where, 'axe');
  report.axe[`${where} ${label}`] = result;
  for (const v of result) fail('axe', where, `${label} ${v.id} ${v.example}`, `axe ${v.id} (${v.impact}) on ${v.target} [${label}] ${JSON.stringify(v.data)}`);
}

// ---------------------------------------------------------------------------------------------------------------------------
const t0 = Date.now();
const dist = await build();
const { server, url } = await serve(dist);
const timings = {};
try {
  for (const engineName of engineNames) {
    const browser = await ENGINES[engineName].launch();
    for (const vpName of viewportNames) {
      const t = Date.now();
      const where = `${engineName} ${vpName}`;
      const { page, context, errors } = await open(browser, url, VIEWPORTS[vpName]);
      await counts(page, where);
      await a11y(page, where);
      await axe(page, where, 'void');
      // (writes: after the sections that read the examples at rest)
      if (SHOTS) {
        await page.evaluate(() => window.scrollTo(0, 0));
        for (const part of PARTS) {
          await page.locator('h3', { hasText: new RegExp(`^${part}$`) }).locator('..').screenshot({ path: path.join(SHOTS, `${engineName}-${vpName}-${part}.png`) });
        }
      }

      if (vpName === MAIN) {
        for (const themeId of Object.keys(reference.paints)) {
          await page.evaluate((id) => document.documentElement.setAttribute('data-ov-theme', id), themeId);
          await settle(page);
          await axe(page, where, themeId);
        }
        await page.evaluate(() => document.documentElement.setAttribute('data-ov-theme', 'void'));
        await settle(page);
      }

      // Last: it presses every button of every example, which changes the state of the toggles.
      await writes(page, where);

      if (errors.length) errorsSeen[where] = errors;
      await context.close();
      if (vpName === MAIN) await roving(browser, url, engineName, where);
      timings[where] = ((Date.now() - t) / 1000).toFixed(1);
      console.log(`${where} done in ${timings[where]}s`);
    }

    await browser.close();
  }
} finally {
  server.close();
}

// ---- report -------------------------------------------------------------------------------------------------------------------
mkdirSync(path.dirname(REPORT), { recursive: true });
writeFileSync(REPORT, JSON.stringify({ checks, failures, ...report, errorsSeen }, null, 1));

const out = [];
out.push(`total ${((Date.now() - t0) / 1000).toFixed(0)}s; build ${dist}; report ${REPORT}`);
for (const [where, sections] of Object.entries(checks)) {
  if (where.split(' ').length === 2) out.push(`${where}: ${Object.entries(sections).map(([s, n]) => `${s} ${n}`).join(', ')}`);
}

// One line per distinct deviation, with every place it happened.
const grouped = new Map();
for (const f of failures) {
  const key = `${f.section} | ${f.id} | ${f.msg}`;
  (grouped.get(key) ?? grouped.set(key, []).get(key)).push(f.where);
}

out.push(`deviations: ${grouped.size === 0 ? 'none' : `${grouped.size} distinct (${failures.length} occurrences)`}`);
for (const [key, wheres] of grouped) out.push(`  ${key}   [${wheres.length === engineNames.length * viewportNames.length ? 'all' : wheres.join('; ')}]`);
out.push(`notes: ${report.notes.length ? `\n  ${[...new Set(report.notes)].join('\n  ')}` : 'none'}`);
const errs = Object.entries(errorsSeen).map(([k, v]) => `${k}: ${v.length} (${v[0]})`);
out.push(`page errors: ${errs.length ? errs.join('; ') : 'none'}`);
console.log(out.join('\n'));
if (!existsSync(AXE)) console.log(`AXE not found at ${AXE}`);
if (failures.length || errs.length) process.exitCode = 1;
