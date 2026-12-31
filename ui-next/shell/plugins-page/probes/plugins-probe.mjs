// Probes the Plugins page (PL1) in WebKit and Chromium at 1440 x 900 and 1280 x 800 (decision A15), on the fixture (fixture.tsx: the product's own `Shell` and `PluginHost` with the real tab model, palette and plugin store, and
// `createPluginsPage` registered over a fake host; the page is opened the way a person opens it, with the palette's command "Plugins", or by the address `#/host/plugins`), with the six neutral plugins of world.mjs, in the scenes running,
// failed, disabled, starting, empty, uninstall and busy.
//
//   env -i PATH="$PATH" HOME="$HOME" FONT_DELAY_MS=40 node ui-next/shell/plugins-page/probes/plugins-probe.mjs      builds the fixture twice (production, and React's development build for the counts of commits), serves it, probes it:
//                                                                                                                  about 3 minutes for both engines at both viewports at a load of 10 to 20 (the last lines say the seconds of each section)
//   node ui-next/shell/probes/plugins-page-perf-probe.mjs                                                          the `perf` section on its own, as a probe of its own: CI runs the two as separate units through the wrappers in ui-next/shell/probes (scripts/ci/probe-units/plugins-page.mjs)
//
//   FIXTURE_DIST=<dir> FIXTURE_DIST_DEV=<dir>   probe existing builds of the fixture      BUILD_CACHE=<dir>   build once into <dir>/plugins-page-fixture/<mode> and read it afterwards (the shard runner gives every process of a shard the same one: one build for a shard, a run for each unit and control)
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   (defaults: both of each; `perf` runs at the first viewport only)      SECTIONS=tokens,a11y,keyboard,perf   (default: all; PARTS=mount,event,open,idle narrows `perf`)
//   REPORT=<file>   the full report as JSON      SHOTS=<dir>   a picture of the running, failed, disabled and uninstall scenes (WebKit, void, 1440 x 900: plugins-<scene>-webkit-void-1440x900.png)      READINGS=1   keeps our reading of each scene in the report
//   NEGATIVE_CONTROL=<name>   perturb ONE thing in the page or in the measurement (PERTURBATIONS, below; `CONTROLS=1` lists them) and exit 0 when the assertion the control is named for, and no other, failed (Chromium at 1440 x 900)
//   ASSERTION_OFF=<regex>     drops the failures whose line matches, as if the assertion that says them were not there: it must be the pattern of the active control's own assertion (printed with the control's result), and the control
//                             must then print NOT DETECTED with no other failure: the same fault passes undetected when its assertion is removed (rule 28)
//
// The machine: the one-minute load average is read first (`uptime`) and the run WAITS, re-reading every minute, while it is above 30 (a timing taken under load proves a budget neither held nor missed, rule 27); the uptime
// at the start and at the end of the run is printed and goes to the report.
//
// What each assertion says (the name starts each line of a failure: `<assertion> <engine> <viewport> <scene>: <what>`):
//
//   tokens            the page writes no colour of its own: every colour a part paints in void (text, glyph, fill, edge, ring; ~100 a scene, six scenes) is the value of a token of the kit's colour table, and in a light theme it is that token's light value
//   a11y              axe-core on the page in the scenes running, failed, disabled, starting, empty and busy, on the open More menu, and on the page and the confirm with the Uninstall confirm open: no violation
//   keyboard.*        real key presses, from the palette's command: .stop Tab reaches the list as ONE stop, the selected row; .order the detail's Reload and More buttons follow it; .free the next Tab leaves the page and Shift+Tab comes back through the same stops;
//                     .arrows ArrowDown, ArrowUp, Home and End move the focus and select nothing; .choose Enter and Space choose a row; .menu Enter on More opens its menu on Disable, Escape closes it and gives the focus back; .progress Enter on
//                     Reload shows the progress with the focus, and when the work ends the focus is on a button of the cluster; .confirm the confirm opens on Cancel, Tab never reaches the page behind it, Escape closes it and the focus is back on
//                     the More button that opened it
//   readme.jump       in the section `keyboard`: a README of 250 KB, of which only what is near the view is mounted, stays where a far jump brings it (WebKit once laid the page out without the new part and went back), and has its end at the end
//   readme.key        End and Home reach their end in it, and give way to the wheel
//   perf.*            plugins-perf.mjs, with TWO HUNDRED plugins, at the first viewport of the run, EVERY ASSERTION A COUNT (none depends on how fast the machine is: the runner is slower than a laptop, and a time asserted on it failed three pull requests;
//                     production build for the animation frames, development build for the commits): .mount the list mounts in ONE commit (the page's profiler), its rows in ONE batch of DOM changes; .event a state event for one plugin renders ONE row in
//                     ONE commit and changes no node outside that row (and for the plugin on screen its row and the detail only); .open the command to the list: the first commit after it has every row, the list is in the document by the first animation-frame
//                     callback at the median and by the second at the latest, and its rows reach the document in ONE batch (the milliseconds, p50 and p95, are printed and held only against 400 ms, a catastrophe: 13 times a laptop's); .idle no commit, timer,
//                     frame or DOM change in 3 s after the page settled (and in Chromium no layout and no style recalculation)
//
// Exit code 1 when an assertion fails. The negative controls (rule 28) are in PERTURBATIONS below, with how to run one and the proof that each depends on its assertion. The waits end when their condition holds and are bounded (WAIT, 30 s) only against a page that
// never gets there: no assertion of this probe is the time a wait took.
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sharedBuild } from '../../../../packages/kit/probes/build-cache.mjs';
import {
  ENGINES,
  launch,
  normalizeFont,
  settle,
} from '../../../../packages/kit/probes/probe-lib.mjs';
import { AXE, NATIVE_VIEWPORTS, open, serveFixtures, sleep } from '../../probes/harness.mjs';
import { SELECTED, WORLD } from './world.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../../..');
const SECTION_NAMES = ['tokens', 'a11y', 'keyboard', 'perf'];
const MAX_LOAD = 30;
/** The longest a wait for a condition may take: a bound against a page that never gets there. Nothing is judged by how long a wait took (a time asserted on the runner is a flake), and a wait ends the moment its condition holds. */
const WAIT = 30_000;

// ---------------------------------------------------------------------------------------------------------------------------
// The machine, then what is asked for.
const uptime = () => execFileSync('uptime', { encoding: 'utf8' }).trim();
const load1 = (text) => Number(/load averages?:\s*([\d.]+)/.exec(text)?.[1] ?? 0);
const uptimeAtStart = uptime();
// On a machine other agents share, the run waits for it to be quiet (rule 27: a timing taken under load proves a budget neither held nor missed). On the runner (GITHUB_ACTIONS) the load is the machine's own and nothing here is a time (every assertion
// is a count), so nothing waits there: a wait would only hold a shard, up to an hour.
for (
  let waited = 0;
  process.env.GITHUB_ACTIONS !== 'true' && load1(uptime()) > MAX_LOAD;
  waited += 1
) {
  if (waited >= 60)
    throw new Error(
      `the one-minute load average stayed above ${MAX_LOAD} for an hour: no measurement was taken (${uptime()})`,
    );
  console.log(`load average ${load1(uptime())} is above ${MAX_LOAD}: waiting a minute`);
  await sleep(60_000);
}
console.log(`uptime: ${uptime()}`);

