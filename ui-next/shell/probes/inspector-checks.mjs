// The shell's right region (LH4b) in a real engine, on the fixture's `?case=inspector` (fixture.tsx: the real `Shell` and the kit's `InspectorPanel` over the window's menu host, and a page with one control, "Inspect", that opens it).
// It reads what jsdom cannot, with real key presses: where the region is, what the page does to make room, and where the focus goes. shell-probe.mjs runs it (section `inspector`) in WebKit and Chromium at 1440 x 900 and 1280 x 800
// (decision A15), and runs its negative controls. The name starts each line of a failure:
//
//   inspector.landmark   one `aside`, a `complementary` landmark named by the registration, after the page in the document, with `tabindex` -1 of its own
//   inspector.fixed      360 px wide, as high as the page, against the window's right edge
//   inspector.fills      the content (the panel) fills the region: the same rectangle
//   inspector.beside     the page is narrowed by the region and its 5 px gutter, keeps its left edge, and the two do not overlap
//   inspector.fits       the page keeps 360 px or more, and nothing sticks out sideways
//   inspector.focus      opened with Enter on the control: the focus is on the region's own element
//   inspector.swap       new content replaces the old in place: the same element, another title, the focus where it was
//   inspector.kept       a replacement that removes the control that had the focus inside the region (the new record has no primary command) leaves the focus on the region's own element, not on the body
//   inspector.f6         F6 from the page goes to the region, and on from it to the top row
//   inspector.menu       Escape closes a menu the content opened, opened with the keyboard and with the pointer, and leaves the region and the owner alone
//   inspector.escape     the next Escape, from inside the region, asks the owner to close it, once, and the region goes
//   inspector.gone       the region is removed with the registration (the owner stops registering it, or Escape was answered): the page has its width again
//   inspector.return     the focus is on the control that opened the region after it went with the focus inside it
//   inspector.narrow     1,028 px wide: no region, and the owner is asked to close it; 1,029 px: the region, and the page keeps 360 px
//   inspector.axe        axe-core: nothing serious or critical in the window with the region open, and no violation at all in the region
//   inspector.errors     the page raised no error and no request failed
import path from 'node:path';
import { NATIVE_VIEWPORTS, open } from './harness.mjs';

/** `--_inspector` and `--_inspector-gutter` of Shell.module.css, and the least window of useInspectorRoom.ts: the page keeps 360 px at 1,029 (1,029 - 10 of gutters - 45 rail and its gutter - 244 sidebar - 5 - 365). */
const WIDTH = 360;
const GUTTER = 5;
const PAGE_MIN = 360;
const MIN_WINDOW = 1029;
const REGION = '[data-shell-region="inspector"]';
const OPENER = '[data-fixture="opener"]';
/** Every wait for the page to change is short: a region that is not there is a failure to report, not a 30 s timeout. */
const WAIT = { timeout: 5000 };

/** One reading of the window: the rectangles of the page and of the region, the region's markup, and which element has the focus (by the name the probe gives it). */
const read = (page) =>
  page.evaluate(
    ([region, opener]) => {
      const r2 = (n) => Math.round(n * 100) / 100;
      const box = (el) => {
        if (el === null) return null;
        const b = el.getBoundingClientRect();
        return [b.x, b.y, b.width, b.height].map(r2);
      };
      const q = (selector) => document.querySelector(selector);
      const aside = q(region);
      const active = document.activeElement;
      const named =
        active === null || active === document.body
          ? 'body'
          : active === aside
            ? 'region'
            : active.matches(opener)
              ? 'opener'
              : (active.getAttribute('role') ?? active.tagName.toLowerCase());
      return {
        window: box(q('[data-shell-part="window"]')),
        island: box(q('[data-shell-region="island"]')),
        region: box(aside),
        content: box(aside?.firstElementChild ?? null),
        sideways:
          document.documentElement.scrollWidth > innerWidth ||
          q('[data-shell-part="window"]').scrollWidth > innerWidth,
        drawn: aside !== null,
        tag: aside?.tagName ?? null,
        tabindex: aside?.getAttribute('tabindex') ?? null,
        afterPage:
          aside !== null &&
          Boolean(q('main').compareDocumentPosition(aside) & Node.DOCUMENT_POSITION_FOLLOWING),
        title: aside?.querySelector('h2')?.textContent ?? null,
        menus: document.querySelectorAll('[role="menu"]').length,
        closed: window.__inspector.closed,
        active: named,
      };
    },
    [REGION, OPENER],
  );

