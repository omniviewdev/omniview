// What the log view does to look like the design mock's Logs tool body (design 16 S120). The parity probe (packages/kit/probes/log-probe.mjs) reads the pixels in WebKit and Chromium; jsdom has
// no layout, so what is asserted here is the CSS rule that makes it: each rule names the line of the mock's stylesheets that it answers.
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';

const css = await readFile(path.join(import.meta.dirname, 'LogView.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the strip of sources in the filter row', () => {
  it('goes to a line of its own where the row leaves it no room for the words of its button', () => {
    expect(rule('.filters')['flex-wrap']).toBe('wrap');
    expect(rule(".filters > [data-ov-part='source-chips']")).toEqual({ 'min-width': '160px' });
  });
});

describe("the Source column (the mock's Logs table of a session with more than one source: shell-panel.css 103, base.css 1368 and 1585, shell-panel.js 332 and 1702)", () => {
  it('uses categorical hues for source swatches, independent of the ANSI text palette', () => {
    for (const hue of DATA_COLORS) {
      expect(rule(`.chip[data-ov-hue='${hue}']`)['--_accent'], hue).toBe(`var(--ov-data-${hue})`);
    }
  });

  it('draws standard and bright ANSI text colors from the terminal palette', () => {
    const ansi = {
      red: 'red',
      green: 'green',
      amber: 'yellow',
      blue: 'blue',
      purple: 'magenta',
      cyan: 'cyan',
    };
    for (const [hue, color] of Object.entries(ansi)) {
      expect(rule(`.text [data-ov-hue='${hue}']`).color).toBe(`var(--ov-ansi-${color})`);
      expect(rule(`.text [data-ov-hue='bright-${hue}']`).color).toBe(
        `var(--ov-ansi-bright-${color})`,
      );
    }

    expect(rule(".text [data-ov-hue='gray']").color).toBe('var(--ov-ansi-bright-black)');
  });
});