const names = (key, all) =>
  process.env[key] === undefined || process.env[key] === '' ? all : process.env[key].split(',');
for (const [key, list, known] of [
  ['ENGINES', names('ENGINES', []), Object.keys(ENGINES)],
  ['VIEWPORTS', names('VIEWPORTS', []), Object.keys(NATIVE_VIEWPORTS)],
  ['SECTIONS', names('SECTIONS', []), SECTION_NAMES],
]) {
  const unknown = list.filter((name) => !known.includes(name));
  if (unknown.length > 0)
    throw new Error(`${key} names ${unknown.join(', ')}, which is not one of ${known.join(', ')}`);
}
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const engineNames = names('ENGINES', CONTROL === '' ? Object.keys(ENGINES) : ['chromium']);
const viewportNames = names(
  'VIEWPORTS',
  CONTROL === '' ? Object.keys(NATIVE_VIEWPORTS) : ['1440x900'],
);
const SHOTS = process.env.SHOTS;
if (SHOTS) mkdirSync(SHOTS, { recursive: true });

// ---------------------------------------------------------------------------------------------------------------------------
// The failures, by assertion: `fail` records what must hold (never thrown), `check` counts what was looked at, so that a summary can say how many things each assertion saw.
const failures = [];
const seen = new Map();
const worst = new Map();
const OFF =
  process.env.ASSERTION_OFF === undefined || process.env.ASSERTION_OFF === ''
    ? undefined
    : new RegExp(process.env.ASSERTION_OFF);
const fail = (assertion, where, what) => {
  const line = `${assertion} ${where}: ${what}`;
  if (OFF === undefined || !OFF.test(line)) failures.push(line);
};
const count = (assertion) => seen.set(assertion, (seen.get(assertion) ?? 0) + 1);
const round = (value) => Math.round(value * 100) / 100;

// ---------------------------------------------------------------------------------------------------------------------------
// Building and serving the fixture: the repository's own Vite configuration, so it is compiled and styled as the channel's build is (the React Compiler, CSS Modules, the cascade layers). `production` is what every time is read from;
// `development` is React's development build, in which a Profiler calls `onRender` (it does not in a production build) and the counts of commits are read.
const BUILD = `
import path from 'node:path';
import { build, loadConfigFromFile, mergeConfig } from 'vite';
const [repo, input, outDir, mode] = process.argv.slice(1);
const loaded = await loadConfigFromFile({ command: 'build', mode }, path.join(repo, 'vite.config.ts'));
if (loaded === null) throw new Error('vite.config.ts not found');
await build(mergeConfig(loaded.config, { configFile: false, logLevel: 'warn', mode, build: { outDir, emptyOutDir: true, ...(mode === 'development' ? { minify: false } : {}), rollupOptions: { input: [input] } } }));
`;

function buildFixture(mode) {
  const existing = mode === 'development' ? process.env.FIXTURE_DIST_DEV : process.env.FIXTURE_DIST;
  if (existing !== undefined && existing !== '') return existing;
  // React's development build is chosen by NODE_ENV, which `vite build` sets to production unless it is set. The build never sees the control the process runs.
  return sharedBuild({
    kind: 'plugins-page-fixture',
    mode,
    build: (out, env) =>
      execFileSync(
        process.execPath,
        ['--input-type=module', '-e', BUILD, repo, path.join(here, 'fixture.html'), out, mode],
        { cwd: repo, env: { ...env, NODE_ENV: mode }, stdio: 'pipe' },
      ),
  });
}

const fixtureUrl = (origin, query = '', hash = '#/host/plugins') =>
  `${origin}/shell/plugins-page/probes/fixture.html${query === '' ? '' : `?${query}`}${hash}`;

// ---------------------------------------------------------------------------------------------------------------------------
// Page side. Every function below is serialized into the page: it is self-contained and reads only its argument.

const BOX = ['background-color', 'border', 'border-radius', 'box-shadow', 'outline'];
const TYPE = [
  'font-family',
  'font-size',
  'font-weight',
  'line-height',
  'letter-spacing',
  'color',
  'text-overflow',
  'white-space',
];
// The count footer's own box: the kit's `CollectionFooter` holds the mock's 33 px (geometry.list compares its rectangle and where its text stands) with a minimum height and 4 px of padding where the mock has 8, and says `white-space: nowrap` on its box
// where the mock's box does not; its type and its top edge are the mock's and are compared.
const FOOT = [...TYPE.filter((prop) => prop !== 'white-space'), 'border'];

/**
 * Reads every role of `spec`: the rectangle [x, y, w, h] in viewport px (0.01), the extent of the laid-out words (`ink`), the words (`text`) and the paint (the computed style of the properties asked for, a default left out, as the
 * mock's recording leaves it out). A role is `{ key, selector, which?: 'first' | 'all', within?: <the key of another role>, limit?, ink?: true | 'last-text', text?, clip?, paint?: [css properties] }`: `within` reads the selector inside
 * each element of the other role (one entry for each, null where the element has none), `all` reads every match (at most `limit`). A part that is not laid out is null.
 */

// ---------------------------------------------------------------------------------------------------------------------------
// The scenes, driven the way a person drives them (a click on a row, the More menu, the Reload button). Each scene is read in a fresh page.
const ROW = (id) => `[data-pl-part="row"][data-pl-id="${id}"]`;
const settleFrames = (page) =>
  page.evaluate(
    () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
  );
/** Waits for a condition in the page and says whether it came in time: false when it did not, and the check that follows says what is wrong, where a timeout's stack would not. A wait ends the moment its condition holds; its bound is only against a page that never gets there. */
const until = (page, condition, arg, timeout = 5000) =>
  page.waitForFunction(condition, arg, { timeout }).then(
    () => true,
    () => false,
  );

/** The window has drawn the six plugins in the states of world.mjs (the crash of `gamma` reaches the window after its interface loaded), or the empty list. */
const drawn = (page, empty) =>
  empty
    ? page.waitForSelector('[data-pl-part="list-empty"]', { timeout: WAIT })
    : page.waitForFunction(
        () => {
          const state = (id) =>
            document
              .querySelector(`[data-pl-part="row"][data-pl-id="${id}"]`)
              ?.getAttribute('data-pl-state');
          return (
            state('alpha') === 'running' &&
            state('gamma') === 'failed' &&
            state('delta') === 'disabled' &&
            state('epsilon') === 'starting' &&
            document.querySelector('[data-pl-part="list-foot"]') !== null
          );
        },
        null,
        { timeout: WAIT },
      );

async function openUninstall(page) {
  await page.locator('[data-pl-part="head-more"]').click();
  await page.getByRole('menuitem', { name: /^Uninstall/ }).click();
  await page.waitForSelector('[data-pl-part="confirm"][open]');
}