/** Opens the region the way a person does: the control has the focus (what the region must give it back to) and Enter presses it. False when no region is drawn within the wait. */
async function openRegion(page) {
  await page.focus(OPENER);
  await page.keyboard.press('Enter');
  return page.waitForSelector(REGION, WAIT).then(
    () => true,
    () => false,
  );
}

const gone = (page) =>
  page.waitForSelector(REGION, { state: 'detached', ...WAIT }).then(
    () => true,
    () => false,
  );

/** axe-core over the window with the region open, and over the region alone. A violation is `<id> (<impact>, <nodes>): <markup>`. */
async function violations(page, axe) {
  await page.addScriptTag({ content: axe });
  return page.evaluate(async (region) => {
    const run = async (context) =>
      (await axe.run(context, { resultTypes: ['violations'] })).violations.map((v) => ({
        impact: v.impact,
        text: `${v.id} (${v.impact}, ${String(v.nodes.length)}): ${v.nodes[0]?.html.slice(0, 100)}`,
      }));
    return { window: await run(document), region: await run(document.querySelector(region)) };
  }, REGION);
}

/**
 * The section: for each viewport a fresh page, the region opened and read, then each of the behaviours above. `plant` is a negative control's fault, laid over the page before the steps (`css` after it loaded, `init` before its own scripts):
 * it is made outside every assertion, so removing an assertion removes only what judges it. `fail(where, what)` collects a failure; a step that cannot be done (a control that cannot be pressed, a wait that runs out) is one too.
 */
export async function inspectorSection(args) {
  const { browser, engine, origin, plant = {}, viewports = NATIVE_VIEWPORTS, fail } = args;
  for (const [viewportName, viewport] of Object.entries(viewports)) {
    const at = (name) => `inspector.${name} ${engine} ${viewportName}`;
    const { page, context, errors } = await open(
      browser,
      `${origin}/shell/probes/fixture.html?case=inspector`,
      viewport,
      { init: plant.init },
    );
    page.setDefaultTimeout(WAIT.timeout);
    try {
      if (plant.css !== undefined) await page.addStyleTag({ content: plant.css });
      await readViewport({ ...args, page, errors, at, viewportName, viewport });
    } catch (error) {
      fail(at('steps'), `${error.name}: ${String(error.message).split('\n')[0]}`);
    } finally {
      await context.close();
    }
  }
}

