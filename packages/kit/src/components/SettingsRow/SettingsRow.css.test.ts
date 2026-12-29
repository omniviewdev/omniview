import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'SettingsRow.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the stylesheet of the settings row', () => {
  it('sets the aligned label column and the control cap from the settings tokens', () => {
    const grid = rule(".root .body > [data-ov-layout='aligned']")['grid-template-columns'];
    expect(grid).toContain('var(--ov-settings-label-col)');
    expect(grid).toContain('var(--ov-settings-control-max)');
  });

  it('indents a nested row by the indentation scale, never by a literal', () => {
    expect(rule('.body')['padding-inline-start']).toBe(
      'calc(var(--_depth) * var(--ov-indent-step))',
    );
  });

  it('keeps a row with no help at the control height plus 2 px each side and every label regular', () => {
    expect(rule('.body')['padding-block']).toBe('var(--ov-spacing-2)');
    expect(rule('.root .body > [data-ov-layout] .label')['font-weight']).toBe('400');
  });

  it('gives the line of a switch, which is lower, the height and the start of every other control', () => {
    expect(rule(".root .body > [data-ov-layout='aligned']")['grid-template-rows']).toBe(
      'minmax(var(--ov-control-height), auto)',
    );
    expect(
      rule(".root .body > [data-ov-layout='aligned'] [role='switch']")['margin-inline-start'],
    ).toBe('calc(-1 * var(--ov-spacing-4))');
  });

  it('stands the help 2 px under the control box', () => {
    expect(rule(".root .body > [data-ov-layout='aligned']")['row-gap']).toBe('var(--ov-spacing-2)');
  });

  it('keeps the reset slot 24 px wide whether it holds the button or not', () => {
    const slot = rule('.slot');
    expect(slot.width).toBe('24px');
    expect(slot.flex).toBe('0 0 24px');
  });
});