const SCENES = {
  running: async () => undefined,
  failed: async (page) => page.locator(ROW('gamma')).click(),
  disabled: async (page) => page.locator(ROW('delta')).click(),
  starting: async (page) => page.locator(ROW('epsilon')).click(),
  empty: async () => undefined,
  uninstall: async (page) => openUninstall(page),
  busy: async (page) => {
    // The host keeps the reload until the probe lets it go, so the page is in its work in progress for as long as it is looked at.
    await page.evaluate(() => window.__world.hold('reload'));
    await page.locator('[data-pl-part="slot-secondary"] > button').click();
    await page.waitForSelector('[data-pl-part="head-progress"]');
  },
  rowStates: async () => undefined,
};

/** A fresh page on the fixture in a scene: the font normalised, the scene driven, the pointer put away, the animations at their first frame. */
async function scenePage(browser, origin, viewport, scene) {
  const opened = await open(
    browser,
    fixtureUrl(origin, scene === 'empty' ? 'count=0' : ''),
    viewport,
    { waitFor: '[data-pl-page]' },
  );
  await drawn(opened.page, scene === 'empty');
  await normalizeFont(opened.page, { rootVar: '--ov-font-ui' });
  await SCENES[scene](opened.page);
  await opened.page.mouse.move(1, 1);
  await opened.page.evaluate(() => {
    for (const animation of document.getAnimations()) {
      animation.pause();
      animation.currentTime = 0;
    }
  });
  await settleFrames(opened.page);
  await sleep(150);
  return opened;
}

// The states of a row, driven as the mock's were: a row at rest, under the pointer, with the keyboard's focus (Tab into the list, one arrow to the row), the selected row at rest and under the pointer.
const TAB = (engine) => (engine === 'webkit' && process.platform === 'darwin' ? 'Alt+Tab' : 'Tab');

// ---------------------------------------------------------------------------------------------------------------------------
// The negative controls are made right before a scene is read, in the page. See PERTURBATIONS (further down).
const report = { tokens: {}, a11y: {}, keyboard: {}, perf: {}, notes: [], seconds: {} };

// ---------------------------------------------------------------------------------------------------------------------------
// tokens: the page writes no colour of its own. In void every colour a part of the page paints (its text and glyphs, its fills, its edges, its rings, every element under the page and under the confirm) is the value of some token of the kit
// where the part stands (a ground gives its names values of its own); in a light theme it must paint what that token is THERE. A part whose void colour is the value of two tokens (the island and the dialog are one grey in void) may paint
// either of them in the light theme. The one composite is the tile's fill (24% of its hue, over whatever it stands on), compared with the same rule read from the tokens in each theme (`tileFill`). The theme is flipped with the root attribute, as the kit's
// own probes do: nothing re-renders, so a colour that follows the theme follows it by the cascade alone.
// Every name the kit's two stylesheets give a value: a ground (`data-ov-area`) and what is chosen have fills and inks that are no role of the table. A name that is no colour is left out where it is read.
const COLOUR_TOKENS = [
  ...new Set(
    ['generated/tokens.css', 'styles/base.css'].flatMap((file) =>
      [
        ...readFileSync(path.join(repo, 'packages/kit/src', file), 'utf8').matchAll(
          /^\s*(--ov-[a-z0-9-]+):/gm,
        ),
      ].map(([, name]) => name),
    ),
  ),
];
if (COLOUR_TOKENS.length < 70)
  throw new Error(
    `the names of the kit's stylesheets could not be read (${String(COLOUR_TOKENS.length)} found)`,
  );

/** Page side: every colour a laid-out element of the page (and of the confirm) paints: its text colour where it has text or is a glyph, its fill, each edge that is drawn, its ring. With each, the
 *  tokens as they are at the part and around it (`places`, into `at`): a part is painted with the names it has, and one that is a ground gives them values of its own. A name that is no colour reads back as the scratch element's own `rgb(1, 2, 3)`. */
function colours(tokenNames) {
  const out = [];
  const at = [];
  const known = new Map();
  const placeOf = (el) => {
    const cs = getComputedStyle(el);
    const values = tokenNames.map((token) => cs.getPropertyValue(token)).join('|');
    let place = known.get(values);
    if (place === undefined) {
      const wrap = document.createElement('i');
      wrap.style.cssText = 'position:fixed;visibility:hidden;color:rgb(1, 2, 3)';
      const samples = tokenNames.map((token) => {
        const sample = document.createElement('i');
        sample.style.cssText = `transition:none;color:var(${token})`;
        return sample;
      });
      wrap.append(...samples);
      el.append(wrap);
      const got = samples.map((sample) => getComputedStyle(sample).color);
      wrap.remove();
      place = at.push(got.map((value) => (value === 'rgb(1, 2, 3)' ? null : value))) - 1;
      known.set(values, place);
    }

    return place;
  };
  const name = (el) => {
    const part = el.getAttribute('data-pl-part');
    if (part !== null) return part;
    const own =
      typeof el.className === 'string'
        ? el.className.split(' ')[0].replace(/^_?([A-Za-z]+)_[A-Za-z0-9]+_\d+$/, '$1')
        : '';
    return `${el.tagName.toLowerCase()}${own === '' ? '' : `.${own}`}`;
  };
  for (const el of document.querySelectorAll(
    '[data-pl-page], [data-pl-page] *, [data-pl-part="confirm"] *',
  )) {
    if (el.getClientRects().length === 0) continue;
    const cs = getComputedStyle(el);
    const tile = el.matches(
      '[data-pl-part="row-tile"] > [data-ov-face], [data-pl-part="head-tile"] > * > [data-ov-face]',
    );
    // The rule of a tile's fill, with the hue as it is where the tile stands: a chosen row gives every hue its own ink.
    const tileFill = (face) => {
      const tone = face.parentElement.getAttribute('data-ov-tone');
      const hue = tone === 'neutral' ? 'var(--ov-fg-muted)' : `var(--ov-brand-${tone})`;
      const probe = document.createElement('span');
      probe.style.backgroundColor = `color-mix(in srgb, ${hue} 24%, transparent)`;
      face.parentElement.append(probe);
      const fill = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return fill;
    };
    // A transparent edge (the ghost buttons' 1 px) paints nothing and is no colour.
    const add = (prop, value) => {
      if (value !== 'rgba(0, 0, 0, 0)')
        out.push({
          places: [placeOf(el), placeOf(el.parentElement ?? el)],
          part: name(el),
          prop,
          value,
          tile,
          wanted: tile && prop === 'background-color' ? tileFill(el) : undefined,
          accent: tile
            ? el.parentElement.getAttribute('data-ov-tone') === 'neutral'
              ? ''
              : el.parentElement.getAttribute('data-ov-tone')
            : '',
        });
    };
    const text =
      el instanceof SVGElement ||
      [...el.childNodes].some((node) => node.nodeType === 3 && node.textContent.trim() !== '');
    if (text) add('color', cs.color);
    if (cs.backgroundColor !== 'rgba(0, 0, 0, 0)') add('background-color', cs.backgroundColor);
    for (const side of ['top', 'right', 'bottom', 'left']) {
      if (
        cs.getPropertyValue(`border-${side}-style`) !== 'none' &&
        cs.getPropertyValue(`border-${side}-width`) !== '0px'
      )
        add(`border-${side}-color`, cs.getPropertyValue(`border-${side}-color`));
    }

    if (cs.outlineStyle !== 'none' && cs.outlineWidth !== '0px')
      add('outline-color', cs.outlineColor);
  }

  return { paints: out, at };
}