async function readViewport({
  page,
  errors,
  at,
  fail,
  record = () => undefined,
  axe,
  shots,
  engine,
  viewportName,
  viewport,
}) {
  const base = await read(page);
  const rest = viewport.width - base.island[2];

  if (!(await openRegion(page))) {
    fail(at('landmark'), 'no region is drawn within 5 s of Enter on the control that opens it');
    return;
  }

  const on = await read(page);
  const [rx, ry, rw, rh] = on.region;
  const [ix, iy, iw, ih] = on.island;
  const named = await page.getByRole('complementary', { name: 'Acme details' }).count();
  if (named !== 1 || on.tag !== 'ASIDE' || !on.afterPage || on.tabindex !== '-1')
    fail(
      at('landmark'),
      `${String(named)} complementary landmarks named "Acme details", the element is ${String(on.tag)}, after the page: ${String(on.afterPage)}, tabindex ${String(on.tabindex)}`,
    );
  if (rw !== WIDTH || ry !== iy || rh !== ih || rx + rw !== on.window[2] - GUTTER)
    fail(
      at('fixed'),
      `the region is ${rw} x ${rh} at (${rx}, ${ry}), wanted ${WIDTH} px wide, as high as the page (${ih}) at y ${iy}, ending ${GUTTER} px from the window's right edge`,
    );
  if (iw !== base.island[2] - WIDTH - GUTTER || ix !== base.island[0] || rx < ix + iw)
    fail(
      at('beside'),
      `the page is ${iw} px wide from x ${ix}, wanted ${base.island[2] - WIDTH - GUTTER} px (${base.island[2]} less ${WIDTH + GUTTER}) from x ${base.island[0]}, and the region starts at ${rx}, where the page ends at ${ix + iw}`,
    );
  if (iw < PAGE_MIN || on.sideways)
    fail(
      at('fits'),
      `the page is ${iw} px wide (at least ${PAGE_MIN}), and the window ${on.sideways ? 'sticks out sideways' : 'does not'}`,
    );
  if (on.active !== 'region')
    fail(
      at('focus'),
      `the focus is on "${on.active}" after Enter on the control that opened the region, wanted the region`,
    );
  const [cx, cy, cw, ch] = on.content;
  if (cx !== rx || cy !== ry || cw !== rw || ch !== rh)
    fail(
      at('fills'),
      `the content is ${cw} x ${ch} at (${cx}, ${cy}), wanted the region's ${rw} x ${rh} at (${rx}, ${ry})`,
    );
  if (shots !== undefined)
    await page.screenshot({ path: path.join(shots, `inspector-${engine}-${viewportName}.png`) });

  // A new record replaces the old in place.
  await page.evaluate((region) => {
    document.querySelector(region).dataset.probe = 'same';
    window.__inspector.swap();
  }, REGION);
  await page.waitForFunction(
    ([region]) => document.querySelector(`${region} h2`)?.textContent === 'Entry 2',
    [REGION],
  );
  const swapped = await read(page);
  const same = await page.evaluate(
    (region) => document.querySelector(region).dataset.probe === 'same',
    REGION,
  );
  if (!same || swapped.active !== on.active)
    fail(
      at('swap'),
      `the region is ${same ? 'the same element' : 'another element'}, the focus went from "${on.active}" to "${swapped.active}"`,
    );

  // F6 from the page: the region, then the window's first region.
  await page.evaluate(() => document.querySelector('main').focus());
  await page.keyboard.press('F6');
  const f6 = (await read(page)).active;
  await page.keyboard.press('F6');
  const onward = (await read(page)).active;
  if (f6 !== 'region' || onward !== 'tab')
    fail(
      at('f6'),
      `F6 from the page went to "${f6}", and F6 again to "${onward}", wanted the region and the tab on screen`,
    );

  let found = { window: [], region: [] };
  if (axe !== undefined) {
    found = await violations(page, axe);
    for (const { impact, text } of found.window)
      if (impact === 'serious' || impact === 'critical') fail(at('axe'), `window: ${text}`);
    for (const { text } of found.region) fail(at('axe'), `region: ${text}`);
  }

  // A menu inside takes the first Escape; the next is the region's. Opened with the keyboard the focus is on an item, opened with the pointer on the menu: the menu is portaled out of the region and has the key either way (the readings
  // say where the focus was).
  const more = page.getByRole('button', { name: 'More actions' });
  const menuFocus = [];
  for (const how of ['key', 'pointer']) {
    await more.focus();
    if (how === 'key') await page.keyboard.press('Enter');
    else await more.click();
    await page.waitForSelector('[role="menu"]');
    menuFocus.push((await read(page)).active);
    await page.keyboard.press('Escape');
    await page.waitForSelector('[role="menu"]', { state: 'detached' });
    const menu = await read(page);
    if (!menu.drawn || menu.closed !== 0 || menu.menus !== 0)
      fail(
        at('menu'),
        `after Escape in a menu opened with the ${how}: region drawn ${String(menu.drawn)}, menus ${menu.menus}, the owner was asked ${menu.closed} times; wanted the menu closed, the region drawn and the owner not asked`,
      );
  }

  // A replacement that removes the control that had the focus inside the region (the new record has no primary command): the keyboard stays in the region, on its own element, and does not fall to the body.
  await page.getByRole('button', { name: 'Open', exact: true }).focus();
  const pressed = (await read(page)).active;
  const titled = (await read(page)).title;
  await page.evaluate(() => {
    window.__inspector.bare();
  });
  await page.waitForFunction(
    ([region, was]) => document.querySelector(`${region} h2`)?.textContent !== was,
    [REGION, titled],
  );
  const kept = await read(page);
  if (pressed !== 'button' || kept.active !== 'region')
    fail(
      at('kept'),
      `the focus was on "${pressed}" and the replacement has no such control: it is on "${kept.active}", wanted a control and then the region`,
    );

  // Each step below rests on the one before: a region that does not go is a failure of its own, and the rest of this viewport is not read.
  const left = async (name, what) => {
    if (await gone(page)) return true;
    fail(at(name), `the region is still drawn ${WAIT.timeout / 1000} s after ${what}`);
    return false;
  };
  await page.keyboard.press('Escape');
  if (!(await left('escape', 'Escape inside it'))) return;
  const escaped = await read(page);
  if (escaped.closed !== 1)
    fail(
      at('escape'),
      `Escape inside the region asked the owner ${escaped.closed} times, wanted once`,
    );
  if (escaped.island[2] !== base.island[2])
    fail(
      at('gone'),
      `after Escape the page is ${escaped.island[2]} px wide, wanted ${base.island[2]} px`,
    );
  if (escaped.active !== 'opener')
    fail(
      at('return'),
      `after Escape the focus is on "${escaped.active}", wanted the control that opened the region`,
    );

  // The owner stops registering it (the page or the tab changed) while the focus is inside it.
  await openRegion(page);
  await page.evaluate((region) => {
    document.querySelector(region).focus();
    window.__inspector.drop();
  }, REGION);
  if (!(await left('gone', 'the owner stopped registering it'))) return;
  const dropped = await read(page);
  if (dropped.island[2] !== base.island[2])
    fail(
      at('gone'),
      `after the owner dropped it the page is ${dropped.island[2]} px wide, wanted ${base.island[2]} px`,
    );
  if (dropped.active !== 'opener')
    fail(
      at('return'),
      `after the owner dropped it the focus is on "${dropped.active}", wanted the control that opened the region`,
    );

  // The least window: below it no region and the owner is asked; at it the page keeps its 360 px.
  await openRegion(page);
  const asked = (await read(page)).closed;
  await page.setViewportSize({ width: MIN_WINDOW - 1, height: viewport.height });
  if (!(await left('narrow', `the window narrowed to ${MIN_WINDOW - 1} px`))) return;
  const narrow = await read(page);
  if (narrow.closed !== asked + 1 || narrow.island[2] !== MIN_WINDOW - 1 - rest)
    fail(
      at('narrow'),
      `at ${MIN_WINDOW - 1} px: the owner was asked ${narrow.closed - asked} times, the page is ${narrow.island[2]} px wide; wanted once and ${MIN_WINDOW - 1 - rest} px`,
    );
  await page.setViewportSize({ width: MIN_WINDOW, height: viewport.height });
  await openRegion(page);
  const least = await read(page);
  if (!least.drawn || least.island[2] < PAGE_MIN || least.sideways)
    fail(
      at('narrow'),
      `at ${MIN_WINDOW} px: region drawn ${String(least.drawn)}, the page is ${least.island[2]} px wide, sideways ${String(least.sideways)}; wanted the region and a page of ${PAGE_MIN} px or more`,
    );

  record(`${engine} ${viewportName}`, {
    page: [base.island[2], on.island[2], least.island[2]],
    region: on.region,
    focus: on.active,
    f6: [f6, onward],
    menuFocus,
    escape: [escaped.closed, escaped.active],
    dropped: dropped.active,
    narrow: [narrow.closed - asked, narrow.island[2]],
    least: [least.drawn, least.sideways],
    axe:
      axe === undefined
        ? null
        : { window: found.window.map(({ text }) => text), region: found.region.length },
    errors: errors.length,
  });
  if (errors.length > 0) fail(at('errors'), errors.join(' | '));
}

