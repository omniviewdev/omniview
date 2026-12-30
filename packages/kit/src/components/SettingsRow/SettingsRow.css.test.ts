import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'SettingsRow.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the stylesheet of the settings row', () => {
  it('gives the line of a switch, which is lower, the height and the start of every other control', () => {
    expect(rule(".root .body > [data-ov-layout='aligned']")['grid-template-rows']).toBe(
      'minmax(var(--ov-control-height), auto)',
    );
    expect(
      rule(".root .body > [data-ov-layout='aligned'] [role='switch']")['margin-inline-start'],
    ).toBe('calc(-1 * var(--ov-spacing-4))');
  });

  it('keeps the reset slot 24 px wide whether it holds the button or not', () => {
    const slot = rule('.slot');
    expect(slot.width).toBe('24px');
    expect(slot.flex).toBe('0 0 24px');
  });
});