async function tokensSection(browser, engine, viewportName, viewport, origin, perturb) {
  const A = 'tokens';
  const scenes = ['running', 'failed', 'disabled', 'starting', 'busy', 'uninstall'].filter(
    (scene) => perturb?.scenes === undefined || perturb.scenes.includes(scene),
  );
  for (const scene of scenes) {
    const where = `${engine} ${viewportName} ${scene}`;
    const opened = await scenePage(browser, origin, viewport, scene);
    const { page } = opened;
    const { paints: inVoid, at: tokensVoid } = await page.evaluate(colours, COLOUR_TOKENS);
    await page.evaluate(() => document.documentElement.setAttribute('data-ov-theme', 'light'));
    await settleFrames(page);
    // A control pins a colour of the page after the theme was flipped, as a part that paints a colour of its own does.
    if (perturb?.cssLight !== undefined) await page.addStyleTag({ content: perturb.cssLight });
    await settleFrames(page);
    const { paints: inLight, at: tokensLight } = await page.evaluate(colours, COLOUR_TOKENS);
    count(A);
    const resolved = (tokensVoid[0] ?? []).filter((value) => value !== null).length;
    if (resolved < 70)
      fail(
        A,
        where,
        `only ${String(resolved)} of the kit's ${String(COLOUR_TOKENS.length)} colour tokens resolve to a colour: the page's theme is not what it should be`,
      );
    if (
      inVoid.length !== inLight.length ||
      inVoid.some(
        (paint, index) => paint.part !== inLight[index].part || paint.prop !== inLight[index].prop,
      )
    ) {
      fail(
        A,
        where,
        'the page changed shape when the theme changed: the colours of the two themes are not of the same parts',
      );
      await opened.context.close();
      continue;
    }

    let changed = 0;
    inVoid.forEach((paint, index) => {
      const now = inLight[index].value;
      count(A);
      if (paint.tile && paint.prop === 'background-color') {
        // The tile's fill: the mock's rule over the tokens, in each theme.
        const [wantVoid, wantLight] = [paint.wanted, inLight[index].wanted];
        if (paint.value !== wantVoid || now !== wantLight)
          fail(
            A,
            where,
            `${paint.part} ${paint.prop}: the tile's fill is ${paint.value} in void (the rule over the tokens gives ${wantVoid}) and ${now} in the light theme (wanted ${wantLight})`,
          );
        if (wantVoid !== wantLight) changed += 1;
        return;
      }

      // Each token that is the part's colour in void, with what it is in the light theme, in the same place.
      const same = paint.places.flatMap((place, side) =>
        COLOUR_TOKENS.flatMap((token, k) =>
          tokensVoid[place][k] === paint.value
            ? [[token, tokensLight[inLight[index].places[side]][k]]]
            : [],
        ),
      );
      if (same.length === 0) {
        fail(
          A,
          where,
          `${paint.part} ${paint.prop}: paints ${paint.value} in void, which is the value of no token of the kit there: a colour of its own`,
        );
      } else if (!same.some(([, light]) => light === now)) {
        fail(
          A,
          where,
          `${paint.part} ${paint.prop}: ${paint.value} in void is ${same.map(([token]) => token).join(' or ')}; in the light theme it paints ${now}, not ${[...new Set(same.map(([, light]) => light))].join(' or ')}`,
        );
      } else if (now !== paint.value) {
        changed += 1;
      }
    });
    count(A);
    if (changed < 10)
      fail(
        A,
        where,
        `only ${String(changed)} of the ${String(inVoid.length)} colours the page paints changed with the theme: the flip did not reach the page`,
      );
    report.tokens[where] = { colours: inVoid.length, changed };
    for (const error of opened.errors) fail('page.error', where, error);
    await opened.context.close();
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
// a11y: axe-core on the page in each scene, and on the Uninstall confirm and on the More menu (the closed window has findings of the shell's own, which are its probes': the page is what is read here).
async function axeOf(page, axe, within) {
  if (!(await page.evaluate(() => window.axe !== undefined)))
    await page.addScriptTag({ content: axe });
  return page.evaluate(async (selector) => {
    const root = document.querySelector(selector);
    if (root === null) return null;
    const result = await window.axe.run(root, { resultTypes: ['violations'] });
    return result.violations.map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      nodes: violation.nodes.length,
      first: violation.nodes[0]?.html.slice(0, 140),
    }));
  }, within);
}

async function a11ySection(browser, engine, viewportName, viewport, origin, axe, perturb) {
  const A = 'a11y';
  const found = {};
  const scenes = [
    'running',
    'failed',
    'disabled',
    'starting',
    'empty',
    'busy',
    'uninstall',
    'menu',
  ].filter((scene) => perturb?.scenes === undefined || perturb.scenes.includes(scene));
  for (const scene of scenes) {
    const where = `${engine} ${viewportName} ${scene}`;
    const opened =
      scene === 'menu'
        ? await scenePage(browser, origin, viewport, 'running')
        : await scenePage(browser, origin, viewport, scene);
    const { page } = opened;
    if (scene === 'menu') {
      await page.locator('[data-pl-part="head-more"]').click();
      await page.waitForSelector('[role="menu"]');
      await settle(page);
    }

    if (perturb?.page !== undefined) await page.evaluate(perturb.page);
    for (const within of scene === 'uninstall'
      ? ['[data-pl-page]', '[data-pl-part="confirm"]']
      : scene === 'menu'
        ? ['[role="menu"]']
        : ['[data-pl-page]']) {
      const violations = await axeOf(page, axe, within);
      count(A);
      if (violations === null) {
        fail(A, where, `${within} is not on the page: nothing was read`);
        continue;
      }

      found[`${where} ${within}`] = violations;
      for (const violation of violations)
        fail(
          A,
          where,
          `${violation.id} (${violation.impact}, ${String(violation.nodes)}) in ${within}: ${violation.first}`,
        );
    }

    for (const error of opened.errors) fail('page.error', where, error);
    await opened.context.close();
  }

  report.a11y[`${engine} ${viewportName}`] = found;
}

