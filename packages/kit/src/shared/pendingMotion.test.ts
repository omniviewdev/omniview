// @vitest-environment node
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../scripts/cssRules.ts';

// The stylesheets that draw a placeholder or a pending word, as text: jsdom lays nothing out and runs no animation, so what each must say is asserted here
// and what the browser paints from it is probed in WebKit and Chromium (packages/kit/probes).
// One convention (decision D3): 250 ms of nothing, then a 150 ms fade; under reduced motion the 250 ms stays and the fade goes (a delay is not motion).
const FADE = 'reveal-fade 150ms ease-out 250ms both';
const STEP = 'reveal-step 0s linear 250ms forwards';
const NOT_REDUCED = (selector: string) => `:where(:root:not([data-ov-motion='reduced'])) ${selector}`;
const REDUCED = (selector: string) => `:where(:root[data-ov-motion='reduced']) ${selector}`;
const OS_REDUCED = (selector: string) => `:where(:root:not([data-ov-motion='normal'])) ${selector}`;

const SURFACES: ReadonlyArray<readonly [name: string, file: string, selector: string]> = [
  ['DataView skeleton', '../components/DataView/DataView.module.css', '.skeleton'],
  ['DataTable loading body', '../components/DataTable/DataTable.module.css', '.table[data-ov-loading] > tbody'],
  ['LoadingRegion', '../components/LoadingRegion/LoadingRegion.module.css', '.root'],
  ['TimelineList skeleton', '../components/TimelineList/TimelineList.module.css', '.skeleton'],
  ['DiffView skeleton', '../components/DiffView/DiffView.module.css', '.skeleton'],
  ['Pending', '../components/Pending/Pending.module.css', '.root'],
];

async function load(file: string): Promise<string> {
  return readFile(path.join(import.meta.dirname, file), 'utf8');
}

/** The steps of a `@keyframes` rule, by their selector (`from`, `to`), as property-to-value records. */
function keyframes(css: string, name: string): Record<string, Record<string, string>> {
  const steps: Record<string, Record<string, string>> = {};
  postcss.parse(css).walkAtRules('keyframes', (rule) => {
    if (rule.params !== name) {
      return;
    }

    rule.walkRules((step) => {
      const declarations: Record<string, string> = {};
      step.walkDecls((declaration) => {
        declarations[declaration.prop] = declaration.value;
      });
      steps[step.selector] = declarations;
    });
  });
  return steps;
}

describe.each(SURFACES)('the pending motion of %s', (_name, file, selector) => {
  it('fades in 150 ms after a delay of 250 ms, holding nothing on screen during the delay', async () => {
    const css = await load(file);
    expect(declarationsOf(css, NOT_REDUCED(selector)).animation).toBe(FADE);
    expect(keyframes(css, 'reveal-fade')).toEqual({ from: { opacity: '0', visibility: 'hidden' }, to: { opacity: '1', visibility: 'visible' } });
  });

  it('keeps the 250 ms and drops the fade under reduced motion, by the attribute and by the system setting', async () => {
    const css = await load(file);
    expect(declarationsOf(css, REDUCED(selector))).toMatchObject({ visibility: 'hidden', animation: STEP });
    expect(declarationsOf(css, OS_REDUCED(selector), 'prefers-reduced-motion: reduce')).toMatchObject({ visibility: 'hidden', animation: STEP });
    expect(keyframes(css, 'reveal-step')).toEqual({ to: { visibility: 'visible' } });
  });

  it('never shows at once under reduced motion: no rule sets the placeholder visible with no animation', async () => {
    const css = await load(file);
    expect(css).not.toMatch(/animation:\s*none/);
  });

  it('orders the rules so that the reduced-motion ones win over the fade (same specificity: the later rule wins)', async () => {
    const css = await load(file);
    const fade = css.indexOf(NOT_REDUCED(selector));
    expect(fade).toBeGreaterThan(-1);
    expect(css.indexOf(REDUCED(selector))).toBeGreaterThan(fade);
    expect(css.indexOf(OS_REDUCED(selector))).toBeGreaterThan(fade);
  });
});