/**
 * The negative controls: one fault of the page for each, which the assertion it is named for (`says`) must see and no other assertion may. A control is run clean and planted in ONE engine (`runControl`, 1440 x 900; the shell probe
 * runs it in each engine it is asked for, both by default, AGENTS rule 25): detected (exit 0) when the clean run is silent for `says`, the planted run trips it, and nothing else fails that did not fail clean; 1 NOT DETECTED; 2 it trips
 * another assertion; 3 the clean run already trips it. ASSERTION_OFF=says takes the control's own assertion out (a regular expression takes out another): the control must then print NOT DETECTED.
 */
export const CONTROLS = {
  'inspector-overlay': {
    says: /^inspector\.beside /,
    fault:
      "the region leaves the frame's grid and lies over the right edge of the page, which keeps its width",
    plant: {
      css: '[data-shell-part="frame"] { --_inspector: 0px; --_inspector-gutter: 0px; position: relative; } [data-shell-region="inspector"] { position: absolute; inset-block: 0; inset-inline-end: 0; inline-size: 360px; }',
    },
  },
  'inspector-unfocused': {
    says: /^inspector\.focus /,
    fault: 'the focus is taken out of the region as soon as it is drawn',
    plant: {
      init: `new MutationObserver((records) => { for (const record of records) for (const node of record.addedNodes) if (node instanceof Element && (node.matches('${REGION}') || node.querySelector('${REGION}') !== null)) queueMicrotask(() => document.activeElement?.blur()); }).observe(document, { childList: true, subtree: true });`,
    },
  },
};

