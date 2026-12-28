// The renderer the person chose (issue #697 step 4, `gpuAcceleration`), in real browsers, in both engines at both viewports, over the REAL emulator and its REAL WebGL addon. The far end is the probe's own host (terminal-host.mjs);
// the settings are the fixture's (`?prefs=1`); the page is NOT told `?renderer=dom`, so the GPU renderer is what a terminal that is shown asks for, as in the product. A page that has the contexts counted: every canvas that asked for
// a WebGL context is kept (a wrapper of `getContext`, installed before the page's scripts), `made` is how many contexts were ever asked for (WebKit allows 16 live ones in a page), `live` is how many of those canvases are still in the
// document (the addon removes its canvas when it lets go) and `unreleased` is how many of those contexts the browser still holds (`isContextLost()` is false): addon-webgl 0.19.0 left its context held on `dispose()`, the 0.20 betas call `loseContext` (#6069), so off must leave none and on exactly one.
//   renderer-off   with the setting off from the start, ten hidings and showings of the terminal make NO WebGL context, and the terminal is drawn by the DOM's renderer: its rows are text (renderer.off)
//   renderer-live  with auto the terminal that is shown has one context (where the engine has WebGL); turned OFF while it is open the addon is let go of at once (no canvas of it in the page) and the DOM's rows are drawn
//                  (renderer.kill); ten hidings and showings make no context; turned back to auto while shown it makes one, and ten more make no more than that (renderer.back)
//   renderer-lost  with auto, a terminal whose GPU context is lost twice (the browser's own `WEBGL_lose_context`, as a driver reset does) stays on the DOM's renderer, however often it is shown: no third context (renderer.sticky);
//                  turned to `on` it makes one at once and tries again at every showing after a loss (renderer.on)
// Where the engine has no WebGL at all (a headless browser without a GPU or a software renderer) the sections say so and assert what still holds (no context is made with off; nothing throws): a GAP, noted, and never a pass
// for a thing that was not run. Every section waits for a state and never for a time. A control plants one fault in the page.
import { createHost } from './terminal-host.mjs';
import { serveContext } from './terminal-serve.mjs';

const LINUX = () => {
  Object.defineProperty(Navigator.prototype, 'platform', {
    get: () => 'Linux x86_64',
    configurable: true,
  });
};

/** What the sections read of the page, in the page, in one task. */
const HELPERS = () => {
  const gl = (window.__gl = { made: 0, canvases: new Set(), contexts: new Set() });
  const getContext = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function (kind, ...rest) {
    const context = getContext.call(this, kind, ...rest);
    if (context !== null && (kind === 'webgl' || kind === 'webgl2')) {
      gl.made += 1;
      gl.canvases.add(this);
      gl.contexts.add(context);
    }

    return context;
  };
  /** The GPU resets: every context the page holds is lost, as the browser does when the driver resets. */
  gl.loseAll = () => {
    for (const canvas of gl.canvases) {
      const context = getContext.call(canvas, 'webgl2') ?? getContext.call(canvas, 'webgl');
      context?.getExtension('WEBGL_lose_context')?.loseContext();
    }
  };
  gl.live = () => [...gl.canvases].filter((canvas) => canvas.isConnected).length;
  /** The contexts the page made that the browser still holds: a context the addon let go of on `dispose()` is lost (`WEBGL_lose_context`, addon-webgl #6069; 0.19.0 left it live). */
  gl.unreleased = () => [...gl.contexts].filter((context) => !context.isContextLost()).length;
  gl.shown = () =>
    [...document.querySelectorAll('.xterm')].find((element) => element.getClientRects().length > 0);
  /** The DOM's renderer draws the rows as text; the GPU's leaves them empty. */
  gl.rowsAreText = () =>
    /user@synthetic/.test(gl.shown()?.querySelector('.xterm-rows')?.textContent ?? '');
  /** Whether this engine has WebGL at all. */
  gl.supported = () =>
    getContext.call(document.createElement('canvas'), 'webgl2') !== null ||
    getContext.call(document.createElement('canvas'), 'webgl') !== null;
};