// ---------------------------------------------------------------------------------------------------------------------------
// keyboard, with real key presses, from the palette's command to the confirm. The page is opened the way a person opens it; Tab starts at the tab on screen and goes on through the window.
async function keyboardSection(browser, engine, viewportName, viewport, origin, perturb) {
  const where = `${engine} ${viewportName}`;
  const next = TAB(engine);
  const back = next === 'Alt+Tab' ? 'Alt+Shift+Tab' : 'Shift+Tab';
  const opened = await open(browser, fixtureUrl(origin, '', ''), viewport, {
    waitFor: '[data-shell-part="window"]',
  });
  const { page } = opened;
  const focused = () =>
    page.evaluate(() => {
      const el = document.activeElement;
      return el === null
        ? null
        : {
            tag: el.tagName,
            part: el.getAttribute('data-pl-part'),
            id: el.getAttribute('data-pl-id'),
            role: el.getAttribute('role'),
            text: (el.textContent ?? '').trim().slice(0, 30),
            inPage: el.closest('[data-pl-page]') !== null,
            inList: el.closest('[data-pl-part="list"]') !== null,
            inDialog: el.closest('dialog') !== null,
            current: el.getAttribute('aria-current'),
          };
    });
  const selected = () =>
    page.evaluate(
      () =>
        document
          .querySelector('[data-pl-part="row"][aria-current="true"]')
          ?.getAttribute('data-pl-id') ?? null,
    );
  const title = () =>
    page.evaluate(() => document.querySelector('[data-pl-part="head-title"]')?.textContent ?? null);
  const check = (assertion, ok, what) => {
    count(assertion);
    if (!ok) fail(assertion, where, what);
  };

  // The command: the chord, the word, Enter.
  const chord = (await page.evaluate(() => /mac/i.test(navigator.platform)))
    ? 'Meta+k'
    : 'Control+k';
  await page.keyboard.press(chord);
  await page.waitForSelector('dialog[open]');
  await page.keyboard.type('Plugins', { delay: 15 });
  await page.waitForFunction(() =>
    [...document.querySelectorAll('dialog [role=option]')].some((row) =>
      (row.getAttribute('aria-label') ?? '').startsWith('Command: Plugins'),
    ),
  );
  await page.keyboard.press('Enter');
  await drawn(page, false);
  await sleep(300);
  if (perturb?.page !== undefined) await page.evaluate(perturb.page);

  // Start on the shell tab and follow the sidebar controls, selected row and detail.
  await page.evaluate(() => document.querySelector('[data-shell-part="tab"] [role="tab"]').focus());
  const stops = [];
  for (let press = 0; press < 18; press += 1) {
    await page.keyboard.press(next);
    stops.push(await focused());
    if (!stops.at(-1)?.inPage && stops.some((stop) => stop?.inPage)) break;
  }

  const inPage = stops.filter((stop) => stop?.inPage);
  const stopsInList = inPage.filter((stop) => stop.inList);
  const [source, search, filter, row] = stopsInList;
  check(
    'keyboard.stop',
    stopsInList.length === 4 &&
      source?.role === 'radio' &&
      search?.tag === 'INPUT' &&
      filter?.text === 'Filter' &&
      row?.part === 'row' &&
      row.current === 'true',
    `Tab reached ${JSON.stringify(stopsInList.map((stop) => stop.id ?? stop.text))}, wanted the source switch, search, toolbar and selected row`,
  );
  const rowAt = stops.findIndex((stop) => stop?.part === 'row');
  const controls = inPage
    .filter((stop) => !stop.inList)
    .map((stop) => stop.role ?? stop.part ?? stop.text);
  check(
    'keyboard.order',
    JSON.stringify(controls) ===
      JSON.stringify(['Open', 'Reload', 'head-more', 'tab', 'tabpanel']) &&
      rowAt >= 0 &&
      rowAt < stops.findIndex((stop) => stop?.inPage && !stop.inList),
    `the detail’s stops after the selected row are ${JSON.stringify(controls)}`,
  );
  const last = stops.reduce((at, stop, index) => (stop?.inPage ? index : at), -1);
  check(
    'keyboard.free',
    last >= 0 && last < stops.length - 1 && stops[last + 1]?.inPage === false,
    'the next Tab after the last stop of the page did not leave the page: the page holds the focus',
  );
  // And back: Shift+Tab from the More button goes to Reload, Open and then to the selected row, and leaves.
  await page.locator('[data-pl-part="head-more"]').focus();
  const reverse = [];
  for (let press = 0; press < 10; press += 1) {
    await page.keyboard.press(back);
    reverse.push(await focused());
    if (!reverse.at(-1)?.inPage) break;
  }

  // Shift+Tab from the More button: Reload first, then the list (whatever stops it has: how many is keyboard.stop's), and out of the page right after it.
  const lastInList = reverse.reduce((at, stop, index) => (stop?.inList ? index : at), -1);
  check(
    'keyboard.free',
    reverse[0]?.text === 'Reload' &&
      reverse.some((stop) => stop?.part === 'row' && stop.current === 'true') &&
      lastInList >= 0 &&
      reverse[lastInList + 1]?.inPage === false,
    `Shift+Tab from the More button went ${JSON.stringify(reverse.map((stop) => stop?.part ?? stop?.text))}, wanted Reload, the list, and out of the page`,
  );

  // The arrows move the focus and select nothing; Home and End go to the ends.
  await page.locator('[data-pl-part="row"][aria-current="true"]').focus();
  for (const [key, want] of [
    ['ArrowDown', 'beta'],
    ['ArrowDown', 'delta'],
    ['ArrowUp', 'beta'],
    ['End', 'zeta'],
    ['Home', 'alpha'],
  ]) {
    await page.keyboard.press(key);
    await until(page, (id) => document.activeElement?.getAttribute('data-pl-id') === id, want);
    await settleFrames(page);
    const [at, chosen] = [await focused(), await selected()];
    check(
      'keyboard.arrows',
      at?.id === want && chosen === 'alpha',
      `${key}: the focus is on ${String(at?.id)} and ${String(chosen)} is selected, wanted the focus on ${want} and alpha still selected`,
    );
  }

  // Enter and Space choose. Each wait is for the condition (the row is the selected one) and ends the moment it holds; the frames after it give a page that selects more than it should the time to do it.
  const chosenIs = (page_, id) =>
    until(
      page_,
      (want) =>
        document
          .querySelector('[data-pl-part="row"][aria-current="true"]')
          ?.getAttribute('data-pl-id') === want,
      id,
    );
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await chosenIs(page, 'beta');
  await settleFrames(page);
  check(
    'keyboard.choose',
    (await selected()) === 'beta' &&
      (await title()) === 'Beta Registry' &&
      (await focused())?.id === 'beta',
    `Enter on the second row: ${String(await selected())} is selected, the detail says ${String(await title())}`,
  );
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Space');
  await chosenIs(page, 'delta');
  await settleFrames(page);
  check(
    'keyboard.choose',
    (await selected()) === 'delta' && (await title()) === 'Delta Vault',
    `Space on the third row: ${String(await selected())} is selected, the detail says ${String(await title())}`,
  );
  await page.keyboard.press('Home');
  await page.keyboard.press('Enter');
  await chosenIs(page, 'alpha');
  await settleFrames(page);

  // The More menu: Enter opens it with the focus on its first item, the arrows move, Escape closes it and gives the focus back to the button.
  await page.locator('[data-pl-part="head-more"]').focus();
  await page.keyboard.press('Enter');
  await until(page, () => document.activeElement?.getAttribute('role') === 'menuitem');
  const first = await focused();
  check(
    'keyboard.menu',
    first?.role === 'menuitem' && first.text === 'Disable',
    `Enter on the More button put the focus on ${JSON.stringify(first?.role ?? first?.part)} ${JSON.stringify(first?.text)}, wanted its first item, Disable`,
  );
  await page.keyboard.press('ArrowDown');
  await until(page, () => (document.activeElement?.textContent ?? '').trim() === 'Uninstall…');
  check(
    'keyboard.menu',
    (await focused())?.text === 'Uninstall…',
    'ArrowDown in the menu did not go to Uninstall',
  );
  await page.keyboard.press('Escape');
  await until(
    page,
    () =>
      document.activeElement?.getAttribute('data-pl-part') === 'head-more' &&
      document.querySelector('[role="menu"]')?.matches(':popover-open') !== true,
  );
  check(
    'keyboard.menu',
    (await focused())?.part === 'head-more' &&
      (await page.evaluate(
        () => document.querySelector('[role="menu"]')?.matches(':popover-open') !== true,
      )),
    'Escape did not close the menu and give the focus back to the More button',
  );

  // Enter on Reload: the progress takes the slot and the focus; when the work ends the focus goes back to a control of the cluster.
  await page.evaluate(() => window.__world.hold('reload'));
  await page.locator('[data-pl-part="slot-secondary"] > button').focus();
  await page.keyboard.press('Enter');
  await page.waitForSelector('[data-pl-part="head-progress"]');
  await settleFrames(page);
  const working = await focused();
  check(
    'keyboard.progress',
    working?.part === 'head-progress',
    `after Enter on Reload the focus is on ${JSON.stringify(working?.part ?? working?.text)}, wanted the progress`,
  );
  await page.evaluate(() => window.__world.release('reload'));
  await page.waitForFunction(
    () => document.querySelector('[data-pl-part="head-progress"]') === null,
    null,
    { timeout: WAIT },
  );
  await until(
    page,
    () =>
      document.activeElement?.tagName === 'BUTTON' &&
      document.activeElement.closest('[data-pl-part="head-actions"]') !== null,
  );
  const after = await page.evaluate(() => ({
    tag: document.activeElement?.tagName,
    inCluster: document.activeElement?.closest('[data-pl-part="head-actions"]') !== null,
    text: (document.activeElement?.textContent ?? '').trim(),
  }));
  check(
    'keyboard.progress',
    after.tag === 'BUTTON' && after.inCluster,
    `when the work ended the focus was on ${JSON.stringify(after)}, wanted a button of the action cluster`,
  );

  // The confirm: the menu's Uninstall opens it with the focus on Cancel; Tab stays in it; Escape closes it and the focus goes back to the button that opened the menu.
  await page.locator('[data-pl-part="head-more"]').focus();
  await page.keyboard.press('Enter');
  await until(page, () => document.activeElement?.getAttribute('role') === 'menuitem');
  await page.getByRole('menuitem', { name: 'Uninstall…' }).press('Enter', { timeout: WAIT });
  await page.waitForSelector('[data-pl-part="confirm"][open]', { timeout: WAIT });
  await settleFrames(page);
  check(
    'keyboard.confirm',
    (await focused())?.part === 'confirm-cancel',
    `the confirm opened with the focus on ${JSON.stringify((await focused())?.part ?? (await focused())?.text)}, wanted Cancel`,
  );
  check(
    'keyboard.confirm',
    await page.evaluate(() => document.querySelector('[data-pl-part="confirm"]').matches(':modal')),
    "the confirm is not the browser's modal dialog",
  );
  const inside = [];
  for (let press = 0; press < 4; press += 1) {
    await page.keyboard.press(next);
    // A modal dialog's Tab goes round its own controls and, at the end of them, through the browser's own interface (the document has no focus then: `body`): never to the page behind it.
    const stop = await focused();
    inside.push(stop?.inDialog === true || (stop?.tag === 'BODY' && stop.inPage === false));
  }

  check(
    'keyboard.confirm',
    inside.every(Boolean),
    `Tab reached the page behind the confirm (${JSON.stringify(inside)}): the page is not inert`,
  );
  await page.keyboard.press('Escape');
  await until(
    page,
    () =>
      document.querySelector('[data-pl-part="confirm"]') === null &&
      document.activeElement?.getAttribute('data-pl-part') === 'head-more',
  );
  await settleFrames(page);
  if (perturb?.afterEscape === true)
    await page.evaluate(
      () => document.activeElement instanceof HTMLElement && document.activeElement.blur(),
    );
  check(
    'keyboard.confirm',
    (await page.evaluate(() => document.querySelector('[data-pl-part="confirm"]') === null)) &&
      (await focused())?.part === 'head-more',
    `Escape: the confirm is ${(await page.evaluate(() => document.querySelector('[data-pl-part="confirm"]') === null)) ? 'closed' : 'still open'} and the focus is on ${JSON.stringify((await focused())?.part ?? (await focused())?.text)}, wanted it closed and the focus back on the More button that opened it`,
  );

  for (const error of opened.errors) fail('page.error', where, error);
  await opened.context.close();
}