export async function runControl({ name, engine, launch, origin, axe }) {
  const { says, plant, fault } = CONTROLS[name];
  const off =
    process.env.ASSERTION_OFF === 'says'
      ? says
      : process.env.ASSERTION_OFF === undefined
        ? undefined
        : new RegExp(process.env.ASSERTION_OFF);
  const results = {};
  for (const [label, planted] of [
    ['clean', undefined],
    ['planted', plant],
  ]) {
    const lines = [];
    const browser = await launch(engine);
    try {
      await inspectorSection({
        browser,
        engine,
        origin,
        axe,
        plant: planted,
        viewports: { '1440x900': NATIVE_VIEWPORTS['1440x900'] },
        fail: (where, what) => lines.push(`${where}: ${what}`),
      });
    } finally {
      await browser.close();
    }

    results[label] = lines.filter((line) => off === undefined || !off.test(line));
  }

  const trips = (lines) => lines.filter((line) => says.test(line));
  const strays = results.planted.filter(
    (line) => !says.test(line) && !results.clean.includes(line),
  );
  console.log(
    `\ncontrol ${name} in ${engine} (${fault}):\n  clean:   ${results.clean.length} failures, ${trips(results.clean).length} of the control's assertion\n  planted: ${results.planted.length} failures, ${trips(results.planted).length} of the control's assertion, ${strays.length} others that are new`,
  );
  console.log(
    `its assertion, to remove with ASSERTION_OFF: ${says.source}  (ASSERTION_OFF=says does it)`,
  );
  if (trips(results.clean).length > 0) {
    console.log(
      `INVALID: ${name} in ${engine}: the clean run already trips ${says.source}, so the control proves nothing: ${trips(results.clean)[0]}`,
    );
    return 3;
  }

  if (strays.length > 0) {
    console.log(
      `INVALID: ${name} in ${engine} trips assertions it is not named for: ${strays.slice(0, 3).join(' | ')}`,
    );
    return 2;
  }

  if (trips(results.planted).length === 0) {
    console.log(`NOT DETECTED: ${name} in ${engine} (${fault})`);
    return 1;
  }

  console.log(`detected: ${name} in ${engine}: ${trips(results.planted)[0]}`);
  return 0;
}
