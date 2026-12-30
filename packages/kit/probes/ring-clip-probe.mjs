// The focus rings of the real pages, as a keyboard user sees them: every focusable element of a page is focused with the keyboard's modality, so that
// `:focus-visible` applies, and its ring is measured from the computed `outline-width` and `outline-offset`. In WebKit and Chromium at 1440 x 900 and 1280 x 800.
//
//   pnpm --filter @omniviewdev/kit run build             # the pages import the BUILT kit
//   node packages/kit/probes/ring-clip-probe.mjs         # builds ui-next and the shell fixtures, serves them, probes them
//   BASE_URL=http://127.0.0.1:9245 node packages/kit/probes/ring-clip-probe.mjs   # probes an instance that is already running: nothing is built
//
//   BASE_URL=<origin>  probe a running dev instance instead of building; its pages are PAGES or, by default, the window's own first page, Plugins, Credentials, the Settings pages and the parts page
//   PAGES=name=/path,name=/path   the pages to probe, each a path under the origin (default: see PAGES_BUILT and PAGES_LIVE below)
//   PART=<Part>        the parts page shows that part only (a run of seconds while tuning); without it the parts page is walked one part at a time (focus() costs WebKit 70 ms in the whole page, 2 ms in one part)
//   ONLY=parts,list,home,settings   of the built run's pages (or PAGES), those named; `settings` names every `settings-*` page. Only what they need is built.
//   RING_SHARD=<i>/<n>      the parts page walks the i-th of n equal shares of its parts (the units of the nightly run: ring-clip-parts-{a,b,c}-probe.mjs)
//   DIST=<dir>, FIXTURE_DIST=<dir>, BUILD_CACHE=<dir>   reuse builds (as kit-probe and the shell probes do)
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   REPORT=<file> writes the JSON report
//   NEGATIVE_CONTROL=<name>   plants one fault on the parts page (Chromium and WebKit at 1440 x 900), runs clean and planted, and prints `detected: ...` and exits 0 when the fault is seen by the
//                             assertion it is named for and by no other and the clean run is silent (1: NOT DETECTED; 2: it trips another assertion; 3: the clean run is not silent). A control walks only
//                             the elements it planted, so the clean run is silent by construction and the result is about the assertion alone.
//   ASSERTION_OFF=<regexp>    drops every failure whose text matches; ASSERTION_OFF=says drops the control's own assertion: with it the same fault must pass undetected (exit 1).
//
// The assertions (each failure's text starts with its name):
//   ring-clip           the ring box lies inside the padding box of every ancestor that clips on that axis (overflow other than visible, or contain: paint|strict|content), within 0.5 px
//   ring-covered        no positioned element that is not the control, its ancestor or its descendant is the topmost element at the midpoint of any of the ring's four edges
//   scroll-region-ring  an element with data-ov-scroll-region draws no outline for the keyboard's focus: its outline with the focus is the one it has without (a frame it always draws is no ring)
//   ring-size           no ring is larger than 60% of the viewport in both dimensions (a ring around a whole region). Exempt: a control marked data-ov-full-ring, a surface the keyboard operates as a
//                       whole (the graph canvas), whose ring is its only sign of the focus.
// Reported, not failed: `noVisibleFocus` (focusable, focused with the keyboard, and draws no outline, without data-ov-scroll-region), `notFocusVisible` (focus() did not match :focus-visible),
// `unreachable` (after scrolling it to the centre, the ring is wholly outside a clipping ancestor), and the runs where a modal dialog was walked instead of the page.
// Every element is scrolled to the centre of its scrollers first: only a ring no scroll can show whole is cut. A cover is decided by the pixel, not by the DOM: where another element is topmost at an
// edge's midpoint, a screenshot of that pixel with the ring painted magenta and then lime must differ, else the ring is painted under it (a neighbour the outline paints over is not a cover). At most 3
// instances of one (element path, cover, side) are compared in a page run.
// A run that the dev server reloads is walked again (3 tries). The rows of the report are one for each (part, example, element path, clipping ancestor or cover, side), with the pages, engines and
// viewports it was seen in.
// Exit code 1 when any assertion fails.
import { execSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import { inflateSync } from 'node:zlib';
import { ENGINES, launch } from './probe-lib.mjs';
import { buildUiNext, serve } from './serve.mjs';
import { buildFixtures, serveFixtures } from '../../../ui-next/shell/probes/harness.mjs';
import { buildFixture as buildSettingsFixture } from '../../../ui-next/shell/probes/settings-lib.mjs';

const SIZES = {
  '1440x900': { width: 1440, height: 900 },
  '1280x800': { width: 1280, height: 800 },
};
const engines = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewports = (process.env.VIEWPORTS ?? Object.keys(SIZES).join(',')).split(',');
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
let OFF =
  process.env.ASSERTION_OFF && process.env.ASSERTION_OFF !== 'says'
    ? new RegExp(process.env.ASSERTION_OFF)
    : null;
const BASE_URL = process.env.BASE_URL?.replace(/\/$/, '');

// The Settings window: in a browser `/?screen=settings-window` stays hidden until the host shows the native window, so it is walked in the settings probe's fixture (a host in memory), told to
// show one of its pages. A page is `ready` when the given selector is in the document.
const SETTINGS_READY = '[data-settings-part="window"][data-visible="true"] [data-settings-row]';
const settingsPages = (origin) =>
  ['appearance', 'general', 'editor', 'terminal', 'telemetry', 'developer'].map((category) => ({
    name: `settings-${category}`,
    origin,
    path: `/shell/probes/settings-fixture.html?case=window&request=${encodeURIComponent(JSON.stringify({ requestId: 1, target: `/settings?category=${category}`, visible: true }))}`,
    ready: SETTINGS_READY,
  }));
// The pages of a built run: the kit's parts page from the ui-next build, a list page and the empty window (Home) from the shell's host fixture, the Settings window from its fixture. The detail page
// has a fixture of its own (ui-next/page/probes) that this probe does not build: name it with PAGES on an instance that serves it.
const PAGES_BUILT = [
  { name: 'parts', origin: 'app', path: '/?screen=parts' },
  {
    name: 'list',
    origin: 'fixtures',
    path: '/shell/probes/host-fixture.html?session=one',
    ready: '[data-shell-part="page"] tbody tr[data-ov-index]',
  },
  {
    name: 'home',
    origin: 'fixtures',
    path: '/shell/probes/host-fixture.html?session=none',
    ready: '[data-shell-part="home"]',
  },
  ...settingsPages('settings'),
];
// The pages of a live instance: what it opens first (a plugin's list page, or Home), the host's Plugins and Credentials pages, the Settings window's pages and the parts page.
const PAGES_LIVE = [
  { name: 'window', origin: 'app', path: '/', ready: '[data-shell-part="window"]' },
  { name: 'plugins', origin: 'app', path: '/#/host/plugins', ready: '[data-shell-part="window"]' },
  {
    name: 'credentials',
    origin: 'app',
    path: '/#/host/credentials',
    ready: '[data-shell-part="window"]',
  },
  ...settingsPages('app'),
  { name: 'parts', origin: 'app', path: '/?screen=parts' },
];
const pagesFrom = (spec) =>
  spec.split(',').map((entry) => {
    const name = entry.split('=')[0];
    return { name, origin: 'app', path: entry.slice(name.length + 1) };
  });
const PART = process.env.PART;
const ONLY = process.env.ONLY?.split(',');
const [shard, shards] = (process.env.RING_SHARD ?? '1/1').split('/').map(Number);
if (!(shard >= 1 && shard <= shards))
  throw new Error(`RING_SHARD=${process.env.RING_SHARD}: it is <i>/<n> with 1 <= i <= n`);

const failures = [];
const report = {
  engines,
  viewports,
  pages: [],
  failures,
  noVisibleFocus: [],
  notFocusVisible: [],
  unreachable: [],
  modal: [],
};
const fail = (text, detail) => {
  if (OFF?.test(text)) return;
  failures.push(text);
  report.pages.at(-1)?.findings.push({ text, ...detail });
};

// ---- the page side ---------------------------------------------------------------------------------------------------------------------------------------------
// One pass over every focusable element, synchronous (one round trip for thousands of controls). Each element is scrolled to the centre of every scroller that holds
// it before it is measured, so a control scrolled partly out of view is never counted as cut: a ring that is still cut is one no scroll can show whole (it touches the
// end of a scroller's content, or a box that clips without scrolling). A modal dialog that is open is walked instead of the page behind it, and said so.
function walkPage({ scope }) {
  const FOCUSABLE =
    'a[href], button, input:not([type="hidden"]), select, textarea, summary, iframe, [tabindex], [contenteditable="true"], [contenteditable=""]';
  const r = (n) => Math.round(n * 10) / 10;
  const modal =
    scope === null
      ? ([...document.querySelectorAll('dialog[open], [aria-modal="true"]')].find(
          (d) => d.matches('dialog:modal, [aria-modal="true"]') && d.getClientRects().length > 0,
        ) ?? null)
      : null;
  const root = modal ?? (scope === null ? document : document.querySelector(scope));
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const pathOf = (el) => {
    const parts = [];
    for (
      let node = el;
      node && node !== document.documentElement && parts.length < 5;
      node = node.parentElement
    ) {
      const part =
        node.getAttribute('data-ov-part') ??
        node.getAttribute('data-shell-part') ??
        node.getAttribute('data-shell-region');
      // Class names without the build's hash, so one finding reads the same in every build.
      const cls =
        typeof node.className === 'string' && node.className !== ''
          ? `.${node.className
              .split(/\s+/)[0]
              .replace(/_[a-z0-9]{5}_\d+$/, '')
              .replace(/^_|_(?=[a-z-]*[A-Z0-9])[\w-]{5,6}$/g, '')}`
          : '';
      parts.unshift(`${node.tagName.toLowerCase()}${part ? `[${part}]` : cls}`);
    }
    return parts.join(' > ');
  };
  const where = (el) => ({
    path: pathOf(el),
    part: el.closest('[data-ov-part]')?.getAttribute('data-ov-part') ?? null,
    example: el.closest('[data-example]')?.getAttribute('data-example') ?? null,
    label: (el.getAttribute('aria-label') ?? el.textContent ?? '').trim().slice(0, 60),
  });
  const clips = (style) => {
    const paint = /\b(?:paint|strict|content)\b/.test(style.contain);
    return { x: paint || style.overflowX !== 'visible', y: paint || style.overflowY !== 'visible' };
  };

  if (root === null)
    return {
      checked: 0,
      modal: null,
      clip: [],
      covers: [],
      regionRing: [],
      size: [],
      noVisibleFocus: [],
      notFocusVisible: [],
      unreachable: [],
    };
  const out = {
    checked: 0,
    modal: modal === null ? null : pathOf(modal),
    clip: [],
    covers: [],
    regionRing: [],
    size: [],
    noVisibleFocus: [],
    notFocusVisible: [],
    unreachable: [],
  };
  // A Tab stop, or a member of a roving group that the arrows move the focus to (tabindex -1 with a widget role, or the kit's roving item): both draw a ring when they have the focus.
  const ROVING =
    '[data-roving-item], [role="option"], [role="row"], [role="treeitem"], [role="tab"], [role="menuitem"], [role="menuitemcheckbox"], [role="menuitemradio"], [role="gridcell"], [role="radio"]';
  const reachable = (el) =>
    el.tabIndex >= 0 || (el.getAttribute('tabindex') === '-1' && el.matches(ROVING));
  const candidates = [...root.querySelectorAll(FOCUSABLE)].filter(
    (el) =>
      reachable(el) &&
      !el.matches(':disabled') &&
      !el.closest('[inert], [hidden], [aria-hidden="true"]') &&
      el.getClientRects().length > 0 &&
      getComputedStyle(el).visibility === 'visible',
  );
  window.__ringEls = candidates;
  candidates.forEach((el, index) => {
    if (!el.isConnected) return;
    el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    const region = el.hasAttribute('data-ov-scroll-region');
    const outlineOf = (style) =>
      `${style.outlineWidth} ${style.outlineStyle} ${style.outlineColor} offset ${style.outlineOffset}`;
    let resting;
    if (region) {
      if (document.activeElement === el) el.blur();
      resting = outlineOf(getComputedStyle(el));
    }
    el.focus({ preventScroll: true });
    if (document.activeElement !== el) return;
    out.checked += 1;
    if (!el.matches(':focus-visible')) {
      out.notFocusVisible.push(where(el));
      return;
    }

    const style = getComputedStyle(el);
    const width = style.outlineStyle === 'none' ? 0 : parseFloat(style.outlineWidth) || 0;
    if (width === 0) {
      if (!region) out.noVisibleFocus.push(where(el));
      return;
    }

    if (region) {
      if (outlineOf(style) === resting) return;
      out.regionRing.push({
        ...where(el),
        outline: `${style.outlineWidth} ${style.outlineStyle} offset ${style.outlineOffset}`,
      });
    }
    const grow = width + (parseFloat(style.outlineOffset) || 0);
    const box = el.getBoundingClientRect();
    const ring = {
      left: box.left - grow,
      top: box.top - grow,
      right: box.right + grow,
      bottom: box.bottom + grow,
    };
    if (
      !el.hasAttribute('data-ov-full-ring') &&
      ring.right - ring.left > 0.6 * vw &&
      ring.bottom - ring.top > 0.6 * vh
    )
      out.size.push({
        ...where(el),
        ring: [r(ring.right - ring.left), r(ring.bottom - ring.top)],
        viewport: [vw, vh],
      });

    const clipBoxes = [];
    for (
      let node = el.parentElement;
      node && node !== document.documentElement;
      node = node.parentElement
    ) {
      const clip = clips(getComputedStyle(node));
      if (!clip.x && !clip.y) continue;
      const b = node.getBoundingClientRect();
      const pad = { left: b.left + node.clientLeft, top: b.top + node.clientTop };
      pad.right = pad.left + node.clientWidth;
      pad.bottom = pad.top + node.clientHeight;
      clipBoxes.push({ clip, pad });
      // Wholly outside a clip after scrolling: a control no scroll reaches (a hidden lane, a collapsed box). Reported, not a cut ring.
      if (
        (clip.x && (ring.right <= pad.left || ring.left >= pad.right)) ||
        (clip.y && (ring.bottom <= pad.top || ring.top >= pad.bottom))
      ) {
        out.unreachable.push({ ...where(el), ancestor: pathOf(node) });
        return;
      }

      const over = {
        left: clip.x ? pad.left - ring.left : 0,
        right: clip.x ? ring.right - pad.right : 0,
        top: clip.y ? pad.top - ring.top : 0,
        bottom: clip.y ? ring.bottom - pad.bottom : 0,
      };
      for (const [side, px] of Object.entries(over)) {
        if (px > 0.5)
          out.clip.push({
            ...where(el),
            ancestor: pathOf(node),
            axis: side === 'left' || side === 'right' ? 'x' : 'y',
            side,
            overflowPx: r(px),
          });
      }
    }

    // Cover candidates: the midpoint of each ring edge (its middle line) where the topmost element is not the control, inside it or one of its ancestors. Whether the
    // ring's pixel is really painted over is decided by the pixel itself (the Node side reads it), not by the DOM: a neighbour whose box the ring overlaps may paint below it.
    const half = width / 2;
    const mid = { x: (box.left + box.right) / 2, y: (box.top + box.bottom) / 2 };
    const points = {
      top: [mid.x, ring.top + half],
      bottom: [mid.x, ring.bottom - half],
      left: [ring.left + half, mid.y],
      right: [ring.right - half, mid.y],
    };
    for (const [side, [x, y]] of Object.entries(points)) {
      // A point a clipping ancestor cuts away is the clip's finding, not a cover.
      if (
        x < 0 ||
        y < 0 ||
        x >= vw ||
        y >= vh ||
        clipBoxes.some(
          ({ clip, pad }) =>
            (clip.x && (x < pad.left || x >= pad.right)) ||
            (clip.y && (y < pad.top || y >= pad.bottom)),
        )
      )
        continue;
      const top = document.elementFromPoint(x, y);
      if (top !== null && top !== el && !el.contains(top) && !top.contains(el))
        out.covers.push({ index, side, by: pathOf(top), ...where(el) });
    }
  });

  document.activeElement?.blur?.();
  return out;
}

// Focuses candidate `index` again, scrolled as it was measured, paints its ring in `colour`, and answers where the middle of each ring edge is now (null: it can no longer take the focus).
function ringIn({ index, colour }) {
  // The list of the walk is gone: the page was reloaded under the probe.
  if (window.__ringEls === undefined) throw new Error('reloaded under the walk');
  const el = window.__ringEls[index];
  if (!el?.isConnected) return null;
  el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
  el.focus({ preventScroll: true });
  if (document.activeElement !== el || !el.matches(':focus-visible')) return null;
  el.style.setProperty('transition', 'none', 'important');
  el.style.setProperty('outline-color', colour, 'important');
  const style = getComputedStyle(el);
  const inset = (parseFloat(style.outlineWidth) || 0) / 2 + (parseFloat(style.outlineOffset) || 0);
  const box = el.getBoundingClientRect();
  const mid = { x: (box.left + box.right) / 2, y: (box.top + box.bottom) / 2 };
  const points = {
    top: [mid.x, box.top - inset],
    bottom: [mid.x, box.bottom + inset],
    left: [box.left - inset, mid.y],
    right: [box.right + inset, mid.y],
  };
  return Object.fromEntries(
    Object.entries(points).map(([side, [x, y]]) => [side, { x: Math.floor(x), y: Math.floor(y) }]),
  );
}

// The colour of one CSS pixel of the page, from a screenshot of it (a PNG of 1 x 1 at device scale 1), as [r, g, b].
async function pixel(page, x, y) {
  const png = await page.screenshot({
    clip: { x, y, width: 1, height: 1 },
    animations: 'disabled',
    caret: 'hide',
  });
  const chunks = [];
  let colourType = 6;
  for (let at = 8; at < png.length;) {
    const length = png.readUInt32BE(at);
    const type = png.toString('ascii', at + 4, at + 8);
    if (type === 'IHDR') colourType = png[at + 17];
    if (type === 'IDAT') chunks.push(png.subarray(at + 8, at + 8 + length));
    at += 12 + length;
  }
  const raw = inflateSync(Buffer.concat(chunks));
  // One row: the filter byte, then the pixel. Every filter predicts the first pixel of the first row from zeros, so its bytes are the colour.
  return [raw[1], raw[2], raw[3]].slice(0, colourType === 0 ? 1 : 3);
}

const same = (a, b) => a.every((v, i) => Math.abs(v - b[i]) <= 8);

// Waits until the page has what is `selector` and has stopped changing (no mutation for 500 ms, or 4 s of a page that never stops: a live stream, a loader), at most 30 s.
const quiet = (page, selector) =>
  page.evaluate(
    (selector) =>
      new Promise((resolve) => {
        let timer;
        let readyAt = null;
        const done = (settled) => {
          observer.disconnect();
          clearTimeout(cap);
          clearInterval(poll);
          clearTimeout(timer);
          resolve(settled);
        };
        const arm = () => {
          clearTimeout(timer);
          timer = setTimeout(() => (readyAt !== null ? done(true) : arm()), 500);
        };
        const observer = new MutationObserver(arm);
        observer.observe(document, { subtree: true, childList: true, attributes: true });
        const poll = setInterval(() => {
          if (readyAt === null && document.querySelector(selector) !== null)
            readyAt = performance.now();
          if (readyAt !== null && performance.now() - readyAt > 4000) done(true);
        }, 100);
        arm();
        const cap = setTimeout(() => done(false), 30000);
      }),
    selector,
  );

const ANY_CONTENT = 'button, a[href], input, [tabindex], dialog[open], [data-example]';

const newContext = (browser, viewport) =>
  browser.newContext({ viewport: SIZES[viewport], deviceScaleFactor: 1, reducedMotion: 'reduce' });

// The covers among the walk's candidates that the pixel confirms (the pixel stays the same when the ring is painted magenta and then lime, so something is painted over it there; what lies under the
// ring, of whatever colour, does not matter), and the controls none of whose four ring edges is painted at all.
async function confirmCovers(page, candidates) {
  const covered = [];
  const invisible = [];
  const tried = new Map();
  // A tooltip opens on focus and outlives it: a transient surface, not a cover of the ring, so it is not drawn while the pixels are read.
  if (candidates.length > 0)
    await page.addStyleTag({ content: '[role="tooltip"] { visibility: hidden !important; }' });
  for (const [index, points] of Map.groupBy(candidates, (c) => c.index)) {
    const keys = points.map((c) => [c.part, c.example, c.path, c.by, c.side].join('|'));
    if (keys.every((key) => (tried.get(key) ?? 0) >= 3)) continue;
    for (const key of keys) tried.set(key, (tried.get(key) ?? 0) + 1);
    const at = await page.evaluate(ringIn, { index, colour: 'rgb(255, 0, 255)' });
    if (at === null) continue;
    const first = [];
    for (const c of points) first.push(await pixel(page, at[c.side].x, at[c.side].y));
    await page.evaluate(ringIn, { index, colour: 'rgb(0, 255, 0)' });
    const under = [];
    for (const [i, c] of points.entries())
      if (same(first[i], await pixel(page, at[c.side].x, at[c.side].y)))
        under.push({ ...c, ...at[c.side], index: undefined });
    await page.evaluate((i) => window.__ringEls?.[i]?.style.removeProperty('outline-color'), index);
    if (under.length === 4) invisible.push({ ...under[0], why: 'no ring pixel on any edge' });
    else covered.push(...under);
  }

  return { covered, invisible };
}

// Walks one page in `context`. `part`: the run shows one part of the parts page, which may well have nothing to focus.
async function probePage(
  context,
  engine,
  viewport,
  url,
  name,
  { plant, scope = null, ready = ANY_CONTENT, part } = {},
) {
  const where = `${engine}@${viewport} ${name}${part ? `/${part}` : ''}`;
  const run = { engine, viewport, page: name, ...(part && { part }), url, findings: [] };
  report.pages.push(run);
  const started = Date.now();
  for (let attempt = 1; ; attempt += 1) {
    const page = await context.newPage();
    try {
      await page.goto(url, { waitUntil: 'load' });
      if (!(await quiet(page, ready))) throw new Error(`no ${ready} after 30 s`);
      if (plant) await plant(page);
      // The keyboard's modality: a key press before the walk, so a focus() from script matches :focus-visible as a Tab does.
      await page.keyboard.press('Shift');
      const got = await page.evaluate(walkPage, { scope });
      const { covered, invisible } = await confirmCovers(page, got.covers);
      run.checked = got.checked;
      const at = { engine, viewport, page: name };
      if (got.modal !== null) {
        run.modal = got.modal;
        report.modal.push({ ...at, part, dialog: got.modal });
        console.log(
          `NOTE ${where}: a modal dialog is open (${got.modal}); it was walked, the page behind it was not`,
        );
      }
      if (got.checked === 0 && scope === null && !part)
        fail(`page: ${where}: no focusable element was checked`, {});
      for (const f of got.clip)
        fail(
          `ring-clip: ${where}: ${f.path} (${f.example ?? f.part ?? ''}) cut ${f.overflowPx} px on its ${f.side} by ${f.ancestor}`,
          { kind: 'ring-clip', ...f },
        );
      for (const f of covered)
        fail(
          `ring-covered: ${where}: ${f.path} (${f.example ?? f.part ?? ''}) covered on its ${f.side} by ${f.by}`,
          { kind: 'ring-covered', ...f },
        );
      for (const f of got.regionRing)
        fail(`scroll-region-ring: ${where}: ${f.path} draws ${f.outline}`, {
          kind: 'scroll-region-ring',
          ...f,
        });
      for (const f of got.size)
        fail(
          `ring-size: ${where}: ${f.path} ring ${f.ring.join(' x ')} in ${f.viewport.join(' x ')}`,
          { kind: 'ring-size', ...f },
        );
      report.noVisibleFocus.push(...invisible.map((f) => ({ ...at, ...f })));
      for (const key of ['noVisibleFocus', 'notFocusVisible', 'unreachable'])
        report[key].push(...got[key].map((f) => ({ ...at, ...f })));
      console.error(
        `${where}: ${got.checked} checked, ${run.findings.length} findings, ${Date.now() - started} ms`,
      );
      return;
    } catch (error) {
      const message = String(error.message).split('\n')[0];
      if (
        attempt < 3 &&
        /reloaded under|context was destroyed|navigation|after 30 s/i.test(message)
      ) {
        console.error(`${where}: again (${message})`);
        continue;
      }

      fail(`page: ${where}: the walk threw: ${message}`, {});
      return;
    } finally {
      await page.close();
    }
  }
}

// The parts of the parts page, read from the page itself.
async function partNames(context, url) {
  const page = await context.newPage();
  try {
    await page.goto(url, { waitUntil: 'load' });
    await page.waitForSelector('[data-example]', { state: 'attached', timeout: 60000 });
    return await page.evaluate(() => [
      ...new Set(
        [...document.querySelectorAll('[data-example]')].map(
          (el) => el.dataset.example.split('/')[0],
        ),
      ),
    ]);
  } finally {
    await page.close();
  }
}

// One row for each (kind, part, example, element, cause, side) with the pages, engines and viewports it was seen in, the worst overflow kept.
function dedupe() {
  const rows = new Map();
  for (const run of report.pages) {
    for (const f of run.findings) {
      if (f.kind === undefined) continue;
      const cause = f.ancestor ?? f.by ?? f.outline ?? '';
      const key = [f.kind, f.part, f.example, f.path, cause, f.side].join('|');
      const row = rows.get(key) ?? {
        kind: f.kind,
        part: f.part,
        example: f.example,
        path: f.path,
        label: f.label,
        cause,
        side: f.side ?? null,
        overflowPx: 0,
        pages: [],
        engines: [],
        viewports: [],
      };
      row.overflowPx = Math.max(row.overflowPx, f.overflowPx ?? 0);
      for (const [list, value] of [
        [row.pages, run.page],
        [row.engines, run.engine],
        [row.viewports, run.viewport],
      ])
        if (!list.includes(value)) list.push(value);
      rows.set(key, row);
    }
  }
  return [...rows.values()].sort(
    (a, b) =>
      String(a.part ?? a.example).localeCompare(String(b.part ?? b.example)) ||
      a.path.localeCompare(b.path),
  );
}

function summaryByPart(rows) {
  const table = new Map();
  for (const row of rows) {
    const name = row.example?.split('/')[0] ?? row.part ?? `(${row.pages[0]})`;
    const entry = table.get(name) ?? {
      'ring-clip': 0,
      'ring-covered': 0,
      'scroll-region-ring': 0,
      'ring-size': 0,
    };
    entry[row.kind] += 1;
    table.set(name, entry);
  }
  return [...table.entries()].sort(
    (a, b) =>
      Object.values(b[1]).reduce((x, y) => x + y) - Object.values(a[1]).reduce((x, y) => x + y),
  );
}

// ---- the faults a control plants: each a small box of its own, in the viewport, out of the page's flow --------------------------------------------------------------
const STAGE =
  'position: fixed; left: 200px; top: 200px; z-index: 2147483000; display: flex; gap: 40px; background: Canvas;';
const plantStage =
  (html, css, stage = STAGE) =>
  (page) =>
    page.evaluate(
      ({ html, css, stage }) => {
        const style = document.createElement('style');
        style.textContent = `[data-ring-control] :focus-visible { outline: 2px solid currentcolor; outline-offset: 2px; } ${css}`;
        document.head.append(style);
        const root = document.createElement('div');
        root.setAttribute('data-ring-control', '');
        root.style.cssText = stage;
        root.innerHTML = html;
        document.body.append(root);
      },
      { html, css, stage },
    );

const CONTROLS = {
  'clip-zero-gutter': {
    says: /^ring-clip: /,
    fault: 'a focused button in a box that clips with no padding',
    plant: plantStage(
      '<div style="overflow: hidden; padding: 0; display: flex"><button type="button">Clipped</button></div>',
      '',
    ),
  },
  'covered-ring': {
    says: /^ring-covered: /,
    fault: "a positioned sibling drawn over the top edge of a focused button's ring",
    plant: plantStage(
      '<div style="position: relative; padding: 8px"><button type="button">Covered</button><i style="position: absolute; left: 0; right: 0; top: 0; height: 9px; z-index: 1; background: Canvas"></i></div>',
      '',
    ),
  },
  'scroll-region-ring': {
    says: /^scroll-region-ring: /,
    fault: 'a scroll region that draws a ring (inset, so nothing clips it)',
    plant: plantStage(
      '<div data-ov-scroll-region role="region" aria-label="Planted" tabindex="0" style="width: 120px; height: 60px; overflow: auto; padding: 8px">rows</div>',
      '[data-ring-control] [data-ov-scroll-region]:focus-visible { outline-offset: -2px; }',
    ),
  },
  'huge-ring': {
    says: /^ring-size: /,
    fault:
      'a control whose ring surrounds 80% of the viewport (inset, on a stage that fills the viewport, so nothing else lies under its edges)',
    plant: plantStage(
      '<div role="button" tabindex="0" style="width: 80vw; height: 80vh">Region</div>',
      '[data-ring-control] [role="button"]:focus-visible { outline-offset: -2px; }',
      'position: fixed; inset: 0; z-index: 2147483000; display: flex; align-items: center; justify-content: center; background: Canvas;',
    ),
  },
};

async function runControl(urls) {
  const control = CONTROLS[CONTROL];
  if (control === undefined)
    throw new Error(
      `no control named ${CONTROL}; the controls are ${Object.keys(CONTROLS).join(', ')}`,
    );
  if (process.env.ASSERTION_OFF === 'says') OFF = control.says;
  const parts = urls.find((entry) => entry.name === 'parts') ?? urls[0];
  // The parts page of one small part: the control's stage is what is walked, the page is its background.
  const url = `${parts.url}${parts.url.includes('?') ? '&' : '?'}part=Button`;
  let code = 0;
  for (const engine of engines) {
    const browser = await launch(engine);
    const runs = [];
    for (const plant of [null, control.plant]) {
      failures.length = 0;
      const context = await newContext(browser, '1440x900');
      await probePage(context, engine, '1440x900', url, 'parts', {
        plant,
        scope: '[data-ring-control]',
      });
      await context.close();
      runs.push([...failures]);
    }

    await browser.close();
    const [clean, planted] = runs;
    if (clean.length > 0) {
      console.log(
        `INVALID: ${CONTROL} (${engine}): the clean run is not silent:\n  ${clean.join('\n  ')}`,
      );
      code = Math.max(code, 3);
      continue;
    }

    const strays = planted.filter((text) => !control.says.test(text));
    if (strays.length > 0) {
      console.log(
        `INVALID: ${CONTROL} (${engine}; ${control.fault}) trips assertions it is not named for: ${strays.slice(0, 3).join(' | ')}`,
      );
      code = Math.max(code, 2);
    } else if (planted.length === 0) {
      console.log(`NOT DETECTED: ${CONTROL} (${engine}; ${control.fault})`);
      code = Math.max(code, 1);
    } else {
      console.log(`detected: ${CONTROL} (${engine}; ${control.fault}): ${planted[0]}`);
    }
  }

  return code;
}

const listed = process.env.PAGES
  ? pagesFrom(process.env.PAGES)
  : BASE_URL !== undefined
    ? PAGES_LIVE
    : PAGES_BUILT;
const named = (name, entry) => entry.name === name || entry.name.startsWith(`${name}-`);
const unknown = ONLY?.filter((name) => !listed.some((entry) => named(name, entry)));
if (unknown?.length)
  throw new Error(
    `ONLY names no page: ${unknown.join(', ')}; the pages are ${listed.map((entry) => entry.name).join(', ')}`,
  );
const wanted =
  ONLY === undefined || CONTROL !== ''
    ? listed
    : listed.filter((entry) => ONLY.some((name) => named(name, entry)));

console.log(`uptime: ${execSync('uptime').toString().trim()}`);
const servers = [];
const origins = {};
if (BASE_URL !== undefined) {
  origins.app = BASE_URL;
} else if (wanted.some((entry) => entry.origin === 'app')) {
  const app = await serve(buildUiNext());
  servers.push(app.server);
  origins.app = app.url.replace(/\/$/, '');
}

if (BASE_URL === undefined && CONTROL === '') {
  const fixtureServer = async (key, dist) => {
    const served = await serveFixtures(dist());
    servers.push(served.server);
    origins[key] = served.origin;
  };
  if (wanted.some((entry) => entry.origin === 'fixtures'))
    await fixtureServer('fixtures', buildFixtures);
  if (wanted.some((entry) => entry.origin === 'settings')) {
    // FIXTURE_DIST names the shell's fixtures, not the settings one.
    const shellDist = process.env.FIXTURE_DIST;
    delete process.env.FIXTURE_DIST;
    await fixtureServer('settings', buildSettingsFixture);
    if (shellDist !== undefined) process.env.FIXTURE_DIST = shellDist;
  }
}

const urls = wanted
  .filter((entry) => origins[entry.origin] !== undefined)
  .map(({ name, origin, path, ready }) => ({ name, url: `${origins[origin]}${path}`, ready }));
let code = 0;
try {
  if (CONTROL !== '') {
    code = await runControl(urls);
  } else {
    for (const engine of engines) {
      const browser = await launch(engine);
      for (const viewport of viewports) {
        const context = await newContext(browser, viewport);
        for (const { name, url, ready } of urls) {
          if (name !== 'parts') {
            await probePage(context, engine, viewport, url, name, { ready });
            continue;
          }

          const names = PART
            ? [PART]
            : (await partNames(context, url)).filter((_, index) => index % shards === shard - 1);
          for (const part of names)
            await probePage(context, engine, viewport, `${url}&part=${part}`, name, {
              part,
              ready: '[data-example]',
            });
          const checked = report.pages
            .filter(
              (run) => run.page === name && run.engine === engine && run.viewport === viewport,
            )
            .reduce((sum, run) => sum + (run.checked ?? 0), 0);
          if (checked === 0)
            fail(`page: ${engine}@${viewport} ${name}: no focusable element was checked`, {});
        }

        await context.close();
      }

      await browser.close();
    }

    report.rows = dedupe();
    for (const row of report.rows)
      console.log(
        `FAIL ${row.kind}: ${row.pages.join(',')} ${row.example ?? row.part ?? ''} ${row.path} ${row.side ?? ''} ${row.cause}${row.overflowPx ? ` ${row.overflowPx} px` : ''} [${row.engines.join(' ')} ${row.viewports.join(' ')}]`,
      );
    for (const text of failures.filter((t) => t.startsWith('page: '))) console.log(`FAIL ${text}`);
    console.log('\npart | ring-clip | ring-covered | scroll-region-ring | ring-size');
    for (const [name, c] of summaryByPart(report.rows))
      console.log(
        `${name} | ${c['ring-clip']} | ${c['ring-covered']} | ${c['scroll-region-ring']} | ${c['ring-size']}`,
      );
    const checked = report.pages.reduce((sum, page) => sum + (page.checked ?? 0), 0);
    console.log(
      `${checked} focused elements on ${report.pages.length} page runs: ${failures.length} failures in ${report.rows.length} distinct findings; ${report.noVisibleFocus.length} focusable with no visible focus, ${report.notFocusVisible.length} not :focus-visible, ${report.unreachable.length} unreachable by scrolling, ${report.modal.length} runs behind a modal`,
    );
    code = failures.length > 0 ? 1 : 0;
  }
} finally {
  for (const server of servers) server.close();
  if (process.env.REPORT) writeFileSync(process.env.REPORT, `${JSON.stringify(report, null, 1)}\n`);
}

process.exit(code);
