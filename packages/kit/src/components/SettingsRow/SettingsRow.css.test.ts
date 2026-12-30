import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'SettingsRow.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the stylesheet of the settings row', () => {
  it('keeps the reset slot 24 px wide whether it holds the button or not', () => {
    const slot = rule('.slot');
    expect(slot.width).toBe('24px');
    expect(slot.flex).toBe('0 0 24px');
  });
});
