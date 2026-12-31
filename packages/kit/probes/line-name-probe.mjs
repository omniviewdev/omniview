// The name in the line of an object, in WebKit and Chromium: names of 2 to 60 letters, with the commands and the sections that kinds of objects have, in a line 360 to 1440 px wide (a window of 700 to 1440 px, also at 125 %).
//
//   pnpm --filter @omniviewdev/kit run build && node packages/kit/probes/line-name-probe.mjs      (EDITOR_KIT_DIST=<dir> for another build of the kit)
//
//   gone    the name is drawn: all of it, or 80 px at least
//   first   a name that is as short as those 80 px or shorter is whole: the tabs fold before it is cut
//   hole    the name's place is not wider than the name while something beside it gives way
//   over    what stands in the line is not wider than the line
//
// NEGATIVE_CONTROL=gone (the name gives way to nothing) or hole (its place is as wide for a short name) plants one fault: exit 0 when it is seen and the clean line is silent. SHOTS=<dir> saves the line of each name at each width.
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { ENGINES, awaitFonts, launch, settle } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/line-name-fixture.html';
const WIDTHS = Array.from({ length: 55 }, (_, at) => 360 + 20 * at);
const LEAST = 80;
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
].map(([name, primary, sections, facts]) => ({
  name,
  primary,
  sections,
  facts: ['Deployment', 'storefront', '12m'].slice(0, facts),
}));
const CONTROL = process.env.NEGATIVE_CONTROL ?? '';
const CONTROLS = {
  gone: { says: /^(gone|first) /, css: 'h1 { min-width: 0 !important; }' },
  hole: { says: /^(hole|over) /, css: 'h1 { min-width: 20ch !important; }' },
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
            await page.evaluate((given) => window.lineProbe.show(given), one);
            await awaitFonts(page);
            for (const width of CONTROL === '' ? WIDTHS : [600, 700]) {
              await page.setViewportSize({ width, height: 200 });
              await settle(page);
              const { whole, drawn, over, wraps, folded } = await read(page);
              const where = `${one.name} (${one.primary}) at ${width} px`;
              const px = `${drawn.toFixed(1)} of ${whole.toFixed(1)} px`;
              if (drawn < Math.min(whole, LEAST) - 0.5)
                found.push(`${whole <= LEAST ? 'first' : 'gone'} ${where}: ${px}`);
              // Under the name the tabs leave it the rest of its line.
              if (!wraps && folded && drawn > whole + 1) found.push(`hole ${where}: ${px}`);
              if (over > 0.5) found.push(`over ${where}: ${over.toFixed(1)} px past the end`);
              if (process.env.SHOTS && css === '') {
                mkdirSync(process.env.SHOTS, { recursive: true });
                await page.screenshot({
                  path: path.join(process.env.SHOTS, `${engine}-${one.name}-${width}.png`),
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