const sleep = async (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export const RENDERER_PARTS = { renderer: ['renderer-off', 'renderer-live', 'renderer-lost'] };

/** The negative controls: a fault of the page (`after` at the `stage` the section names). Each is seen by the assertion it is named for, and by that one. */
export const RENDERER_CONTROLS = {
  // The setting is off and a context is made all the same.
  'renderer-off-context': {
    assertion: 'renderer.off',
    section: 'renderer-off',
    stage: 'cycled',
    after: (page) => page.evaluate(() => document.createElement('canvas').getContext('webgl2')),
  },
  // The page hears no event of the host: the kill switch is never heard.
  'renderer-kill-not-live': {
    assertion: 'renderer.kill',
    section: 'renderer-live',
    stage: 'ready',
    after: (page) =>
      page.evaluate(() => {
        const prefs = window.__prefs;
        prefs.set = (next) => {
          prefs.values = { ...prefs.values, ...next };
          prefs.events += 1;
        };
      }),
  },
  // A context is made for each showing.
  'renderer-context-per-show': {
    assertion: 'renderer.kill',
    section: 'renderer-live',
    stage: 'killed',
    after: (page) => page.evaluate(() => document.createElement('canvas').getContext('webgl2')),
  },
  // The addon's dispose() lets go of its canvas and not of its context, as addon-webgl 0.19.0 did: the page has no `WEBGL_lose_context` to give it.
  'renderer-no-release': {
    assertion: 'renderer.kill',
    section: 'renderer-live',
    stage: 'ready',
    after: (page) =>
      page.evaluate(() => {
        for (const prototype of [
          window.WebGL2RenderingContext?.prototype,
          window.WebGLRenderingContext?.prototype,
        ]) {
          if (prototype === undefined) continue;
          const getExtension = prototype.getExtension;
          prototype.getExtension = function (name) {
            return name === 'WEBGL_lose_context' ? null : getExtension.call(this, name);
          };
        }
      }),
  },
  // A third context is made after two were lost with auto.
  'renderer-not-sticky': {
    assertion: 'renderer.sticky',
    section: 'renderer-lost',
    stage: 'sticky',
    after: (page) => page.evaluate(() => document.createElement('canvas').getContext('webgl2')),
  },
};

/**
 * @param {{ check: Function, note: Function, report: { numbers: Record<string, unknown> } }} deps
 */
export function createRendererSections({ check, note, report }) {
  const sections = {};
  const perturb = async (ctx, page, stage) =>
    ctx.control?.stage === stage ? ctx.control.after?.(page, ctx.origin) : undefined;

  /** A page of the fixture against the probe's host: NOT `?renderer=dom`, so a shown terminal asks for the GPU's renderer. */
  async function open(ctx, initial = {}) {
    const { browser, origin, viewport, control } = ctx;
    const host = createHost({ ...control?.host?.options, faults: { ...control?.host?.faults } });
    const context = await browser.newContext({ viewport, locale: 'en-US', timezoneId: 'UTC' });
    const served = await serveContext(context, host);
    const close = async () => {
      host.stop();
      await served.close();
      await context.close();
    };

    try {
      await context.addInitScript(HELPERS);
      await context.addInitScript((values) => {
        window.__prefsInitial = values;
      }, initial);
      if (ctx.engine === 'chromium') await context.addInitScript(LINUX);
      const page = await context.newPage();
      await page.goto(`${origin}/shell/probes/terminal-fixture.html?host=shared&prefs=1`, {
        waitUntil: 'load',
      });
      await page.waitForSelector('[data-shell-part="window"]');
      await page.click('[data-shell-part="panelToggle"]');
      await page.waitForSelector('[data-shell-part="panelEmpty"]');
      await page.click('[data-shell-part="panelEmpty"] button');
      await page.waitForSelector('.xterm-helper-textarea', { timeout: 30_000 });
      await page.waitForFunction(
        () =>
          document.querySelector('.xterm-helper-textarea') !== null &&
          window.__gl.shown() !== undefined,
        null,
        { timeout: 30_000 },
      );
      // The first prompt is drawn once the shell has said it: by the host's log, never by time.
      await until(async () => host.log.created.length >= 1);
      await page.locator('.xterm-helper-textarea').focus();
      return { page, host, close };
    } catch (error) {
      await close().catch(() => undefined);
      throw error;
    }
  }

  /** A bounded wait for something the page or the host's log shows: the answer is whether it came. */
  async function until(done, ms = 15_000) {
    const deadline = Date.now() + ms;
    for (;;) {
      if (await done()) return true;
      if (Date.now() > deadline) return false;
      await sleep(50);
    }
  }

  /** A setting changed, and applied: two frames later the emulator has what the page read. */
  const change = async (page, values) => {
    await page.evaluate((next) => window.__prefs.set(next), values);
    await page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
    );
  };

  const frames = (page) =>
    page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
    );

  /** The panel is closed and opened `times` times: the terminal is hidden and shown. Each is a press and a count of frames. */
  async function cycle(page, times) {
    for (let turn = 0; turn < times; turn += 1) {
      await page.click('[data-shell-part="panelToggle"]');
      await frames(page);
      await page.click('[data-shell-part="panelToggle"]');
      await page.waitForFunction(() => window.__gl.shown() !== undefined, null, {
        timeout: 10_000,
      });
      await frames(page);
    }
  }

  const state = (page) =>
    page.evaluate(() => ({
      made: window.__gl.made,
      live: window.__gl.live(),
      unreleased: window.__gl.unreleased(),
      text: window.__gl.rowsAreText(),
      supported: window.__gl.supported(),
    }));

  /** The number of contexts the page made, once it has settled (the same twice, 10 frames apart): the addon is made in a task after the screen was shown. */
  async function settled(page) {
    let last = -1;
    for (let turn = 0; turn < 40; turn += 1) {
      for (let frame = 0; frame < 10; frame += 1) await frames(page);
      const { made } = await state(page);
      if (made === last) return made;
      last = made;
    }

    return last;
  }

  // ------------------------------------------------------------------------------------------------ renderer-off
  sections['renderer-off'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx, { gpuAcceleration: 'off' });
    const { page } = session;
    try {
      await cycle(page, 10);
      await settled(page);
      await perturb(ctx, page, 'cycled');
      const after = await state(page);
      const problems = [];
      if (after.made !== 0)
        problems.push(`${String(after.made)} WebGL contexts made with the GPU off`);
      if (!after.text)
        problems.push('the DOM renderer is not drawing the terminal: its rows are not text');
      check(
        'renderer.off',
        problems.length === 0,
        `${tag}: the GPU off from the start, ten hidings and showings: ${problems.length === 0 ? "0 WebGL contexts, the rows are text (the DOM's renderer)" : problems.join('; ')}`,
      );
      report.numbers[`renderer-off ${tag}`] = after;
    } finally {
      await session.close();
    }
  };

  // ------------------------------------------------------------------------------------------------ renderer-live
  sections['renderer-live'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx, { gpuAcceleration: 'auto' });
    const { page } = session;
    try {
      await settled(page);
      const first = await state(page);
      await perturb(ctx, page, 'ready');
      if (!first.supported) {
        note(
          `GAP renderer-live ${tag}: this engine has no WebGL, so the GPU renderer was never on and there is nothing to turn off: asserted only that none was made`,
        );
        check(
          'renderer.kill',
          first.made === 0 && first.text,
          `${tag}: no WebGL in this engine: ${first.made === 0 ? 'no context made, the DOM draws' : `${String(first.made)} contexts`}`,
        );
        check(
          'renderer.back',
          first.made === 0,
          `${tag}: no WebGL in this engine: no context made`,
        );
        return;
      }

      // With auto the shown terminal has the GPU: one context, one canvas in the page.
      const problems = [];
      if (first.made !== 1 || first.live !== 1)
        problems.push(
          `with auto and WebGL the terminal made ${String(first.made)} contexts and has ${String(first.live)} canvases, not 1 and 1`,
        );
      if (first.unreleased !== 1)
        problems.push(`with auto and WebGL ${String(first.unreleased)} contexts are held, not 1`);

      // Off, while the terminal is open: the addon is let go of at once and the DOM draws.
      await change(page, { gpuAcceleration: 'off' });
      await page
        .waitForFunction(() => window.__gl.live() === 0, null, { timeout: 10_000 })
        .catch(() => undefined);
      await perturb(ctx, page, 'killed');
      await cycle(page, 10);
      const killed = await settled(page).then(() => state(page));
      if (killed.live !== 0)
        problems.push(
          `after the kill switch ${String(killed.live)} WebGL canvases are in the page`,
        );
      if (killed.made !== first.made)
        problems.push(
          `${String(killed.made - first.made)} contexts were made after the kill switch, in ten hidings and showings`,
        );
      if (killed.unreleased !== 0)
        problems.push(
          `after the kill switch ${String(killed.unreleased)} contexts are still held by the browser: dispose() did not release the context`,
        );
      if (!killed.text)
        problems.push(
          "after the kill switch the rows are not text: the DOM's renderer does not draw",
        );

      // Back to auto while it is shown: one context again, and ten more showings make no more.
      const back = [];
      await change(page, { gpuAcceleration: 'auto' });
      await page
        .waitForFunction(() => window.__gl.live() === 1, null, { timeout: 10_000 })
        .catch(() => undefined);
      const again = await settled(page).then(() => state(page));
      if (again.live !== 1)
        back.push(`${String(again.live)} canvases after turning auto back on, not 1`);
      await cycle(page, 10);
      const flat = await settled(page).then(() => state(page));
      if (flat.made !== again.made)
        back.push(
          `${String(flat.made - again.made)} contexts were made in ten hidings and showings after turning auto back on`,
        );
      if (again.made > killed.made + 1)
        back.push(`turning auto back on made ${String(again.made - killed.made)} contexts, not 1`);
      check(
        'renderer.back',
        back.length === 0,
        `${tag}: back to auto while shown: ${back.length === 0 ? `one canvas again (${String(again.made)} contexts made in all) and ten more showings make none` : back.join('; ')}`,
      );

      // Off and on twice more: each turn off releases the context at once (addon-webgl 0.20 betas, #6069: `loseContext` on dispose), so the browser holds none after it and exactly one after the turn on, and each turn on makes one context.
      for (let turn = 1; turn <= 2; turn += 1) {
        await change(page, { gpuAcceleration: 'off' });
        await page
          .waitForFunction(() => window.__gl.live() === 0, null, { timeout: 10_000 })
          .catch(() => undefined);
        const off = await state(page);
        if (off.unreleased !== 0)
          problems.push(
            `turn ${String(turn)}: ${String(off.unreleased)} contexts held after off, not 0`,
          );
        await change(page, { gpuAcceleration: 'auto' });
        await page
          .waitForFunction(() => window.__gl.live() === 1, null, { timeout: 10_000 })
          .catch(() => undefined);
        const on = await settled(page).then(() => state(page));
        if (on.unreleased !== 1)
          problems.push(
            `turn ${String(turn)}: ${String(on.unreleased)} contexts held after on, not 1`,
          );
        if (on.made !== off.made + 1)
          problems.push(
            `turn ${String(turn)}: turning on made ${String(on.made - off.made)} contexts, not 1`,
          );
      }

      check(
        'renderer.kill',
        problems.length === 0,
        `${tag}: auto, then off while the terminal is open, then ten hidings and showings, then off and on twice more: ${problems.length === 0 ? '1 context held and 1 canvas, then 0 held, 0 canvases and no new context after each off (the context is released), 1 held and one made after each on, the rows are text' : problems.join('; ')}`,
      );
      report.numbers[`renderer-live ${tag}`] = { first, killed, again, flat };
    } finally {
      await session.close();
    }
  };

  // ------------------------------------------------------------------------------------------------ renderer-lost
  sections['renderer-lost'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx, { gpuAcceleration: 'auto' });
    const { page } = session;
    try {
      await settled(page);
      const start = await state(page);
      if (!start.supported) {
        note(`GAP renderer-lost ${tag}: this engine has no WebGL: no context can be lost`);
        check(
          'renderer.sticky',
          start.made === 0,
          `${tag}: no WebGL in this engine: no context made`,
        );
        check('renderer.on', start.made === 0, `${tag}: no WebGL in this engine: no context made`);
        return;
      }

      // The GPU resets: the context the terminal has is lost (the addon lets go of it and counts a failure), and the next showing makes a new one, which is lost too (the second failure). With auto that is the end of the GPU's renderer for
      // this terminal: the DOM's is sticky.
      const lose = async () => {
        await page.evaluate(() => window.__gl.loseAll());
        await page
          .waitForFunction(() => window.__gl.live() === 0, null, { timeout: 10_000 })
          .catch(() => undefined);
      };

      await lose();
      await cycle(page, 1);
      await settled(page);
      const second = await state(page);
      await lose();
      await cycle(page, 8);
      const sticky = await settled(page).then(() => state(page));
      await perturb(ctx, page, 'sticky');
      const after = await settled(page).then(() => state(page));
      const problems = [];
      if (second.made !== start.made + 1 || second.live !== 1)
        problems.push(
          `after the first loss the next showing made ${String(second.made - start.made)} contexts and has ${String(second.live)} canvases, not 1 and 1`,
        );
      if (sticky.made !== second.made)
        problems.push(
          `${String(sticky.made - second.made)} contexts were made after the second loss, in eight hidings and showings: the DOM's renderer is not sticky`,
        );
      if (after.made !== sticky.made)
        problems.push(
          `a context was made after the fall back was sticky (${String(sticky.made)} to ${String(after.made)})`,
        );
      if (!after.text || after.live !== 0)
        problems.push(
          `the DOM's renderer is not drawing after the fall back (text ${String(after.text)}, ${String(after.live)} canvases)`,
        );
      check(
        'renderer.sticky',
        problems.length === 0,
        `${tag}: two lost contexts, then eight hidings and showings (auto): ${problems.length === 0 ? `${String(sticky.made)} contexts made in all, none after the second loss, the DOM draws` : problems.join('; ')}`,
      );

      // On: the count starts over and a context is made at once (the terminal is shown); every loss after it is tried again at the next showing.
      const stuck = after.made;
      await change(page, { gpuAcceleration: 'on' });
      await page
        .waitForFunction((count) => window.__gl.made > count, stuck, { timeout: 10_000 })
        .catch(() => undefined);
      const turned = await settled(page).then(() => state(page));
      for (let round = 0; round < 3; round += 1) {
        await lose();
        await cycle(page, 1);
      }

      const on = await settled(page).then(() => state(page));
      const onProblems = [];
      if (turned.made !== stuck + 1 || turned.live !== 1)
        onProblems.push(
          `turned to on the terminal made ${String(turned.made - stuck)} contexts and has ${String(turned.live)} canvases, not 1 and 1`,
        );
      if (on.made !== turned.made + 3)
        onProblems.push(
          `three more losses, each followed by a showing, made ${String(on.made - turned.made)} contexts, not 3: on does not try again at every showing`,
        );
      check(
        'renderer.on',
        onProblems.length === 0,
        `${tag}: turned to on after the fall back was sticky, then three losses and showings: ${onProblems.length === 0 ? `a context at once, then one for each showing after a loss (${String(on.made)} in all), never sticky` : onProblems.join('; ')}`,
      );
      report.numbers[`renderer-lost ${tag}`] = { start, second, sticky, after, turned, on };
    } finally {
      await session.close();
    }
  };

  return sections;
}
