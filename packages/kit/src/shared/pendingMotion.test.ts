// @vitest-environment node
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../scripts/cssRules.ts';
import { PENDING_DELAY_MS, PENDING_FADE_MS } from './pending';

// The stylesheet that draws what stands for a wait, as text: jsdom lays nothing out and runs no animation, so what it must say is asserted here
// and what the browser paints from it is probed in WebKit and Chromium (packages/kit/probes).
// One convention (decision D3): 250 ms of nothing, then a 150 ms fade; under reduced motion the 250 ms stays and the fade goes (a delay is not motion).
const FADE = `reveal-fade ${String(PENDING_FADE_MS)}ms ease-out ${String(PENDING_DELAY_MS)}ms both`;
const STEP = `reveal-step 0s linear ${String(PENDING_DELAY_MS)}ms forwards`;
const NOT_REDUCED = ":where(:root:not([data-ov-motion='reduced'])) .reveal";
const REDUCED = ":where(:root[data-ov-motion='reduced']) .reveal";
const OS_REDUCED = ":where(:root:not([data-ov-motion='normal'])) .reveal";

const css = await readFile(path.join(import.meta.dirname, 'reveal.module.css'), 'utf8');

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

describe('the motion of what stands for a wait', () => {
  it('fades in after the pending delay, holding nothing on screen during the delay', () => {
    expect(declarationsOf(css, NOT_REDUCED).animation).toBe(FADE);
    expect(keyframes(css, 'reveal-fade')).toEqual({
      from: { opacity: '0', visibility: 'hidden' },
      to: { opacity: '1', visibility: 'visible' },
    });
  });

  it('keeps the delay and drops the fade under reduced motion, by the attribute and by the system setting', () => {
    expect(declarationsOf(css, REDUCED)).toMatchObject({ visibility: 'hidden', animation: STEP });
    expect(declarationsOf(css, OS_REDUCED, 'prefers-reduced-motion: reduce')).toMatchObject({
      visibility: 'hidden',
      animation: STEP,
    });
    expect(keyframes(css, 'reveal-step')).toEqual({ to: { visibility: 'visible' } });
  });

  it('never shows at once under reduced motion: no rule sets the placeholder visible with no animation', () => {
    expect(css).not.toMatch(/animation:\s*none/);
  });

  it('orders the rules so that the reduced-motion ones win over the fade (same specificity: the later rule wins)', () => {
    const fade = css.indexOf(NOT_REDUCED);
    expect(fade).toBeGreaterThan(-1);
    expect(css.indexOf(REDUCED)).toBeGreaterThan(fade);
    expect(css.indexOf(OS_REDUCED)).toBeGreaterThan(fade);
  });
});