/** Far jumps in a long README. The page is a size container, which is what WebKit needs to lose its place. */
async function readmeSection(browser, engine, viewportName, viewport, origin) {
  const where = `${engine} ${viewportName}`;
  const opened = await open(browser, fixtureUrl(origin, 'registry=1&readme=250'), viewport, {
    waitFor: '[data-pl-page]',
  });
  const { page } = opened;
  await page.getByRole('radio', { name: /^Registry/ }).click();
  await page.waitForSelector('[aria-label="README"] [data-ov-windowed]', { timeout: WAIT });
  await settleFrames(page);
  const jumps = await page.evaluate(async () => {
    const readme = document.querySelector('[aria-label="README"] [data-ov-windowed]');
    let scroller = readme;
    while (!/auto|scroll/.test(getComputedStyle(scroller).overflowY))
      scroller = scroller.parentElement;
    const found = [];
    for (const to of [60_000, 20_000, Infinity, 0, 40_000, Infinity]) {
      scroller.scrollTop = Math.min(to, scroller.scrollHeight);
      const went = scroller.scrollTop;
      for (let frame = 0; frame < 30; frame += 1) await new Promise(requestAnimationFrame);
      const last = readme.lastElementChild.getBoundingClientRect().bottom;
      found.push({
        to: to === Infinity ? 'the end' : to,
        went,
        at: scroller.scrollTop,
        end: scroller.scrollHeight - scroller.clientHeight,
        blank: readme.getBoundingClientRect().bottom - last,
      });
    }
    return found;
  });
  for (const { to, went, at, end, blank } of jumps) {
    count('readme.jump');
    // The heights that are read on the way move the position by a little.
    if (to === 'the end' ? end - at > 2 : Math.abs(at - went) > 1000)
      fail('readme.jump', where, `a jump to ${to} went to ${went} and is at ${at} of ${end}`);
    if (blank > 2) fail('readme.jump', where, `${blank} px without text under the README`);
  }
  // WebKit animates the way of a key, and stops when the position is corrected on it.
  const panel = page
    .getByRole('tabpanel')
    .filter({ has: page.locator('[aria-label="README"]') })
    .last();
  const left = (key) =>
    panel.evaluate((element, to) => {
      let scroller = element.querySelector('[aria-label="README"]');
      while (!/auto|scroll/.test(getComputedStyle(scroller).overflowY))
        scroller = scroller.parentElement;
      const end = scroller.scrollHeight - scroller.clientHeight;
      return Math.round(to === 'End' ? end - scroller.scrollTop : scroller.scrollTop);
    }, key);
  await panel.focus();
  for (const key of ['Home', 'End', 'Home', 'End']) {
    await page.keyboard.press(key);
    await sleep(1500);
    count('readme.key');
    const missing = await left(key);
    if (missing > 2) fail('readme.key', where, `${key} stopped ${missing} px before it`);
  }

  // A key that has nowhere to go says nothing of a later scroll by the page itself.
  await page.keyboard.press('End');
  await sleep(700);
  const moved = await panel.evaluate(async (element) => {
    let scroller = element.querySelector('[aria-label="README"]');
    while (!/auto|scroll/.test(getComputedStyle(scroller).overflowY))
      scroller = scroller.parentElement;
    scroller.scrollTop = 30_000;
    await new Promise((resolve) => setTimeout(resolve, 600));
    return scroller.scrollTop;
  });
  count('readme.key');
  if (Math.abs(moved - 30_000) > 1000)
    fail('readme.key', where, `after End at the end, a scroll to 30000 is at ${moved}`);

  // Whoever turns the wheel after that is not brought to the end after all.
  await page.keyboard.press('Home');
  await sleep(1500);
  await panel.hover();
  // The part goes the rest of the way a moment after the scrolling has stopped, and then has forgotten the key; and until the key's animation has ended, the browser takes no wheel. So the page's timers are held, and with them that
  // moment, and the wheel is turned when the position stands still, however long the animation took.
  await page.clock.install({ time: 0 });
  await page.clock.pauseAt(1000);
  // The way left to the end once it is no longer `from` and has held for half a second; `from` itself when it never changed.
  const standsStill = async (from) => {
    const late = Date.now() + WAIT;
    for (let at = from; ;) {
      await sleep(500);
      const now = await left('End');
      if ((now === at && now !== from) || Date.now() > late) return now;
      at = now;
    }
  };
  const start = await left('End');
  await page.keyboard.press('End');
  const stood = await standsStill(start);
  await page.mouse.wheel(0, -2000);
  const turned = await standsStill(stood);
  if (turned - stood < 1000)
    fail(
      'premise',
      where,
      `the wheel did not move the README: ${stood} px, then ${turned} px before the end`,
    );
  // The part's turn.
  await page.clock.runFor(1000);
  count('readme.key');
  if ((await left('End')) < 1000)
    fail('readme.key', where, 'End went on after the wheel was turned back');

  for (const error of opened.errors) fail('page.error', where, error);
  await opened.context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
// The negative controls (rule 28): each perturbs ONE thing in the page or in the measurement, and the probe must see it in the assertion the control is named for and in no other; with that assertion removed (ASSERTION_OFF=<its pattern>, which a
// run prints) the same fault must pass undetected. Run one with
//   env -i PATH="$PATH" HOME="$HOME" FONT_DELAY_MS=40 NEGATIVE_CONTROL=<name> node ui-next/shell/plugins-page/probes/plugins-probe.mjs                                   exit 0: "detected", and nothing else failed
//   env -i PATH="$PATH" HOME="$HOME" FONT_DELAY_MS=40 NEGATIVE_CONTROL=<name> ASSERTION_OFF='<the pattern printed>' node ui-next/shell/plugins-page/probes/plugins-probe.mjs   exit 1: "NOT DETECTED"
// A control of the page's boxes and paint is a stylesheet added to the page right before it is read (`css`): a transform moves one box and reflows nothing, so only the assertion that part belongs to sees it. `cssLight` is added after the
// theme was flipped (a colour of its own); `page` is a function run in the page (the keyboard's and the axe's); `afterEscape` takes the focus away when Escape has closed the confirm; the performance controls are in plugins-perf.mjs (`parts`).
// PROVEN on 2026-11-22 (Chromium, 1440 x 900, one build shared through BUILD_CACHE, load 13 to 18; each control through the shard's own run, scripts/ci/probe-shards.mjs run): each of the 24 controls below printed `detected` with a failure in its own assertion and in no other, and printed `NOT DETECTED` with 0 other failures when
// run with ASSERTION_OFF set to its pattern. They name each assertion that is not a sub-check: geometry.list, .row, .header, .slots, .lane, .card, .dialog, .empty; paint.list, .row, .header, .buttons, .lane, .card, .dialog; tokens; a11y;
// keyboard.stop, keyboard.confirm; perf.mount, .event, .open, .idle. The keyboard sub-assertions .order, .free, .arrows, .choose, .menu and .progress, and `premise`, have no control yet (`keyboard.stop` was first perturbed by giving every row
// `tabindex=0`, which the kit's roving group undoes by itself: NOT DETECTED, so the control is an extra focusable in the list).
// `perf.open` has two controls, one for each way it fails: `late-list` (the list comes in a later commit and at a later animation frame) and `slow-open` (a second burned in the keydown, held by the 400 ms catastrophe bound, the only bound in milliseconds in the file).
const PERTURBATIONS = {
  'pinned-lane': {
    sections: ['tokens'],
    scenes: ['disabled'],
    cssLight: '[data-pl-part="lane"] { background-color: rgb(35, 53, 88) !important; }',
    expected: /^tokens\b/,
  },
  'no-name': {
    sections: ['a11y'],
    scenes: ['running'],
    page: () => document.querySelector('[data-pl-part="head-more"]')?.removeAttribute('aria-label'),
    expected: /^a11y\b/,
  },
  // Every control is a Tab stop (#1979), so a button in the list is also on the way back from the More button.
  'extra-stop': {
    sections: ['keyboard'],
    page: () =>
      document
        .querySelector('[data-pl-part="list-scroll"]')
        .append(Object.assign(document.createElement('button'), { textContent: 'extra' })),
    expected: /^keyboard\.(stop|free)\b/,
  },
  'focus-lost': { sections: ['keyboard'], afterEscape: true, expected: /^keyboard\.confirm\b/ },
  // The performance controls (plugins-perf.mjs, the part each perturbs): `late-change` is a second commit after the list came in (the page's commits after the command); `second-row` is one commit that renders two rows (the rows one event changes);
  // `late-list` is a page with no seed, whose list comes when the host answers 100 ms later (the commits from the command to the list and the animation frame the list is in the document at: both of `perf.open`); `slow-open` burns a second
  // in the keydown of the command, which only the catastrophe's bound on milliseconds sees (the frames and the commits stay what they are); `idle-timer` is a timer kept while the page is on screen.
  'late-change': { sections: ['perf'], parts: ['mount'], expected: /^perf\.mount\b/ },
  'second-row': { sections: ['perf'], parts: ['event'], expected: /^perf\.event\b/ },
  'late-list': { sections: ['perf'], parts: ['open'], expected: /^perf\.open\b/ },
  'slow-open': { sections: ['perf'], parts: ['open'], expected: /^perf\.open\b/ },
  'idle-timer': { sections: ['perf'], parts: ['idle'], expected: /^perf\.idle\b/ },
};
if (CONTROL !== '' && PERTURBATIONS[CONTROL] === undefined)
  throw new Error(`NEGATIVE_CONTROL must be one of ${Object.keys(PERTURBATIONS).join(', ')}`);
// ASSERTION_OFF is for a negative control and for the one assertion that control is named for: with no control, or with a pattern that is not the control's own, it would silence a run that really fails.
if (OFF !== undefined && (CONTROL === '' || OFF.source !== PERTURBATIONS[CONTROL].expected.source))
  throw new Error(
    `ASSERTION_OFF must be the pattern of the active negative control's own assertion (NEGATIVE_CONTROL=${CONTROL === '' ? '<none>' : CONTROL}${CONTROL === '' ? '' : `, its pattern is ${PERTURBATIONS[CONTROL].expected.source}`})`,
  );
if (process.env.CONTROLS === '1') {
  for (const [name, control] of Object.entries(PERTURBATIONS))
    console.log(
      `${name.padEnd(16)} ${control.sections.join(',').padEnd(9)} ${control.expected.source}`,
    );
  process.exit(0);
}

const wants = (section) =>
  CONTROL === ''
    ? names('SECTIONS', SECTION_NAMES).includes(section)
    : PERTURBATIONS[CONTROL].sections.includes(section);

const production =
  wants('tokens') || wants('a11y') || wants('keyboard') || wants('perf')
    ? await serveFixtures(buildFixture('production'))
    : null;
// React's development build is for the counts of commits (the perf section's: its Profiler calls nothing in a production build); every time is read from the production build.
const development = wants('perf') ? await serveFixtures(buildFixture('development')) : null;
const axe = wants('a11y') ? readFileSync(AXE, 'utf8') : '';
const perturb = CONTROL === '' ? undefined : PERTURBATIONS[CONTROL];
report.sectionSeconds = {};
/** Runs one section and adds its seconds to the engine's: the shard table's units are sections. */
async function timed(engine, section, run) {
  const from = Date.now();
  await run();
  report.sectionSeconds[`${engine} ${section}`] = round(
    (report.sectionSeconds[`${engine} ${section}`] ?? 0) + (Date.now() - from) / 1000,
  );
}

const startedAt = Date.now();
for (const engine of engineNames) {
  const browser = await launch(engine);
  const engineStart = Date.now();
  for (const viewportName of viewportNames) {
    const viewport = NATIVE_VIEWPORTS[viewportName];
    if (wants('tokens'))
      await timed(engine, 'tokens', () =>
        tokensSection(browser, engine, viewportName, viewport, production.origin, perturb),
      );
    if (wants('a11y'))
      await timed(engine, 'a11y', () =>
        a11ySection(browser, engine, viewportName, viewport, production.origin, axe, perturb),
      );
    if (wants('keyboard'))
      await timed(engine, 'keyboard', () =>
        keyboardSection(browser, engine, viewportName, viewport, production.origin, perturb),
      );
    if (wants('keyboard') && CONTROL === '' && viewportName === viewportNames[0])
      await timed(engine, 'readme', () =>
        readmeSection(browser, engine, viewportName, viewport, production.origin),
      );
    // Every count of the perf section (commits, frames, batches, nodes, timers) is the same at every viewport, and its runs are the longest of the probe: it runs at the first viewport of the run (1440 x 900), once for each engine.
    if (wants('perf') && viewportName === viewportNames[0]) {
      const { perf } = await import('./plugins-perf.mjs');
      await timed(engine, 'perf', () =>
        perf({
          browser,
          engine,
          viewportName,
          viewport,
          production,
          development,
          report,
          fail,
          count,
          url: (origin, query, hash) => fixtureUrl(origin, query, hash),
          only: CONTROL === '' ? process.env.PARTS?.split(',') : perturb.parts,
          control: CONTROL,
        }),
      );
    }

    console.log(engine, viewportName, 'done');
  }

  await browser.close();
  report.seconds[engine] = Math.round((Date.now() - engineStart) / 1000);
}

production?.server.close();
development?.server.close();
const uptimeAtEnd = uptime();
console.log(
  `uptime at the start: ${uptimeAtStart}\nuptime at the end:   ${uptimeAtEnd}\nseconds: ${JSON.stringify(report.seconds)} (${Math.round((Date.now() - startedAt) / 1000)} in all); by section: ${JSON.stringify(report.sectionSeconds)}`,
);
if (process.env.REPORT)
  writeFileSync(
    process.env.REPORT,
    `${JSON.stringify({ ...report, uptimeAtStart, uptimeAtEnd }, null, 2)}\n`,
  );

console.log('\nassertion          result  checks');
for (const name of [...seen.keys()].sort()) {
  const failed = failures.filter((line) => line.startsWith(`${name} `)).length;
  console.log(
    `${name.padEnd(18)} ${failed === 0 ? 'ok    ' : 'FAIL  '} ${String(seen.get(name)).padStart(5)}${worst.has(name) ? `  (worst ${worst.get(name)} px)` : ''}${failed === 0 ? '' : `  ${failed} failure(s)`}`,
  );
}

if (CONTROL !== '') {
  const detected = failures.filter((line) => perturb.expected.test(line));
  const others = failures.filter((line) => !perturb.expected.test(line));
  console.log(
    `\nwhat the probe saw with the perturbation "${CONTROL}": ${String(failures.length)} differences\n${failures
      .slice(0, 12)
      .map((line) => `  ${line.slice(0, 260)}`)
      .join('\n')}`,
  );
  console.log(`its assertion, to remove with ASSERTION_OFF: ${perturb.expected.source}`);
  // A control trips its own assertion and no other (rule 28): a failure of another check in the run (a precondition that did not hold) fails the control, and a control that nothing sees is no detection.
  if (detected.length > 0 && others.length === 0) {
    console.log(
      `\nNEGATIVE CONTROL "${CONTROL}": detected (${String(detected.length)} differences, only in ${perturb.expected.source}, e.g. ${detected[0].slice(0, 200)})`,
    );
    process.exit(0);
  }

  console.log(
    detected.length > 0
      ? `\nNEGATIVE CONTROL "${CONTROL}": FAILED, ${String(others.length)} other failures (a control trips only its own assertion): ${others[0].slice(0, 200)}`
      : `\nNEGATIVE CONTROL "${CONTROL}": NOT DETECTED (${String(failures.length)} other failures)`,
  );
  process.exit(1);
}

if (failures.length > 0) {
  console.error(
    `\n${failures.length} failures:\n${failures.map((line) => `  ${line}`).join('\n')}`,
  );
  process.exit(1);
}

console.log('\nplugins probe: no failures');
